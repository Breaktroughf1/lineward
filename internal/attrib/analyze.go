package attrib

import (
	"context"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Breaktroughf1/lineward/internal/agents"
	"github.com/Breaktroughf1/lineward/internal/git"
)

// CommitInfo is a classified commit.
type CommitInfo struct {
	SHA     string          `json:"sha"`
	Subject string          `json:"subject"`
	Author  string          `json:"author"`
	Agent   string          `json:"agent,omitempty"`
	Signals []agents.Signal `json:"signals,omitempty"`
}

// FileStat is attribution for one changed file.
type FileStat struct {
	Path   string         `json:"path"`
	Added  int            `json:"addedLines"`
	AI     int            `json:"aiAssistedLines"`
	Agents map[string]int `json:"agents,omitempty"`
	Binary bool           `json:"binary,omitempty"`
}

// Analysis is attribution for a range.
type Analysis struct {
	Base      string       `json:"base"`
	Head      string       `json:"head"`
	MergeBase string       `json:"mergeBase"`
	Commits   []CommitInfo `json:"commits"`
	Files     []FileStat   `json:"files"`
	Records   int          `json:"lineRecords"`
}

// Totals sums the files.
func (a *Analysis) Totals() (added, ai int) {
	for _, f := range a.Files {
		added += f.Added
		ai += f.AI
	}
	return
}

// AgentLines sums lines per agent.
func (a *Analysis) AgentLines() map[string]int {
	m := map[string]int{}
	for _, f := range a.Files {
		for k, v := range f.Agents {
			m[k] += v
		}
	}
	return m
}

// Options control analysis.
type Options struct {
	Detector *agents.Detector
	Index    Index
	Records  int
	Ignore   func(path string) bool
}

// Analyze attributes every line added between base's merge base and head.
func Analyze(ctx context.Context, repo git.Repo, base, head string, o Options) (*Analysis, error) {
	baseSHA, err := repo.RevParse(ctx, base)
	if err != nil {
		return nil, err
	}
	headSHA, err := repo.RevParse(ctx, head)
	if err != nil {
		return nil, err
	}
	mb, err := repo.MergeBase(ctx, baseSHA, headSHA)
	if err != nil {
		return nil, err
	}
	a := &Analysis{Base: baseSHA, Head: headSHA, MergeBase: mb, Records: o.Records, Commits: []CommitInfo{}, Files: []FileStat{}}
	commits, err := repo.Log(ctx, mb, headSHA)
	if err != nil {
		return nil, err
	}
	aiCommit := map[string]string{}
	for _, c := range commits {
		sig := o.Detector.Detect(c)
		subject, _, _ := strings.Cut(c.Message, "\n")
		ci := CommitInfo{SHA: c.SHA, Subject: subject, Author: c.AuthorName, Agent: agents.Primary(sig), Signals: sig}
		if ci.Agent != "" {
			aiCommit[c.SHA] = ci.Agent
		}
		a.Commits = append(a.Commits, ci)
	}
	changes, err := repo.AddedLines(ctx, mb, headSHA)
	if err != nil {
		return nil, err
	}
	for _, ch := range changes {
		if ch.Path == RecordsPath || (o.Ignore != nil && o.Ignore(ch.Path)) {
			continue
		}
		fs := FileStat{Path: ch.Path, Agents: map[string]int{}, Binary: ch.Binary}
		if ch.Binary || len(ch.Added) == 0 {
			a.Files = append(a.Files, fs)
			continue
		}
		lines, err := repo.Blame(ctx, headSHA, ch.Path, ch.Added)
		if err != nil {
			return nil, err
		}
		prevLine, prevAgent := -2, ""
		for _, l := range lines {
			fs.Added++
			_, meaningful := LineHash(l.Content)
			agent := aiCommit[l.SHA]
			switch {
			case agent != "":
			case meaningful:
				agent = o.Index.Lookup(filepath.ToSlash(ch.Path), l.Content)
			case l.Line == prevLine+1:
				// Blank lines and lone braces carry no fingerprint; they follow
				// the meaningful line above them in the same added block.
				agent = prevAgent
			}
			if meaningful || l.Line != prevLine+1 {
				prevAgent = agent
			}
			prevLine = l.Line
			if agent != "" {
				fs.AI++
				fs.Agents[agent]++
			}
		}
		a.Files = append(a.Files, fs)
	}
	sort.Slice(a.Files, func(i, j int) bool { return a.Files[i].Path < a.Files[j].Path })
	return a, nil
}
