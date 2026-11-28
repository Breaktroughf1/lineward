// Package testrepo builds throwaway git repositories for tests.
package testrepo

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Repo is a temporary git repository.
type Repo struct {
	T   testing.TB
	Dir string
}

// New creates an empty repository on branch main.
func New(t testing.TB) *Repo {
	t.Helper()
	r := &Repo{T: t, Dir: t.TempDir()}
	r.Git("init", "-q", "-b", "main")
	r.Git("config", "user.name", "Asha Human")
	r.Git("config", "user.email", "asha@example.com")
	r.Git("config", "commit.gpgsign", "false")
	return r
}

// Git runs git and returns trimmed output.
func (r *Repo) Git(args ...string) string {
	r.T.Helper()
	cmd := exec.Command("git", args...) //nolint:gosec // test helper; args come from the test itself
	cmd.Dir = r.Dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_DATE=2026-11-20T10:00:00Z", "GIT_COMMITTER_DATE=2026-11-20T10:00:00Z")
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.T.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// Write writes a file (creating directories).
func (r *Repo) Write(path, content string) {
	r.T.Helper()
	p := filepath.Join(r.Dir, path)
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		r.T.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil { //nolint:gosec // test helper writing inside its own temp repo
		r.T.Fatal(err)
	}
}

// Append appends to a file.
func (r *Repo) Append(path, content string) {
	r.T.Helper()
	old, _ := os.ReadFile(filepath.Join(r.Dir, path))
	r.Write(path, string(old)+content)
}

// Commit stages everything and commits. author may be "" for the default.
func (r *Repo) Commit(msg, author string) string {
	r.T.Helper()
	r.Git("add", "-A")
	args := []string{"commit", "-q", "-m", msg}
	if author != "" {
		args = append(args, "--author", author)
	}
	r.Git(args...)
	return r.Git("rev-parse", "HEAD")
}
