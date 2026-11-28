// Package approvals reads GitHub pull request reviews and decides which
// approvals come from humans and still count.
package approvals

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
)

// Review is the subset of a GitHub review object Lineward uses
// (GET /repos/{owner}/{repo}/pulls/{n}/reviews).
type Review struct {
	ID   int64 `json:"id"`
	User struct {
		Login string `json:"login"`
		Type  string `json:"type"`
	} `json:"user"`
	State       string `json:"state"`
	CommitID    string `json:"commit_id"`
	SubmittedAt string `json:"submitted_at"`
}

// Load reads reviews; accepts one array or concatenated arrays, as
// `gh api --paginate` emits.
func Load(path string) ([]Review, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	var all []Review
	for {
		var page []Review
		err := dec.Decode(&page)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		all = append(all, page...)
	}
	return all, nil
}

// KnownAIReviewers are AI review accounts that are not marked as bots.
// Bot-type accounts and "[bot]" logins are always excluded as well.
var KnownAIReviewers = map[string]bool{"copilot": true, "copilot-pull-request-reviewer": true, "coderabbitai": true,
	"claude": true, "gemini-code-assist": true, "devin-ai-integration": true}

// Options control which approvals count.
type Options struct {
	PRAuthor string
	HeadSHA  string // with Fresh, approvals must be on this commit
	Fresh    bool
	// IsAgent reports logins of AI agents, whose approvals never count.
	IsAgent func(login string) bool
}

// Excluded explains why an approval was not counted.
type Excluded struct {
	Login  string `json:"login"`
	Reason string `json:"reason"`
}

// Count returns logins whose latest review is a valid human approval.
func Count(reviews []Review, o Options) ([]string, []Excluded) {
	sort.SliceStable(reviews, func(i, j int) bool {
		if reviews[i].SubmittedAt != reviews[j].SubmittedAt {
			return reviews[i].SubmittedAt < reviews[j].SubmittedAt
		}
		return reviews[i].ID < reviews[j].ID
	})
	latest := map[string]Review{}
	for _, r := range reviews {
		// COMMENTED reviews do not change approval status on GitHub.
		if r.State == "COMMENTED" || r.State == "PENDING" {
			continue
		}
		latest[strings.ToLower(r.User.Login)] = r
	}
	var ok []string
	var excluded []Excluded
	logins := make([]string, 0, len(latest))
	for l := range latest {
		logins = append(logins, l)
	}
	sort.Strings(logins)
	for _, l := range logins {
		r := latest[l]
		login := r.User.Login
		switch {
		case r.State != "APPROVED":
		case r.User.Type == "Bot" || strings.HasSuffix(login, "[bot]") || (o.IsAgent != nil && o.IsAgent(login)):
			excluded = append(excluded, Excluded{login, "bot or AI agent"})
		case strings.EqualFold(login, o.PRAuthor):
			excluded = append(excluded, Excluded{login, "pull request author"})
		case o.Fresh && o.HeadSHA != "" && r.CommitID != o.HeadSHA:
			excluded = append(excluded, Excluded{login, "approved an earlier commit"})
		default:
			ok = append(ok, login)
		}
	}
	if ok == nil {
		ok = []string{}
	}
	return ok, excluded
}
