// Package git runs the git CLI and parses its plumbing output.
package git

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Repo is a working tree.
type Repo struct {
	Dir string
}

// Run executes git with args and returns stdout.
func (r Repo) Run(ctx context.Context, args ...string) ([]byte, error) {
	// git is run with an argument vector; no shell is involved.
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.quotepath=off", "-c", "color.ui=never"}, args...)...) //nolint:gosec
	cmd.Dir = r.Dir
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(errb.String()))
	}
	return out.Bytes(), nil
}

// RevParse resolves a revision to a full SHA.
func (r Repo) RevParse(ctx context.Context, rev string) (string, error) {
	if strings.HasPrefix(rev, "-") {
		return "", errors.New("git: revision must not start with '-'")
	}
	out, err := r.Run(ctx, "rev-parse", "--verify", "--end-of-options", rev+"^{commit}")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// MergeBase returns the merge base of a and b.
func (r Repo) MergeBase(ctx context.Context, a, b string) (string, error) {
	out, err := r.Run(ctx, "merge-base", a, b)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// Commit is commit metadata.
type Commit struct {
	SHA            string
	AuthorName     string
	AuthorEmail    string
	CommitterName  string
	CommitterEmail string
	Time           time.Time
	Message        string
	Parents        int
}

// Log returns commits in base..head (base may be empty for all history).
func (r Repo) Log(ctx context.Context, base, head string, extra ...string) ([]Commit, error) {
	rng := head
	if base != "" {
		rng = base + ".." + head
	}
	args := append([]string{"log", "--format=%H%x00%an%x00%ae%x00%cn%x00%ce%x00%ct%x00%P%x00%B%x1e"}, extra...)
	out, err := r.Run(ctx, append(args, rng, "--")...)
	if err != nil {
		return nil, err
	}
	var commits []Commit
	for _, rec := range strings.Split(string(out), "\x1e") {
		rec = strings.TrimLeft(rec, "\n")
		if rec == "" {
			continue
		}
		f := strings.SplitN(rec, "\x00", 8)
		if len(f) != 8 {
			return nil, fmt.Errorf("git log: unexpected record")
		}
		ts, _ := strconv.ParseInt(f[5], 10, 64)
		commits = append(commits, Commit{SHA: f[0], AuthorName: f[1], AuthorEmail: f[2], CommitterName: f[3],
			CommitterEmail: f[4], Time: time.Unix(ts, 0).UTC(), Parents: len(strings.Fields(f[6])), Message: f[7]})
	}
	return commits, nil
}

// Range is an inclusive 1-based line range.
type Range struct{ Start, End int }

// FileChange lists the lines a diff adds to one file.
type FileChange struct {
	Path   string
	Added  []Range
	Binary bool
}

var hunkRe = regexp.MustCompile(`^@@ -\d+(?:,\d+)? \+(\d+)(?:,(\d+))? @@`)

// AddedLines parses `git diff -U0 from to` into added ranges per file.
func (r Repo) AddedLines(ctx context.Context, from, to string) ([]FileChange, error) {
	out, err := r.Run(ctx, "diff", "-U0", "--no-ext-diff", "--no-renames", from, to, "--")
	if err != nil {
		return nil, err
	}
	var changes []FileChange
	var cur *FileChange
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "diff --git "):
			changes = append(changes, FileChange{})
			cur = &changes[len(changes)-1]
		case cur == nil:
		case strings.HasPrefix(line, "+++ "):
			p := strings.TrimPrefix(line, "+++ ")
			if p == "/dev/null" {
				cur.Path = "" // deletion
			} else {
				cur.Path = strings.TrimPrefix(unquote(p), "b/")
			}
		case strings.HasPrefix(line, "Binary files "):
			cur.Binary = true
			if i := strings.LastIndex(line, " and b/"); i >= 0 {
				cur.Path = strings.TrimSuffix(line[i+len(" and b/"):], " differ")
			}
		case strings.HasPrefix(line, "@@"):
			m := hunkRe.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			start, _ := strconv.Atoi(m[1])
			n := 1
			if m[2] != "" {
				n, _ = strconv.Atoi(m[2])
			}
			if n > 0 {
				cur.Added = append(cur.Added, Range{start, start + n - 1})
			}
		}
	}
	out2 := changes[:0]
	for _, c := range changes {
		if c.Path != "" {
			out2 = append(out2, c)
		}
	}
	return out2, sc.Err()
}

func unquote(p string) string {
	if strings.HasPrefix(p, `"`) {
		if s, err := strconv.Unquote(p); err == nil {
			return s
		}
	}
	return p
}

// BlameLine is the commit and content of one line.
type BlameLine struct {
	Line    int
	SHA     string
	Content string
}

// Blame attributes the given ranges of path at rev.
func (r Repo) Blame(ctx context.Context, rev, path string, ranges []Range) ([]BlameLine, error) {
	args := []string{"blame", "--line-porcelain"}
	for _, rg := range ranges {
		args = append(args, "-L", fmt.Sprintf("%d,%d", rg.Start, rg.End))
	}
	out, err := r.Run(ctx, append(args, rev, "--", path)...)
	if err != nil {
		return nil, err
	}
	var lines []BlameLine
	var sha string
	var final int
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		t := sc.Text()
		if strings.HasPrefix(t, "\t") {
			lines = append(lines, BlameLine{Line: final, SHA: sha, Content: t[1:]})
			continue
		}
		f := strings.Fields(t)
		if len(f) >= 3 && len(f[0]) == 40 && isHex(f[0]) {
			sha = f[0]
			final, _ = strconv.Atoi(f[2])
		}
	}
	return lines, sc.Err()
}

func isHex(s string) bool {
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// CommitStat is a commit with its added-line count.
type CommitStat struct {
	Commit
	Added int
}

// LogStats returns non-merge commits with added lines (numstat), newest first.
func (r Repo) LogStats(ctx context.Context, rev string, since string) ([]CommitStat, error) {
	args := []string{"log", "--no-merges", "--numstat", "--format=%x1e%H%x00%an%x00%ae%x00%cn%x00%ce%x00%ct%x00%B%x00"}
	if since != "" {
		args = append(args, "--since="+since)
	}
	out, err := r.Run(ctx, append(args, rev, "--")...)
	if err != nil {
		return nil, err
	}
	var stats []CommitStat
	for _, rec := range strings.Split(string(out), "\x1e") {
		if strings.TrimSpace(rec) == "" {
			continue
		}
		f := strings.SplitN(rec, "\x00", 8)
		if len(f) != 8 {
			continue
		}
		ts, _ := strconv.ParseInt(f[5], 10, 64)
		cs := CommitStat{Commit: Commit{SHA: f[0], AuthorName: f[1], AuthorEmail: f[2], CommitterName: f[3],
			CommitterEmail: f[4], Time: time.Unix(ts, 0).UTC(), Message: f[6]}}
		for _, line := range strings.Split(f[7], "\n") {
			parts := strings.Fields(line)
			if len(parts) >= 3 && parts[0] != "-" {
				n, _ := strconv.Atoi(parts[0])
				cs.Added += n
			}
		}
		stats = append(stats, cs)
	}
	return stats, nil
}
