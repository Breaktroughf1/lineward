# Changelog

## Unreleased

### Changed
- The npm package is published as `@breaktroughf1/lineward` under the Breaktroughf1 npm organization (`npx @breaktroughf1/lineward`). The command it installs is still `lineward`; the PyPI, Homebrew, Go and container names are unchanged.

### Security
- Built with Go 1.27.5, which fixes standard-library vulnerabilities in net/http and encoding/json (including GO-2026-7038 and GO-2026-7049) that govulncheck reports as reachable from Go 1.27.4.

## v0.1.1 — 2026-12-04

### Changed
- The GitHub Action is now named "Lineward Check" so it can be listed on GitHub Marketplace, where the name "Lineward" belongs to an existing account. Workflows that use `Breaktroughf1/lineward@…` are unaffected, and the CLI and its npm and PyPI packages are unchanged.

## v0.1.0 — 2026-11-28

First release.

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

### Distribution
- Distribution: Homebrew (`breaktroughf1/tap/lineward`), npm (`lineward`), PyPI (`lineward`) and a signed container image (`ghcr.io/breaktroughf1/lineward`). The npm and PyPI packages download the release archive and check it against SHA-256 values pinned from the Sigstore-verified `checksums.txt`.

### Security
- Built with Go 1.27.4; Go 1.24 has standard-library vulnerabilities. CI runs govulncheck, CodeQL and OpenSSF Scorecard.
- Every GitHub Action is pinned to a commit SHA.
- Releases are signed as a Sigstore bundle (`checksums.txt.sigstore.json`) and carry SLSA provenance and SBOMs.
