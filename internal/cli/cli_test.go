package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Breaktroughf1/lineward/internal/testrepo"
)

type res struct {
	code     int
	out, err string
}

func run(dir string, stdin string, args ...string) res {
	var o, e bytes.Buffer
	code := Run(args, Env{Stdin: strings.NewReader(stdin), Stdout: &o, Stderr: &e, Dir: dir,
		Now: func() time.Time { return time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC) }})
	return res{code, o.String(), e.String()}
}

// feature builds a repo whose PR touches auth/ (security-sensitive) with
// Claude, docs/ by a human, and returns the head SHA.
func feature(t *testing.T) (*testrepo.Repo, string) {
	r := testrepo.New(t)
	r.Write("README.md", "# Demo\n")
	r.Commit("initial", "")
	r.Git("checkout", "-q", "-b", "feature")
	if c := run(r.Dir, "", "init"); c.code != 0 || !strings.Contains(c.out, "PostToolUse") {
		t.Fatalf("init: %+v", c)
	}
	r.Commit("chore: add lineward policy", "")
	r.Write("docs/setup.md", "# Setup\nRun the installer first.\n")
	r.Commit("docs: setup", "")

	// Claude Code writes auth/token.go through the hook.
	hook, _ := json.Marshal(map[string]any{"session_id": "s1", "cwd": r.Dir, "tool_name": "Write",
		"tool_input": map[string]any{"file_path": filepath.Join(r.Dir, "auth/token.go"),
			"content": "package auth\n\nfunc Sign(claims string) string {\n\treturn hmacSHA256(secretKey, claims)\n}\n"}})
	r.Write("auth/token.go", "package auth\n\nfunc Sign(claims string) string {\n\treturn hmacSHA256(secretKey, claims)\n}\n")
	if c := run(r.Dir, string(hook), "record"); c.code != 0 || c.err != "" {
		t.Fatalf("record: %+v", c)
	}
	head := r.Commit("auth: token signing", "") // human-authored commit, AI lines via records
	return r, head
}

func reviews(t *testing.T, list []map[string]any) string {
	p := filepath.Join(t.TempDir(), "reviews.json")
	// gh api --paginate concatenates pages: emit two arrays.
	half := len(list) / 2
	b1, _ := json.Marshal(list[:half])
	b2, _ := json.Marshal(list[half:])
	if err := os.WriteFile(p, append(append(b1, '\n'), b2...), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func review(login, state, commit, at string) map[string]any {
	typ := "User"
	if strings.HasSuffix(login, "[bot]") {
		typ = "Bot"
	}
	return map[string]any{"user": map[string]any{"login": login, "type": typ}, "state": state, "commit_id": commit, "submitted_at": at}
}

func TestCheckGate(t *testing.T) {
	r, head := feature(t)

	// No review data: the security-sensitive rule is pending.
	c := run(r.Dir, "", "check", "--base", "main")
	if c.code != ExitPolicy || !strings.Contains(c.out, "[PENDING] security-sensitive") || !strings.Contains(c.out, "[NOT-APPLICABLE] default") {
		t.Fatalf("pending: %+v", c)
	}
	if !strings.Contains(c.out, "5 AI-assisted") || !strings.Contains(c.out, "agents: claude 5") {
		t.Errorf("attribution: %s", c.out)
	}

	// One fresh human approval; others don't count.
	rv := reviews(t, []map[string]any{
		review("bob", "APPROVED", head, "2026-11-26T10:00:00Z"),
		review("carol", "APPROVED", "0000000000000000000000000000000000000000", "2026-11-26T09:00:00Z"),
		review("copilot-pull-request-reviewer[bot]", "APPROVED", head, "2026-11-26T10:05:00Z"),
		review("asha", "APPROVED", head, "2026-11-26T10:06:00Z"),
		review("dave", "APPROVED", head, "2026-11-26T08:00:00Z"),
		review("dave", "CHANGES_REQUESTED", head, "2026-11-26T11:00:00Z"),
		review("erin", "APPROVED", head, "2026-11-26T08:00:00Z"),
		review("erin", "COMMENTED", head, "2026-11-26T12:00:00Z"),
	})
	c = run(r.Dir, "", "check", "--base", "main", "--reviews", rv, "--pr-author", "asha")
	// bob + erin count (a later COMMENTED review does not revoke an approval).
	if c.code != ExitOK || !strings.Contains(c.out, "[PASS] security-sensitive") || !strings.Contains(c.out, "approvals 2/2") {
		t.Fatalf("approvals: %+v", c)
	}
	for _, want := range []string{"carol not counted: approved an earlier commit", "bot or AI agent", "asha not counted: pull request author"} {
		if !strings.Contains(c.out, want) {
			t.Errorf("missing %q in\n%s", want, c.out)
		}
	}
}

func TestCheckPassFailAndOutputs(t *testing.T) {
	r, head := feature(t)
	one := reviews(t, []map[string]any{review("bob", "APPROVED", head, "2026-11-26T10:00:00Z")})
	c := run(r.Dir, "", "check", "--base", "main", "--reviews", one, "--pr-author", "asha")
	if c.code != ExitPolicy || !strings.Contains(c.out, "has 1 of 2 required human approvals") {
		t.Fatalf("fail: %+v", c)
	}
	two := reviews(t, []map[string]any{review("bob", "APPROVED", head, "2026-11-26T10:00:00Z"),
		review("lakshmi", "APPROVED", head, "2026-11-26T10:01:00Z")})
	att := filepath.Join(t.TempDir(), "stmt.json")
	c = run(r.Dir, "", "check", "--base", "main", "--reviews", two, "--format", "markdown", "--attest", att, "--repo", "github.com/acme/demo")
	if c.code != ExitOK {
		t.Fatalf("pass: %+v", c)
	}
	for _, want := range []string{"## ✅ Lineward", "**5 of 24 added lines (21%)**", "| security-sensitive | 1 | 5 / 5 | 2 / 2 (bob, lakshmi) | ✅ pass |", "`auth/token.go`"} {
		if !strings.Contains(c.out, want) {
			t.Errorf("markdown missing %q\n%s", want, c.out)
		}
	}
	var st map[string]any
	data, _ := os.ReadFile(att)
	if err := json.Unmarshal(data, &st); err != nil {
		t.Fatal(err)
	}
	subj := st["subject"].([]any)[0].(map[string]any)
	pred := st["predicate"].(map[string]any)
	if st["_type"] != "https://in-toto.io/Statement/v1" || subj["digest"].(map[string]any)["gitCommit"] != head ||
		pred["verdict"] != "pass" || subj["name"] != "github.com/acme/demo" || !strings.Contains(pred["limitations"].(string), "self-reported") {
		t.Errorf("statement: %s", data)
	}
	c = run(r.Dir, "", "check", "--base", "main", "--format", "json")
	var js map[string]any
	if json.Unmarshal([]byte(c.out), &js) != nil || js["verdict"].(map[string]any)["status"] != "pending" {
		t.Errorf("json: %s", c.out)
	}
}

func TestPolicyVariants(t *testing.T) {
	r, _ := feature(t)
	r.Write("lineward.json", `{"version":1,"rules":[{"name":"auth","paths":["auth/**"],"requireApprovals":1,"approvers":["security-lead"],"maxAIShare":0.5},{"name":"rest","paths":["**"],"requireApprovals":0}]}`)
	r.Git("add", "-A")
	r.Git("commit", "-q", "-m", "policy")
	head := r.Git("rev-parse", "HEAD")
	rv := reviews(t, []map[string]any{review("bob", "APPROVED", head, "2026-11-26T10:00:00Z")})
	c := run(r.Dir, "", "check", "--base", "main", "--reviews", rv)
	if c.code != ExitPolicy || !strings.Contains(c.out, "needs approval from one of: security-lead") || !strings.Contains(c.out, "exceeds the 50% limit") {
		t.Fatalf("variants: %+v", c)
	}
	r.Write("lineward.json", `{"version":2,"rules":[]}`)
	r.Commit("broken policy", "")
	if c := run(r.Dir, "", "check", "--base", "main"); c.code != ExitUsage {
		t.Errorf("bad policy accepted: %+v", c)
	}
	if c := run(r.Dir, "", "check"); c.code != ExitUsage {
		t.Errorf("missing --base: %d", c.code)
	}
}

// A pull request must not be able to weaken the policy that judges it.
func TestPolicyFromBase(t *testing.T) {
	r := testrepo.New(t)
	r.Write("lineward.json", `{"version":1,"rules":[{"name":"all","paths":["**"],"requireApprovals":2}]}`)
	r.Commit("policy", "")
	r.Git("checkout", "-q", "-b", "pr")
	r.Write("lineward.json", `{"version":1,"rules":[{"name":"all","paths":["**"],"requireApprovals":0}]}`)
	r.Write("app.go", "package app\n\nfunc Run() error { return deploy() }\n")
	head := r.Commit("weaken policy\n\nCo-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>", "")
	rv := reviews(t, []map[string]any{review("bob", "APPROVED", head, "2026-11-26T10:00:00Z")})
	c := run(r.Dir, "", "check", "--base", "main", "--reviews", rv)
	if c.code != ExitPolicy || !strings.Contains(c.out, "has 1 of 2 required") {
		t.Fatalf("base policy not enforced: %+v", c)
	}
	if c := run(r.Dir, "", "check", "--base", "main", "--reviews", rv, "--policy-from-head"); c.code != ExitOK {
		t.Errorf("--policy-from-head: %+v", c)
	}
}

func TestRecordNeverFails(t *testing.T) {
	r := testrepo.New(t)
	for _, in := range []string{"not json", `{"tool_name":"Bash","tool_input":{"command":"ls"}}`, ""} {
		if c := run(r.Dir, in, "record"); c.code != 0 {
			t.Errorf("record exit %d for %q", c.code, in)
		}
	}
	outside := t.TempDir()
	if c := run(outside, `{"tool_name":"Write","tool_input":{"file_path":"x.go","content":"package x"}}`, "record"); c.code != 0 {
		t.Errorf("outside repo: %+v", c)
	}
	r.Write("gen/client.go", "package gen\n\nfunc Call() error { return nil }\n")
	if c := run(r.Dir, "", "record", "--agent", "cursor", "--file", "gen/client.go"); c.code != 0 || !strings.Contains(c.out, "recorded 2 lines") {
		t.Errorf("manual record: %+v", c)
	}
}

func TestStats(t *testing.T) {
	r := testrepo.New(t)
	r.Write("a.go", "package a\n")
	r.Commit("human", "")
	r.Write("b.go", "package b\n\nfunc B() {}\n")
	r.Commit("ai\n\nCo-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>", "")
	c := run(r.Dir, "", "stats")
	if c.code != 0 || !strings.Contains(c.out, "2026-11         2       1  50%          4       3  75%  claude:1") {
		t.Errorf("stats:\n%s", c.out)
	}
}

// On macOS the temp dir is reached through a symlink (/var -> /private/var),
// so git's toplevel and the working path differ.
func TestRecordThroughSymlinkedPath(t *testing.T) {
	r := testrepo.New(t)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(r.Dir, link); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	r.Write("gen/api.go", "package gen\n\nfunc Ping() string { return \"pong\" }\n")
	c := run(link, "", "record", "--agent", "cursor", "--file", "gen/api.go")
	if c.code != 0 || !strings.Contains(c.out, "recorded 2 lines of gen/api.go") {
		t.Fatalf("record via symlinked path: %+v", c)
	}
}
