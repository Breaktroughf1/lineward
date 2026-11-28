// Package agents recognises AI coding agents from commit metadata.
//
// Detection relies on what agents and their users disclose: co-author
// trailers, bot authors and explicit AI trailers. Undisclosed AI use cannot
// be detected.
package agents

import (
	"regexp"
	"sort"
	"strings"

	"github.com/Breaktroughf1/lineward/internal/git"
)

// Signal is evidence that a commit was AI-assisted.
type Signal struct {
	Agent  string `json:"agent"`
	Source string `json:"source"` // trailer, author, committer, message
	Value  string `json:"value"`
}

// Pattern recognises one agent.
type Pattern struct {
	Agent string
	// Match against a co-author/AI trailer value or an author "Name <email>".
	Re *regexp.Regexp
}

// Builtin patterns. Order matters: the first match names the agent.
var Builtin = []Pattern{
	{"claude", regexp.MustCompile(`(?i)<noreply@anthropic\.com>|claude\[bot\]|\bclaude (code|opus|sonnet|haiku|fable)\b`)},
	{"github-copilot", regexp.MustCompile(`(?i)copilot(-swe-agent)?(\[bot\])?|<\d+\+copilot@users\.noreply\.github\.com>`)},
	{"cursor", regexp.MustCompile(`(?i)<cursoragent@cursor\.com>|\bcursor agent\b`)},
	{"devin", regexp.MustCompile(`(?i)devin-ai-integration(\[bot\])?|<devin@cognition`)},
	{"openai-codex", regexp.MustCompile(`(?i)\bcodex\b|chatgpt-codex-connector|<[^>]*@openai\.com>`)},
	{"gemini", regexp.MustCompile(`(?i)gemini-code-assist|<[^>]*gemini[^>]*@google\.com>|\bgemini cli\b`)},
	{"aider", regexp.MustCompile(`(?i)\(aider\)|\baider\b`)},
	{"openhands", regexp.MustCompile(`(?i)openhands|all-hands\.dev`)},
	{"amazon-q", regexp.MustCompile(`(?i)amazon q developer|amazon-q`)},
}

var (
	trailerRe   = regexp.MustCompile(`(?im)^(co-authored-by|assisted-by|generated-by|ai-assisted|ai-agent|x-ai-model):\s*(.+)$`)
	generatedRe = regexp.MustCompile(`(?i)generated with \[?claude code|🤖 generated with`)
)

// Detector applies built-in and custom patterns.
type Detector struct {
	Patterns []Pattern
}

// New returns a detector with extra patterns (agent → regex) appended.
func New(extra map[string]string) (*Detector, error) {
	d := &Detector{Patterns: append([]Pattern{}, Builtin...)}
	keys := make([]string, 0, len(extra))
	for k := range extra {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, agent := range keys {
		re, err := regexp.Compile("(?i)" + extra[agent])
		if err != nil {
			return nil, err
		}
		d.Patterns = append([]Pattern{{agent, re}}, d.Patterns...)
	}
	return d, nil
}

func (d *Detector) match(s string) string {
	for _, p := range d.Patterns {
		if p.Re.MatchString(s) {
			return p.Agent
		}
	}
	return ""
}

// Detect returns the AI signals in a commit, if any.
func (d *Detector) Detect(c git.Commit) []Signal {
	var out []Signal
	for _, m := range trailerRe.FindAllStringSubmatch(c.Message, -1) {
		key, val := strings.ToLower(m[1]), strings.TrimSpace(m[2])
		agent := d.match(val)
		if agent == "" && key != "co-authored-by" {
			// Explicit AI trailers count even for unknown tools.
			if key == "ai-assisted" && !isTruthy(val) {
				continue
			}
			agent = "unknown-ai"
		}
		if agent != "" {
			out = append(out, Signal{Agent: agent, Source: "trailer:" + key, Value: val})
		}
	}
	if a := d.match(c.AuthorName + " <" + c.AuthorEmail + ">"); a != "" && isAgentIdentity(c.AuthorName, c.AuthorEmail) {
		out = append(out, Signal{Agent: a, Source: "author", Value: c.AuthorName + " <" + c.AuthorEmail + ">"})
	}
	if a := d.match(c.CommitterName + " <" + c.CommitterEmail + ">"); a != "" && isAgentIdentity(c.CommitterName, c.CommitterEmail) &&
		c.CommitterEmail != c.AuthorEmail {
		out = append(out, Signal{Agent: a, Source: "committer", Value: c.CommitterName + " <" + c.CommitterEmail + ">"})
	}
	if generatedRe.MatchString(c.Message) && len(out) == 0 {
		out = append(out, Signal{Agent: "claude", Source: "message", Value: "Generated with Claude Code"})
	}
	return out
}

// isAgentIdentity avoids flagging humans whose names merely contain a word
// like "cursor": authors must look like bots or agent-managed identities.
func isAgentIdentity(name, email string) bool {
	s := strings.ToLower(name + " " + email)
	return strings.Contains(s, "[bot]") || strings.Contains(s, "(aider)") || strings.Contains(s, "noreply@anthropic.com") ||
		strings.Contains(s, "cursoragent@") || strings.Contains(s, "copilot") || strings.Contains(s, "devin") ||
		strings.Contains(s, "openhands") || strings.Contains(s, "codex")
}

func isTruthy(v string) bool {
	v = strings.ToLower(strings.TrimSpace(v))
	return v == "true" || v == "yes" || v == "1" || v == "y"
}

// Primary returns the agent of the first signal, or "".
func Primary(s []Signal) string {
	if len(s) == 0 {
		return ""
	}
	return s[0].Agent
}
