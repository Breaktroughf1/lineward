package attrib

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Breaktroughf1/lineward/internal/agents"
	"github.com/Breaktroughf1/lineward/internal/git"
	"github.com/Breaktroughf1/lineward/internal/testrepo"
)

// Scenario builds the shared feature branch used across tests.
func Scenario(t *testing.T) *testrepo.Repo {
	r := testrepo.New(t)
	r.Write("README.md", "# Demo\n")
	r.Write("auth/login.go", "package auth\n\nfunc Login() error {\n\treturn nil\n}\n")
	r.Commit("initial", "")
	r.Git("checkout", "-q", "-b", "feature")

	r.Write("docs/guide.md", "# Guide\nStep one: install.\nStep two: configure.\n")
	r.Commit("docs: add guide", "")

	r.Write("auth/session.go", "package auth\n\nfunc NewSession(user string) string {\n\treturn signToken(user)\n}\n")
	r.Commit("auth: add sessions\n\nCo-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>", "")

	r.Write("infra/main.tf", "resource \"aws_s3_bucket\" \"logs\" {\n  bucket = \"demo-logs\"\n}\n")
	r.Commit("infra: logs bucket", "Copilot <copilot-swe-agent[bot]@users.noreply.github.com>")

	// A human commit where one line was written by Claude Code (hook record).
	payload, _ := json.Marshal(map[string]any{"session_id": "sess-123", "cwd": r.Dir, "tool_name": "Edit",
		"tool_input": map[string]any{"file_path": filepath.Join(r.Dir, "auth/login.go"),
			"old_string": "func Login() error {", "new_string": "func Login() error {\n\tif err := checkRateLimit(); err != nil {"}})
	rec, err := FromClaudeHook(payload, r.Dir, "", time.Unix(0, 0))
	if err != nil || rec == nil {
		t.Fatalf("hook: %v", err)
	}
	if err := Append(r.Dir, *rec); err != nil {
		t.Fatal(err)
	}
	r.Write("auth/login.go", "package auth\n\nfunc Login() error {\n\tif err := checkRateLimit(); err != nil {\n\t\treturn err // reviewed by Asha\n\t}\n\treturn nil\n}\n")
	r.Commit("auth: rate limit login", "")
	return r
}

func TestAnalyze(t *testing.T) {
	r := Scenario(t)
	ix, n, err := LoadIndex(filepath.Join(r.Dir, RecordsPath))
	if err != nil || n != 1 {
		t.Fatalf("index: %v %d", err, n)
	}
	d, _ := agents.New(nil)
	a, err := Analyze(context.Background(), git.Repo{Dir: r.Dir}, "main", "feature", Options{Detector: d, Index: ix, Records: n})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][2]int{}
	agentOf := map[string]map[string]int{}
	for _, f := range a.Files {
		got[f.Path] = [2]int{f.Added, f.AI}
		agentOf[f.Path] = f.Agents
	}
	want := map[string][2]int{
		"docs/guide.md":   {3, 0},
		"auth/session.go": {5, 5},
		"infra/main.tf":   {3, 3},
		"auth/login.go":   {3, 1}, // only the recorded line; the human's lines stay human
	}
	for p, w := range want {
		if got[p] != w {
			t.Errorf("%s: got %v want %v", p, got[p], w)
		}
	}
	if _, ok := got[RecordsPath]; ok {
		t.Error("records file counted as code")
	}
	if agentOf["auth/session.go"]["claude"] != 5 || agentOf["infra/main.tf"]["github-copilot"] != 3 || agentOf["auth/login.go"]["claude"] != 1 {
		t.Errorf("agents: %v", agentOf)
	}
	added, ai := a.Totals()
	if added != 14 || ai != 9 || len(a.Commits) != 4 {
		t.Errorf("totals %d/%d commits %d", ai, added, len(a.Commits))
	}
}

func TestHookIgnoresOutsideRepoAndReadOnlyTools(t *testing.T) {
	root := t.TempDir()
	for _, p := range []map[string]any{
		{"tool_name": "Read", "tool_input": map[string]any{"file_path": filepath.Join(root, "a.go")}},
		{"tool_name": "Write", "tool_input": map[string]any{"file_path": "/etc/passwd", "content": "root:x:0:0"}},
		{"tool_name": "Write", "tool_input": map[string]any{"file_path": filepath.Join(root, RecordsPath), "content": "forged lines here"}},
	} {
		b, _ := json.Marshal(p)
		rec, err := FromClaudeHook(b, root, "", time.Now())
		if err != nil || rec != nil {
			t.Errorf("%v: %+v %v", p["tool_name"], rec, err)
		}
	}
	b, _ := json.Marshal(map[string]any{"session_id": "secret-session", "tool_name": "Write",
		"tool_input": map[string]any{"file_path": filepath.Join(root, "x.go"), "content": "package x\n}\n\nfunc Y() {}\n"}})
	rec, _ := FromClaudeHook(b, root, "", time.Now())
	if rec == nil || rec.Path != "x.go" || len(rec.Lines) != 2 || rec.Session == "secret-session" || len(rec.Session) != 12 {
		t.Errorf("write record: %+v", rec)
	}
	if _, err := os.Stat(filepath.Join(root, ".lineward")); err == nil {
		t.Error("FromClaudeHook must not write")
	}
}

func TestLineHash(t *testing.T) {
	for _, s := range []string{"}", "", "  ", "});", "*/", "i++"} {
		if _, ok := LineHash(s); ok {
			t.Errorf("%q should be trivial", s)
		}
	}
	a, _ := LineHash("\treturn signToken(user)")
	b, _ := LineHash("return signToken(user)   ")
	if a != b {
		t.Error("indentation must not change the hash")
	}
}
