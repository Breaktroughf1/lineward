package agents

import (
	"testing"

	"github.com/Breaktroughf1/lineward/internal/git"
)

func TestDetect(t *testing.T) {
	d, _ := New(map[string]string{"windsurf": `windsurf`})
	cases := []struct {
		name string
		c    git.Commit
		want string
	}{
		{"claude trailer", git.Commit{Message: "fix\n\nCo-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>\n"}, "claude"},
		{"claude code footer", git.Commit{Message: "feat\n\n🤖 Generated with [Claude Code](https://claude.com/claude-code)\n"}, "claude"},
		{"copilot co-author", git.Commit{Message: "x\n\nCo-authored-by: Copilot <175728472+Copilot@users.noreply.github.com>"}, "github-copilot"},
		{"copilot bot author", git.Commit{AuthorName: "Copilot", AuthorEmail: "198982749+Copilot@users.noreply.github.com"}, "github-copilot"},
		{"cursor", git.Commit{Message: "x\n\nCo-authored-by: Cursor Agent <cursoragent@cursor.com>"}, "cursor"},
		{"devin bot", git.Commit{AuthorName: "devin-ai-integration[bot]", AuthorEmail: "158243242+devin-ai-integration[bot]@users.noreply.github.com"}, "devin"},
		{"aider", git.Commit{AuthorName: "Asha (aider)", AuthorEmail: "asha@example.com"}, "aider"},
		{"generic trailer", git.Commit{Message: "x\n\nAssisted-by: SomeNewTool v2"}, "unknown-ai"},
		{"custom pattern", git.Commit{Message: "x\n\nCo-authored-by: Windsurf <bot@windsurf.com>"}, "windsurf"},
		{"human named Claude", git.Commit{AuthorName: "Claude Dupont", AuthorEmail: "claude@dupont.fr",
			Message: "x\n\nCo-authored-by: Claude Dupont <claude@dupont.fr>"}, ""},
		{"human named Cursor", git.Commit{AuthorName: "Cursor Smith", AuthorEmail: "cs@example.com"}, ""},
		{"human co-author", git.Commit{Message: "x\n\nCo-authored-by: Ravi K <ravi@example.com>"}, ""},
		{"AI-Assisted: no", git.Commit{Message: "x\n\nAI-Assisted: no"}, ""},
	}
	for _, c := range cases {
		if got := Primary(d.Detect(c.c)); got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
}
