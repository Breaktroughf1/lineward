// Package policy loads lineward.json and decides whether AI-assisted
// changes have the human review they need.
package policy

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/Breaktroughf1/lineward/internal/attrib"
)

// Rule applies to the paths it matches (first matching rule wins).
type Rule struct {
	Name             string   `json:"name"`
	Paths            []string `json:"paths"`
	RequireApprovals int      `json:"requireApprovals"`
	Approvers        []string `json:"approvers,omitempty"`  // at least one approval must come from these logins
	MaxAIShare       *float64 `json:"maxAIShare,omitempty"` // fail when AI-assisted share of added lines exceeds this
	AppliesTo        string   `json:"appliesTo,omitempty"`  // "ai" (default): only when AI-assisted lines exist; "all"
	matchers         []*regexp.Regexp
}

// Policy is lineward.json.
type Policy struct {
	Version               int               `json:"version"`
	Ignore                []string          `json:"ignore,omitempty"`
	Agents                map[string]string `json:"agents,omitempty"` // extra agent detection regexes
	RequireFreshApprovals *bool             `json:"requireFreshApprovals,omitempty"`
	Rules                 []Rule            `json:"rules"`
	ignore                []*regexp.Regexp
	Digest                string `json:"-"`
	Path                  string `json:"-"`
}

// Default is written by `lineward init`.
const Default = `{
  "version": 1,
  "ignore": ["**/*.lock", "**/package-lock.json", "**/go.sum", "vendor/**", "**/*.min.js", "**/*.snap"],
  "requireFreshApprovals": true,
  "rules": [
    {
      "name": "security-sensitive",
      "paths": ["auth/**", "**/auth/**", "crypto/**", "**/crypto/**", "infra/**", "**/*.tf", ".github/workflows/**", "**/migrations/**"],
      "requireApprovals": 2
    },
    {
      "name": "default",
      "paths": ["**"],
      "requireApprovals": 1
    }
  ]
}
`

// Glob compiles a gitignore-style pattern: "*" stays within a path
// segment, "**" spans segments, and a pattern without "/" matches at any
// depth.
func Glob(p string) (*regexp.Regexp, error) {
	p = strings.TrimPrefix(p, "/")
	if !strings.Contains(p, "/") {
		p = "**/" + p
	}
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(p); i++ {
		c := p[i]
		switch {
		case strings.HasPrefix(p[i:], "**/"):
			b.WriteString("(?:.*/)?")
			i += 2
		case strings.HasPrefix(p[i:], "**"):
			b.WriteString(".*")
			i++
		case c == '*':
			b.WriteString("[^/]*")
		case c == '?':
			b.WriteString("[^/]")
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	b.WriteString("$")
	return regexp.Compile(b.String())
}

// Parse validates and compiles a policy.
func Parse(data []byte) (*Policy, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var p Policy
	if err := dec.Decode(&p); err != nil {
		return nil, fmt.Errorf("policy: %w", err)
	}
	if p.Version != 1 {
		return nil, errors.New("policy: version must be 1")
	}
	if len(p.Rules) == 0 {
		return nil, errors.New("policy: at least one rule is required")
	}
	for _, g := range p.Ignore {
		re, err := Glob(g)
		if err != nil {
			return nil, fmt.Errorf("policy: ignore %q: %w", g, err)
		}
		p.ignore = append(p.ignore, re)
	}
	names := map[string]bool{}
	for i := range p.Rules {
		r := &p.Rules[i]
		if r.Name == "" || names[r.Name] {
			return nil, fmt.Errorf("policy: rule %d needs a unique name", i+1)
		}
		names[r.Name] = true
		if len(r.Paths) == 0 {
			return nil, fmt.Errorf("policy: rule %q has no paths", r.Name)
		}
		if r.AppliesTo == "" {
			r.AppliesTo = "ai"
		}
		if r.AppliesTo != "ai" && r.AppliesTo != "all" {
			return nil, fmt.Errorf("policy: rule %q: appliesTo must be \"ai\" or \"all\"", r.Name)
		}
		if r.RequireApprovals < 0 || r.RequireApprovals > 10 {
			return nil, fmt.Errorf("policy: rule %q: requireApprovals must be 0-10", r.Name)
		}
		if r.MaxAIShare != nil && (*r.MaxAIShare < 0 || *r.MaxAIShare > 1) {
			return nil, fmt.Errorf("policy: rule %q: maxAIShare must be between 0 and 1", r.Name)
		}
		for _, g := range r.Paths {
			re, err := Glob(g)
			if err != nil {
				return nil, fmt.Errorf("policy: rule %q path %q: %w", r.Name, g, err)
			}
			r.matchers = append(r.matchers, re)
		}
	}
	sum := sha256.Sum256(data)
	p.Digest = hex.EncodeToString(sum[:])
	return &p, nil
}

// Load reads a policy file.
func Load(path string) (*Policy, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	p, err := Parse(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	p.Path = path
	return p, nil
}

// Ignored reports whether a path is excluded from attribution.
func (p *Policy) Ignored(path string) bool {
	for _, re := range p.ignore {
		if re.MatchString(path) {
			return true
		}
	}
	return false
}

// Fresh reports whether approvals must be on the head commit.
func (p *Policy) Fresh() bool { return p.RequireFreshApprovals == nil || *p.RequireFreshApprovals }

// RuleFor returns the first rule matching path, or nil.
func (p *Policy) RuleFor(path string) *Rule {
	for i := range p.Rules {
		for _, re := range p.Rules[i].matchers {
			if re.MatchString(path) {
				return &p.Rules[i]
			}
		}
	}
	return nil
}

// Statuses.
const (
	Pass    = "pass"
	Fail    = "fail"
	Pending = "pending" // approvals not known yet
	NA      = "not-applicable"
)

// RuleResult is the outcome for one rule.
type RuleResult struct {
	Name      string   `json:"name"`
	Files     []string `json:"files"`
	Added     int      `json:"addedLines"`
	AI        int      `json:"aiAssistedLines"`
	Required  int      `json:"requiredApprovals"`
	Approvals []string `json:"approvals"`
	Status    string   `json:"status"`
	Reasons   []string `json:"reasons,omitempty"`
}

// Verdict is the overall outcome.
type Verdict struct {
	Status string       `json:"status"`
	Rules  []RuleResult `json:"rules"`
}

// Evaluate applies the policy. approvals is nil when review data is not
// available (rules needing approvals are then pending).
func (p *Policy) Evaluate(a *attrib.Analysis, approvals []string) Verdict {
	byRule := map[string]*RuleResult{}
	var order []string
	for _, f := range a.Files {
		r := p.RuleFor(f.Path)
		if r == nil {
			continue
		}
		rr := byRule[r.Name]
		if rr == nil {
			rr = &RuleResult{Name: r.Name, Required: r.RequireApprovals, Files: []string{}, Approvals: []string{}}
			byRule[r.Name] = rr
			order = append(order, r.Name)
		}
		rr.Files = append(rr.Files, f.Path)
		rr.Added += f.Added
		rr.AI += f.AI
	}
	v := Verdict{Status: Pass, Rules: []RuleResult{}}
	sort.SliceStable(order, func(i, j int) bool { return p.index(order[i]) < p.index(order[j]) })
	for _, name := range order {
		rr := byRule[name]
		r := &p.Rules[p.index(name)]
		rr.Status = Pass
		if r.AppliesTo == "ai" && rr.AI == 0 {
			rr.Status = NA
			v.Rules = append(v.Rules, *rr)
			continue
		}
		if r.MaxAIShare != nil && rr.Added > 0 {
			share := float64(rr.AI) / float64(rr.Added)
			if share > *r.MaxAIShare {
				rr.Status = Fail
				rr.Reasons = append(rr.Reasons, fmt.Sprintf("AI-assisted share %.0f%% exceeds the %.0f%% limit", share*100, *r.MaxAIShare*100))
			}
		}
		if r.RequireApprovals > 0 || len(r.Approvers) > 0 {
			if approvals == nil {
				if rr.Status == Pass {
					rr.Status = Pending
				}
				rr.Reasons = append(rr.Reasons, fmt.Sprintf("needs %d human approval(s); review data not provided", r.RequireApprovals))
			} else {
				rr.Approvals = append(rr.Approvals, approvals...)
				if len(approvals) < r.RequireApprovals {
					rr.Status = Fail
					rr.Reasons = append(rr.Reasons, fmt.Sprintf("has %d of %d required human approvals", len(approvals), r.RequireApprovals))
				}
				if len(r.Approvers) > 0 && !slices.ContainsFunc(approvals, func(a string) bool {
					return slices.ContainsFunc(r.Approvers, func(b string) bool { return strings.EqualFold(a, b) })
				}) {
					rr.Status = Fail
					rr.Reasons = append(rr.Reasons, "needs approval from one of: "+strings.Join(r.Approvers, ", "))
				}
			}
		}
		v.Rules = append(v.Rules, *rr)
	}
	for _, rr := range v.Rules {
		switch {
		case rr.Status == Fail:
			v.Status = Fail
		case rr.Status == Pending && v.Status != Fail:
			v.Status = Pending
		}
	}
	return v
}

func (p *Policy) index(name string) int {
	for i, r := range p.Rules {
		if r.Name == name {
			return i
		}
	}
	return -1
}
