// Package report renders Lineward results and in-toto attestations.
package report

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/BreaktroughF1/lineward/internal/approvals"
	"github.com/BreaktroughF1/lineward/internal/attrib"
	"github.com/BreaktroughF1/lineward/internal/policy"
)

// PredicateType identifies Lineward's attestation predicate.
const PredicateType = "https://github.com/BreaktroughF1/lineward/ai-provenance/v1"

// Limitations is embedded in every attestation.
const Limitations = "Attribution is self-reported (commit trailers, agent bot identities, Lineward line records). " +
	"It is process evidence of disclosed AI assistance, not proof of authorship; undisclosed AI use is not detected."

// Result is everything one check produced.
type Result struct {
	Version     string               `json:"version"`
	Generated   time.Time            `json:"generated"`
	Repo        string               `json:"repository,omitempty"`
	Analysis    *attrib.Analysis     `json:"analysis"`
	Verdict     policy.Verdict       `json:"verdict"`
	Approvals   []string             `json:"approvals"`
	Excluded    []approvals.Excluded `json:"excludedApprovals,omitempty"`
	HaveReviews bool                 `json:"reviewDataProvided"`
	PolicyPath  string               `json:"policy"`
	PolicyHash  string               `json:"policySha256"`
}

func share(ai, added int) string {
	if added == 0 {
		return "0%"
	}
	return fmt.Sprintf("%.0f%%", 100*float64(ai)/float64(added))
}

func short(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

func agentsList(m map[string]int) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s %d", k, m[k]))
	}
	return strings.Join(parts, ", ")
}

// Text renders a terminal summary.
func Text(w io.Writer, r *Result) {
	a := r.Analysis
	added, ai := a.Totals()
	aiCommits := 0
	for _, c := range a.Commits {
		if c.Agent != "" {
			aiCommits++
		}
	}
	fmt.Fprintf(w, "Lineward %s..%s: %d commits (%d AI-assisted), %d added lines, %d AI-assisted (%s)\n",
		short(a.MergeBase), short(a.Head), len(a.Commits), aiCommits, added, ai, share(ai, added))
	if al := a.AgentLines(); len(al) > 0 {
		fmt.Fprintf(w, "  agents: %s\n", agentsList(al))
	}
	for _, rr := range r.Verdict.Rules {
		fmt.Fprintf(w, "\n  [%s] %s: %d files, %d/%d lines AI-assisted", strings.ToUpper(rr.Status), rr.Name, len(rr.Files), rr.AI, rr.Added)
		if rr.Required > 0 && rr.Status != policy.NA {
			fmt.Fprintf(w, ", approvals %d/%d", len(rr.Approvals), rr.Required)
		}
		fmt.Fprintln(w)
		for _, reason := range rr.Reasons {
			fmt.Fprintf(w, "      %s\n", reason)
		}
	}
	for _, e := range r.Excluded {
		fmt.Fprintf(w, "  approval by %s not counted: %s\n", e.Login, e.Reason)
	}
	fmt.Fprintf(w, "\nverdict: %s\n", strings.ToUpper(r.Verdict.Status))
}

var icon = map[string]string{policy.Pass: "✅", policy.Fail: "❌", policy.Pending: "⏳", policy.NA: "➖"}

// Markdown renders a PR / job summary.
func Markdown(w io.Writer, r *Result) {
	a := r.Analysis
	added, ai := a.Totals()
	p := func(f string, x ...any) { fmt.Fprintf(w, f, x...) }
	p("## %s Lineward: AI-assisted changes %s\n\n", icon[r.Verdict.Status], strings.ToUpper(r.Verdict.Status))
	p("**%d of %d added lines (%s)** are AI-assisted across %d commits.", ai, added, share(ai, added), len(a.Commits))
	if al := a.AgentLines(); len(al) > 0 {
		p(" Agents: %s.", agentsList(al))
	}
	p("\n\n| Rule | Files | AI-assisted lines | Human approvals | Status |\n|---|---|---|---|---|\n")
	for _, rr := range r.Verdict.Rules {
		appr := "—"
		if rr.Status != policy.NA && rr.Required > 0 {
			appr = fmt.Sprintf("%d / %d", len(rr.Approvals), rr.Required)
			if len(rr.Approvals) > 0 {
				appr += " (" + strings.Join(rr.Approvals, ", ") + ")"
			}
		}
		p("| %s | %d | %d / %d | %s | %s %s |\n", rr.Name, len(rr.Files), rr.AI, rr.Added, appr, icon[rr.Status], rr.Status)
	}
	var notes []string
	for _, rr := range r.Verdict.Rules {
		for _, reason := range rr.Reasons {
			notes = append(notes, fmt.Sprintf("**%s**: %s", rr.Name, reason))
		}
	}
	for _, e := range r.Excluded {
		notes = append(notes, fmt.Sprintf("Approval by @%s not counted: %s", e.Login, e.Reason))
	}
	if len(notes) > 0 {
		p("\n")
		for _, n := range notes {
			p("- %s\n", n)
		}
	}
	p("\n<details><summary>Files</summary>\n\n| File | Added | AI-assisted | Agents |\n|---|---|---|---|\n")
	for _, f := range a.Files {
		if f.Added == 0 {
			continue
		}
		p("| `%s` | %d | %d | %s |\n", f.Path, f.Added, f.AI, agentsList(f.Agents))
	}
	p("\n</details>\n\n<sub>%s</sub>\n", Limitations)
}

// JSON renders the full result.
func JSON(w io.Writer, r *Result) error {
	e := json.NewEncoder(w)
	e.SetIndent("", "  ")
	return e.Encode(r)
}

// Statement builds an in-toto v1 Statement for the head commit.
func Statement(r *Result) map[string]any {
	a := r.Analysis
	added, ai := a.Totals()
	aiCommits := 0
	agentCommits := map[string]int{}
	for _, c := range a.Commits {
		if c.Agent != "" {
			aiCommits++
			agentCommits[c.Agent]++
		}
	}
	name := r.Repo
	if name == "" {
		name = "git-commit"
	}
	return map[string]any{
		"_type":         "https://in-toto.io/Statement/v1",
		"subject":       []any{map[string]any{"name": name, "digest": map[string]string{"gitCommit": a.Head}}},
		"predicateType": PredicateType,
		"predicate": map[string]any{
			"range":       map[string]string{"base": a.Base, "mergeBase": a.MergeBase, "head": a.Head},
			"totals":      map[string]any{"commits": len(a.Commits), "aiAssistedCommits": aiCommits, "addedLines": added, "aiAssistedLines": ai},
			"agents":      map[string]any{"lines": a.AgentLines(), "commits": agentCommits},
			"policy":      map[string]string{"path": r.PolicyPath, "sha256": r.PolicyHash},
			"review":      map[string]any{"dataProvided": r.HaveReviews, "humanApprovals": r.Approvals},
			"rules":       r.Verdict.Rules,
			"verdict":     r.Verdict.Status,
			"generator":   map[string]string{"name": "lineward", "version": r.Version},
			"generatedAt": r.Generated.UTC().Format(time.RFC3339),
			"limitations": Limitations,
		},
	}
}
