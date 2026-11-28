// Package cli implements the lineward command line.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Breaktroughf1/lineward/internal/agents"
	"github.com/Breaktroughf1/lineward/internal/approvals"
	"github.com/Breaktroughf1/lineward/internal/attrib"
	"github.com/Breaktroughf1/lineward/internal/git"
	"github.com/Breaktroughf1/lineward/internal/policy"
	"github.com/Breaktroughf1/lineward/internal/report"
)

// Exit codes.
const (
	ExitOK      = 0
	ExitPolicy  = 1 // verdict fail or pending
	ExitUsage   = 2
	ExitRuntime = 3
)

// Version is set at build time.
var Version = "dev"

// Env carries process dependencies.
type Env struct {
	Stdin          io.Reader
	Stdout, Stderr io.Writer
	Dir            string
	Now            func() time.Time
}

type usageError struct{ error }
type policyError struct{ error }

const usage = `lineward: know which lines an AI wrote, and require a human on the ones that matter.

Usage:
  lineward init     [--policy lineward.json]          write a policy and print the Claude Code hook
  lineward check    --base <rev> [--head HEAD] [flags] attribute a change and apply the policy
  lineward record                                      Claude Code PostToolUse hook (reads JSON on stdin)
  lineward record   --agent NAME --file PATH           mark a file's current lines as written by NAME
  lineward stats    [--since 2026-01-01] [--rev HEAD]  AI-assisted share of commits and lines by month
  lineward version

Exit codes: 0 pass, 1 policy failed or approvals pending, 2 usage error, 3 runtime error.
`

// Run executes the CLI.
func Run(args []string, env Env) int {
	if env.Now == nil {
		env.Now = time.Now
	}
	if env.Stdin == nil {
		env.Stdin = os.Stdin
	}
	if env.Dir == "" {
		env.Dir, _ = os.Getwd()
	}
	if len(args) == 0 {
		fmt.Fprint(env.Stderr, usage)
		return ExitUsage
	}
	var err error
	switch args[0] {
	case "init":
		err = cmdInit(args[1:], env)
	case "check":
		err = cmdCheck(args[1:], env)
	case "record":
		return cmdRecord(args[1:], env)
	case "stats":
		err = cmdStats(args[1:], env)
	case "version", "--version":
		fmt.Fprintln(env.Stdout, "lineward", Version)
	case "help", "-h", "--help":
		fmt.Fprint(env.Stdout, usage)
	default:
		fmt.Fprintf(env.Stderr, "lineward: unknown command %q\n\n%s", args[0], usage)
		return ExitUsage
	}
	var ue usageError
	var pe policyError
	switch {
	case err == nil, errors.Is(err, flag.ErrHelp):
		return ExitOK
	case errors.As(err, &ue):
		fmt.Fprintf(env.Stderr, "lineward: %v\n", err)
		return ExitUsage
	case errors.As(err, &pe):
		fmt.Fprintf(env.Stderr, "lineward: %v\n", err)
		return ExitPolicy
	}
	fmt.Fprintf(env.Stderr, "lineward: %v\n", err)
	return ExitRuntime
}

func flags(name string, env Env) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(env.Stderr)
	return fs
}

func parse(fs *flag.FlagSet, args []string) error {
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return err
		}
		return usageError{err}
	}
	if fs.NArg() > 0 {
		return usageError{fmt.Errorf("unexpected argument %q", fs.Arg(0))}
	}
	return nil
}

const hookSnippet = `{
  "hooks": {
    "PostToolUse": [
      {
        "matcher": "Write|Edit|MultiEdit",
        "hooks": [{ "type": "command", "command": "lineward record" }]
      }
    ]
  }
}`

func cmdInit(args []string, env Env) error {
	fs := flags("init", env)
	path := fs.String("policy", "lineward.json", "policy path")
	if err := parse(fs, args); err != nil {
		return err
	}
	p := *path
	if !filepath.IsAbs(p) {
		p = filepath.Join(env.Dir, p)
	}
	if _, err := os.Stat(p); err == nil {
		return usageError{fmt.Errorf("%s already exists", *path)}
	}
	if err := os.WriteFile(p, []byte(policy.Default), 0o644); err != nil {
		return err
	}
	fmt.Fprintf(env.Stdout, "wrote %s\n\nTo record line-level attribution from Claude Code, add to .claude/settings.json:\n\n%s\n\nCommit %s together with your changes.\n",
		*path, hookSnippet, attrib.RecordsPath)
	return nil
}

func cmdRecord(args []string, env Env) int {
	fs := flags("record", env)
	agent := fs.String("agent", "", "agent name (default claude for hook input)")
	file := fs.String("file", "", "mark every line of this file as written by --agent")
	if err := parse(fs, args); err != nil {
		fmt.Fprintf(env.Stderr, "lineward record: %v\n", err)
		return ExitOK // never break the agent's tool call
	}
	ctx := context.Background()
	fail := func(err error) int {
		fmt.Fprintf(env.Stderr, "lineward record: %v\n", err)
		return ExitOK
	}
	if *file != "" {
		if *agent == "" {
			fmt.Fprintln(env.Stderr, "lineward record: --file needs --agent")
			return ExitUsage
		}
		root, err := toplevel(ctx, env.Dir)
		if err != nil {
			return fail(err)
		}
		abs, _ := filepath.Abs(filepath.Join(env.Dir, *file))
		if filepath.IsAbs(*file) {
			abs = *file
		}
		data, err := os.ReadFile(abs)
		if err != nil {
			return fail(err)
		}
		if r, err := filepath.EvalSymlinks(root); err == nil {
			root = r
		}
		if a, err := filepath.EvalSymlinks(abs); err == nil {
			abs = a
		}
		rel, err := filepath.Rel(root, abs)
		if err != nil || strings.HasPrefix(rel, "..") {
			return fail(errors.New("file is outside the repository"))
		}
		rec := attrib.Record{V: 1, Time: env.Now().UTC().Format(time.RFC3339), Agent: *agent, Tool: "manual",
			Path: filepath.ToSlash(rel), Lines: attrib.HashLines(string(data))}
		if err := attrib.Append(root, rec); err != nil {
			return fail(err)
		}
		fmt.Fprintf(env.Stdout, "recorded %d lines of %s as %s\n", len(rec.Lines), rec.Path, *agent)
		return ExitOK
	}
	payload, err := io.ReadAll(io.LimitReader(env.Stdin, 32<<20))
	if err != nil {
		return fail(err)
	}
	var probe struct {
		CWD string `json:"cwd"`
	}
	_ = json.Unmarshal(payload, &probe)
	dir := env.Dir
	if probe.CWD != "" {
		dir = probe.CWD
	}
	root, err := toplevel(ctx, dir)
	if err != nil {
		return ExitOK // not in a git repository: nothing to record
	}
	rec, err := attrib.FromClaudeHook(payload, root, *agent, env.Now())
	if err != nil {
		return fail(err)
	}
	if rec != nil {
		if err := attrib.Append(root, *rec); err != nil {
			return fail(err)
		}
	}
	return ExitOK
}

func toplevel(ctx context.Context, dir string) (string, error) {
	out, err := git.Repo{Dir: dir}.Run(ctx, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func cmdCheck(args []string, env Env) error {
	fs := flags("check", env)
	base := fs.String("base", "", "base revision (e.g. origin/main); required")
	head := fs.String("head", "HEAD", "head revision")
	polPath := fs.String("policy", "lineward.json", "policy file (built-in default if missing)")
	reviewsPath := fs.String("reviews", "", "GitHub reviews JSON (gh api repos/O/R/pulls/N/reviews --paginate)")
	prAuthor := fs.String("pr-author", "", "pull request author login (their approval never counts)")
	format := fs.String("format", "text", "text, json or markdown")
	output := fs.String("output", "", "write the report to a file")
	fs.StringVar(output, "o", "", "shorthand for --output")
	attest := fs.String("attest", "", "write an in-toto Statement to this path")
	repoName := fs.String("repo", "", "subject name for the attestation, e.g. github.com/org/repo")
	policyFromHead := fs.Bool("policy-from-head", false, "use the policy from the head revision (unsafe for untrusted PRs: they could weaken it)")
	if err := parse(fs, args); err != nil {
		return err
	}
	if *base == "" {
		return usageError{errors.New("--base is required")}
	}
	if *format != "text" && *format != "json" && *format != "markdown" {
		return usageError{fmt.Errorf("unknown format %q", *format)}
	}
	ctx := context.Background()
	root, err := toplevel(ctx, env.Dir)
	if err != nil {
		return usageError{fmt.Errorf("not a git repository: %w", err)}
	}
	repo := git.Repo{Dir: root}
	pol, err := loadPolicy(ctx, repo, root, *polPath, *base, *head, *policyFromHead)
	if err != nil {
		return usageError{err}
	}
	det, err := agents.New(pol.Agents)
	if err != nil {
		return usageError{fmt.Errorf("policy agents: %w", err)}
	}
	ix, n, err := attrib.LoadIndex(filepath.Join(root, attrib.RecordsPath))
	if err != nil {
		return err
	}
	a, err := attrib.Analyze(ctx, repo, *base, *head, attrib.Options{Detector: det, Index: ix, Records: n, Ignore: pol.Ignored})
	if err != nil {
		return err
	}
	res := &report.Result{Version: Version, Generated: env.Now(), Repo: *repoName, Analysis: a,
		PolicyPath: pol.Path, PolicyHash: pol.Digest, Approvals: []string{}}
	var approved []string
	if *reviewsPath != "" {
		reviews, err := approvals.Load(*reviewsPath)
		if err != nil {
			return usageError{err}
		}
		isAgent := func(login string) bool { return approvals.KnownAIReviewers[strings.ToLower(login)] }
		approved, res.Excluded = approvals.Count(reviews, approvals.Options{PRAuthor: *prAuthor, HeadSHA: a.Head,
			Fresh: pol.Fresh(), IsAgent: isAgent})
		res.Approvals, res.HaveReviews = approved, true
	}
	res.Verdict = pol.Evaluate(a, approved)

	w := env.Stdout
	if *output != "" {
		f, err := os.Create(*output)
		if err != nil {
			return err
		}
		defer f.Close()
		w = f
	}
	switch *format {
	case "json":
		if err := report.JSON(w, res); err != nil {
			return err
		}
	case "markdown":
		report.Markdown(w, res)
	default:
		report.Text(w, res)
	}
	if *attest != "" {
		b, _ := json.MarshalIndent(report.Statement(res), "", "  ")
		if err := os.WriteFile(*attest, append(b, '\n'), 0o644); err != nil {
			return err
		}
	}
	switch res.Verdict.Status {
	case policy.Fail:
		return policyError{errors.New("policy failed")}
	case policy.Pending:
		return policyError{errors.New("human approvals are pending")}
	}
	return nil
}

func cmdStats(args []string, env Env) error {
	fs := flags("stats", env)
	since := fs.String("since", "", "only commits after this date (git --since syntax)")
	rev := fs.String("rev", "HEAD", "revision to walk")
	asJSON := fs.Bool("json", false, "print JSON")
	if err := parse(fs, args); err != nil {
		return err
	}
	ctx := context.Background()
	root, err := toplevel(ctx, env.Dir)
	if err != nil {
		return usageError{fmt.Errorf("not a git repository: %w", err)}
	}
	det, _ := agents.New(nil)
	stats, err := git.Repo{Dir: root}.LogStats(ctx, *rev, *since)
	if err != nil {
		return err
	}
	type month struct {
		Month     string         `json:"month"`
		Commits   int            `json:"commits"`
		AICommits int            `json:"aiAssistedCommits"`
		Lines     int            `json:"addedLines"`
		AILines   int            `json:"aiAssistedLines"`
		Agents    map[string]int `json:"agents"`
	}
	byMonth := map[string]*month{}
	for _, s := range stats {
		k := s.Time.Format("2006-01")
		m := byMonth[k]
		if m == nil {
			m = &month{Month: k, Agents: map[string]int{}}
			byMonth[k] = m
		}
		m.Commits++
		m.Lines += s.Added
		if ag := agents.Primary(det.Detect(s.Commit)); ag != "" {
			m.AICommits++
			m.AILines += s.Added
			m.Agents[ag]++
		}
	}
	keys := make([]string, 0, len(byMonth))
	for k := range byMonth {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]*month, 0, len(keys))
	for _, k := range keys {
		out = append(out, byMonth[k])
	}
	if *asJSON {
		e := json.NewEncoder(env.Stdout)
		e.SetIndent("", "  ")
		return e.Encode(out)
	}
	fmt.Fprintf(env.Stdout, "%-8s %8s %12s %10s %12s  %s\n", "month", "commits", "AI commits", "lines", "AI lines", "agents")
	for _, m := range out {
		var ag []string
		for k, v := range m.Agents {
			ag = append(ag, fmt.Sprintf("%s:%d", k, v))
		}
		sort.Strings(ag)
		fmt.Fprintf(env.Stdout, "%-8s %8d %7d %3.0f%% %10d %7d %3.0f%%  %s\n", m.Month, m.Commits, m.AICommits,
			pct(m.AICommits, m.Commits), m.Lines, m.AILines, pct(m.AILines, m.Lines), strings.Join(ag, " "))
	}
	fmt.Fprintln(env.Stdout, "\nCommit-level: every line of an AI-assisted commit counts as AI-assisted. Use `lineward check` for line-level attribution.")
	return nil
}

func pct(a, b int) float64 {
	if b == 0 {
		return 0
	}
	return 100 * float64(a) / float64(b)
}

// loadPolicy prefers the policy committed at the merge base, so a pull
// request cannot weaken the gate that judges it. It falls back to the head
// revision only when the base has no policy (first adoption), then to the
// built-in default.
func loadPolicy(ctx context.Context, repo git.Repo, root, path, base, head string, fromHead bool) (*policy.Policy, error) {
	rel := filepath.ToSlash(path)
	if filepath.IsAbs(path) {
		if r, err := filepath.Rel(root, path); err == nil {
			rel = filepath.ToSlash(r)
		}
	}
	revs := []string{}
	if !fromHead {
		if b, err := repo.RevParse(ctx, base); err == nil {
			if h, err := repo.RevParse(ctx, head); err == nil {
				if mb, err := repo.MergeBase(ctx, b, h); err == nil {
					revs = append(revs, mb)
				}
			}
		}
	}
	revs = append(revs, head)
	for _, rev := range revs {
		data, err := repo.Run(ctx, "show", rev+":"+rel)
		if err != nil {
			continue
		}
		p, err := policy.Parse(data)
		if err != nil {
			return nil, fmt.Errorf("%s@%s: %w", rel, rev[:min(12, len(rev))], err)
		}
		p.Path = rel + "@" + rev[:min(12, len(rev))]
		return p, nil
	}
	p, err := policy.Parse([]byte(policy.Default))
	if err != nil {
		return nil, err
	}
	p.Path = "(built-in default)"
	return p, nil
}
