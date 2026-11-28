# Changelog

## [Unreleased]

### Added
- `lineward check`: line-level AI attribution of a PR, using git blame over the added lines.
  - Commit signals: co-author trailers, AI trailers and agent bot identities for Claude, Copilot, Cursor, Devin, Codex, Gemini, aider, OpenHands and Amazon Q, plus custom patterns.
  - Content-hash line records.
- `lineward record`: Claude Code `PostToolUse` hook that records new lines only, hashes session IDs, and never fails the tool call. A `--file` mode covers other tools.
- Policy: path rules with gitignore globs, required human approvals, named approvers, a maximum AI share, and an ignore list. The policy is read from the merge base so a PR cannot weaken its own gate.
- GitHub review ingestion: latest review per user, fresh approvals only, and exclusion of bots, AI reviewers and the PR author.
- Text, JSON and Markdown reports, plus an in-toto v1 Statement with the head commit as subject.
- `lineward stats`: monthly AI-assisted share of commits and lines.
- Composite GitHub Action with job summary and attestation artifact.
