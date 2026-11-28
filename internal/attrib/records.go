// Package attrib records and computes line-level AI attribution.
package attrib

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

// RecordsPath is where line records live, relative to the repository root.
// Commit it alongside the change so CI can see it.
const RecordsPath = ".lineward/attribution.jsonl"

// Record says an agent wrote these lines into a file.
type Record struct {
	V       int      `json:"v"`
	Time    string   `json:"time"`
	Agent   string   `json:"agent"`
	Tool    string   `json:"tool,omitempty"`
	Session string   `json:"session,omitempty"` // truncated hash, never the raw ID
	Path    string   `json:"path"`
	Lines   []string `json:"lines"` // LineHash of each written line
}

// LineHash fingerprints a line; trivial lines (blank, braces, short
// punctuation) return ok=false because they would match everywhere.
func LineHash(line string) (string, bool) {
	t := strings.TrimSpace(line)
	letters := 0
	for _, r := range t {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			letters++
		}
	}
	if len(t) < 4 || letters < 2 {
		return "", false
	}
	sum := sha256.Sum256([]byte(t))
	return hex.EncodeToString(sum[:8]), true
}

// HashLines fingerprints the non-trivial lines of text.
func HashLines(text string) []string {
	var out []string
	seen := map[string]bool{}
	for _, l := range strings.Split(text, "\n") {
		if h, ok := LineHash(l); ok && !seen[h] {
			seen[h] = true
			out = append(out, h)
		}
	}
	return out
}

// Append adds a record to the repository's records file.
func Append(repoRoot string, r Record) error {
	if len(r.Lines) == 0 {
		return nil
	}
	p := filepath.Join(repoRoot, RecordsPath)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil { //nolint:gosec // committed to the repository
		return err
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644) //nolint:gosec // committed to the repository
	if err != nil {
		return err
	}
	b, err := json.Marshal(r)
	if err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(append(b, '\n')); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// Index maps path → line hash → agent.
type Index map[string]map[string]string

// Lookup returns the agent recorded for a line of path.
func (ix Index) Lookup(path, line string) string {
	h, ok := LineHash(line)
	if !ok {
		return ""
	}
	return ix[path][h]
}

// LoadIndex reads a records file; a missing file yields an empty index.
func LoadIndex(path string) (Index, int, error) {
	ix := Index{}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return ix, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	n, err := readInto(f, ix)
	return ix, n, err
}

func readInto(r io.Reader, ix Index) (int, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	n, line := 0, 0
	for sc.Scan() {
		line++
		if strings.TrimSpace(sc.Text()) == "" {
			continue
		}
		var rec Record
		if err := json.Unmarshal(sc.Bytes(), &rec); err != nil {
			return n, fmt.Errorf("%s line %d: %w", RecordsPath, line, err)
		}
		if rec.Path == "" || rec.Agent == "" {
			continue
		}
		m := ix[rec.Path]
		if m == nil {
			m = map[string]string{}
			ix[rec.Path] = m
		}
		for _, h := range rec.Lines {
			m[h] = rec.Agent
		}
		n++
	}
	return n, sc.Err()
}

// hookInput is the JSON Claude Code passes to PostToolUse hooks.
type hookInput struct {
	SessionID string `json:"session_id"`
	CWD       string `json:"cwd"`
	ToolName  string `json:"tool_name"`
	ToolInput struct {
		FilePath  string `json:"file_path"`
		Content   string `json:"content"`
		OldString string `json:"old_string"`
		NewString string `json:"new_string"`
		Edits     []struct {
			OldString string `json:"old_string"`
			NewString string `json:"new_string"`
		} `json:"edits"`
	} `json:"tool_input"`
}

// newLines returns lines of next that were not already present in prev
// (multiset difference), so unchanged context is not attributed.
func newLines(prev, next string) string {
	count := map[string]int{}
	for _, l := range strings.Split(prev, "\n") {
		count[strings.TrimSpace(l)]++
	}
	var out []string
	for _, l := range strings.Split(next, "\n") {
		k := strings.TrimSpace(l)
		if count[k] > 0 {
			count[k]--
			continue
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}

// FromClaudeHook converts a Claude Code PostToolUse payload into a record.
// It returns nil for tools that do not write files or for files outside
// repoRoot.
func FromClaudeHook(payload []byte, repoRoot, agent string, now time.Time) (*Record, error) {
	var in hookInput
	if err := json.Unmarshal(payload, &in); err != nil {
		return nil, fmt.Errorf("hook payload: %w", err)
	}
	var text string
	switch in.ToolName {
	case "Write":
		text = in.ToolInput.Content
	case "Edit":
		text = newLines(in.ToolInput.OldString, in.ToolInput.NewString)
	case "MultiEdit":
		var parts []string
		for _, e := range in.ToolInput.Edits {
			parts = append(parts, newLines(e.OldString, e.NewString))
		}
		text = strings.Join(parts, "\n")
	default:
		return nil, nil
	}
	p := in.ToolInput.FilePath
	if p == "" {
		return nil, nil
	}
	if !filepath.IsAbs(p) {
		base := in.CWD
		if base == "" {
			base = repoRoot
		}
		p = filepath.Join(base, p)
	}
	rootAbs, err := filepath.EvalSymlinks(repoRoot)
	if err != nil {
		rootAbs = repoRoot
	}
	if resolved, err := filepath.EvalSymlinks(filepath.Dir(p)); err == nil {
		p = filepath.Join(resolved, filepath.Base(p))
	}
	rel, err := filepath.Rel(rootAbs, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil, nil
	}
	rel = filepath.ToSlash(rel)
	if rel == RecordsPath {
		return nil, nil
	}
	if agent == "" {
		agent = "claude"
	}
	rec := &Record{V: 1, Time: now.UTC().Format(time.RFC3339), Agent: agent, Tool: "claude-code:" + in.ToolName,
		Path: rel, Lines: HashLines(text)}
	if in.SessionID != "" {
		s := sha256.Sum256([]byte(in.SessionID))
		rec.Session = hex.EncodeToString(s[:6])
	}
	return rec, nil
}
