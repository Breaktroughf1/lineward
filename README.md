# Lineward

[![ci](https://github.com/Breaktroughf1/lineward/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/Breaktroughf1/lineward/actions/workflows/ci.yml)
[![OpenSSF Scorecard](https://api.scorecard.dev/projects/github.com/Breaktroughf1/lineward/badge)](https://scorecard.dev/viewer/?uri=github.com/Breaktroughf1/lineward)
[![License: Apache-2.0](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE)

**Who wrote it, who checked it, signed.** Lineward finds the AI-assisted lines in a pull request and enforces path-scoped human review on them, for example "AI-assisted changes under `auth/` or `*.tf` need two human approvals". It then emits an in-toto attestation you can sign and keep as evidence.

```text
$ lineward check --base origin/main --reviews reviews.json --pr-author asha
Lineward 676ec3406d02..b73bb904b104: 3 commits (1 AI-assisted), 24 added lines, 5 AI-assisted (21%)
  agents: claude 5

  [FAIL] security-sensitive: 1 files, 5/5 lines AI-assisted, approvals 1/2
      has 1 of 2 required human approvals

  [NOT-APPLICABLE] default: 2 files, 0/19 lines AI-assisted
  approval by copilot-pull-request-reviewer[bot] not counted: bot or AI agent

verdict: FAIL
```

## How attribution works

Lineward attributes every **line added by the PR** (its `git blame` at the head commit) using signals that agents and developers disclose:

1. **Commit signals.** A line belongs to an AI-assisted commit when that commit carries:
   - a co-author trailer for a known agent, e.g. `Co-Authored-By: Claude … <noreply@anthropic.com>`, Copilot, Cursor Agent, Devin, Codex, Gemini, OpenHands, Amazon Q;
   - an explicit trailer (`Assisted-by:`, `Generated-by:`, `AI-Assisted: true`);
   - an agent bot as author or committer (`copilot-swe-agent[bot]`, `devin-ai-integration[bot]`, aider's `Name (aider)`).

   Add your own tools with `"agents": {"windsurf": "windsurf"}` in the policy.
2. **Line records.** These cover AI lines inside human commits. `lineward record` runs as a Claude Code `PostToolUse` hook and appends content fingerprints of the lines the agent wrote to `.lineward/attribution.jsonl`. You commit that file with your change.
   - Fingerprints are of content, not line numbers, so they survive edits, moves and rebases.
   - For `Edit` calls only genuinely new lines are recorded, not the surrounding context.
   - Session IDs are hashed.
   - For other tools, run `lineward record --agent cursor --file path`.

Everything is labelled **AI-assisted**: this is process evidence of *disclosed* assistance, not forensic proof. Undisclosed AI use cannot be detected by any tool reading git.

## Install

| Channel | Command |
|---|---|
| Homebrew | `brew install breaktroughf1/tap/lineward` |
| npm | `npx @breaktroughf1/lineward check --base origin/main` |
| PyPI | `uvx lineward check --base origin/main` or `pipx install lineward` |
| Go | `go install github.com/Breaktroughf1/lineward/cmd/lineward@latest` |
| Container | `docker run --rm -v "$PWD:/src:ro" ghcr.io/breaktroughf1/lineward version` |
| Binaries | [GitHub releases](https://github.com/Breaktroughf1/lineward/releases) |

The npm and PyPI packages contain no binary: on first run they download the release archive for your platform and refuse it unless its SHA-256 matches the value pinned from the release's Sigstore-verified `checksums.txt`.

```bash
lineward init     # writes lineward.json and prints the Claude Code hook config
```

Add the printed hook to `.claude/settings.json`:

```json
{ "hooks": { "PostToolUse": [ { "matcher": "Write|Edit|MultiEdit",
  "hooks": [ { "type": "command", "command": "lineward record" } ] } ] } }
```

`lineward record` never fails the agent's tool call; problems are reported on stderr.

## Policy (`lineward.json`)

```json
{
  "version": 1,
  "ignore": ["**/*.lock", "vendor/**"],
  "requireFreshApprovals": true,
  "rules": [
    { "name": "security-sensitive", "paths": ["auth/**", "crypto/**", "**/*.tf", ".github/workflows/**"],
      "requireApprovals": 2, "approvers": ["security-lead", "cto"] },
    { "name": "generated-tests", "paths": ["**/*_test.go"], "requireApprovals": 1, "maxAIShare": 0.9 },
    { "name": "default", "paths": ["**"], "requireApprovals": 1 }
  ]
}
```

**Rules**
- Each file uses the **first matching rule**, with gitignore-style globs.
- A rule applies only when its files contain AI-assisted lines. Use `"appliesTo": "all"` to always apply it.
- `approvers` requires at least one approval from the listed logins.
- `maxAIShare` caps the AI-assisted fraction of added lines in the rule's files.

**Which approvals count.** A reviewer's latest non-comment review must be `APPROVED`, on the current head commit when `requireFreshApprovals` is set, and from a human. Bots, known AI reviewers and the PR author are excluded, and the report shows why each was excluded.

**The policy is read from the PR's merge base**, so a pull request cannot weaken the rules that judge it. On first adoption, when the base has no policy, Lineward uses the head's policy. `--policy-from-head` overrides this for trusted contexts.

## GitHub Action

See [examples/lineward-workflow.yml](examples/lineward-workflow.yml). Use `fetch-depth: 0`, and trigger on `pull_request_review` so the check re-runs on approval. The Action:
- reads reviews with the job token (`pull-requests: read`);
- writes the summary table to the job page;
- uploads `lineward.intoto.json`.

Make the check required in branch protection.

## Attestation

`--attest file` writes an [in-toto v1 Statement](https://github.com/in-toto/attestation/blob/main/spec/v1/statement.md):
- **Subject:** the head commit (`gitCommit` digest).
- **Predicate type:** `https://github.com/Breaktroughf1/lineward/ai-provenance/v1`.
- **Predicate:** the range, AI-assisted totals and agents, each rule's outcome with the named human approvers, the policy's path and SHA-256, the verdict, and the limitations statement.

Sign it with Sigstore:

```bash
cosign attest-blob --predicate <(jq .predicate lineward.intoto.json) \
  --type https://github.com/Breaktroughf1/lineward/ai-provenance/v1 --yes --bundle lineward.sigstore.json lineward.intoto.json
```

## Repository statistics

```bash
lineward stats --since 2026-01-01
```

Example output (illustrative numbers):

```text
month     commits   AI commits      lines     AI lines  agents
2026-10        84      31  37%       9120     4410  48%  claude:22 github-copilot:9
```

`stats` is commit-level: every line of an AI-assisted commit counts. Use `check` for line-level numbers.

## Exit codes

| Code | Meaning |
|---|---|
| 0 | Pass |
| 1 | Policy failed, or approvals are pending (no review data) |
| 2 | Usage error |
| 3 | Runtime error |

## Not yet supported

- **Agent Trace and agentdiff formats** are planned once their schemas stabilise. Today, use commit trailers, the hook, or `record --file`.
- **Team-based approvers** (`@org/team`) aren't supported; list individual logins.
- **GitLab and Bitbucket review ingestion** is not implemented.

## Verifying a release

```bash
cosign verify-blob --bundle checksums.txt.sigstore.json \
  --certificate-identity "https://github.com/Breaktroughf1/lineward/.github/workflows/release.yml@refs/tags/vX.Y.Z" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com checksums.txt
```

```bash
sha256sum --ignore-missing -c checksums.txt
```

```bash
gh attestation verify lineward_X.Y.Z_linux_amd64.tar.gz --repo Breaktroughf1/lineward
```

## License

Apache-2.0
