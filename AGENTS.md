# AGENTS.md

Instructions for AI coding agents working on Better Go Playground.
For project structure and setup, read the docs below rather than guessing.

## Where to look

| Document                                                       | Purpose                                                                                                   |
| -------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------- |
| [`HACKING.md`](./HACKING.md)                                   | Project components (BE, FE, WASM, tools), dev environment setup, first-time setup and run commands.       |
| [`CONTRIBUTING.md`](./CONTRIBUTING.md)                         | Contribution process (bugs, patches, features).                                                           |
| [`cmd/README.md`](./cmd/README.md)                             | Overview of the programs under `cmd/`.                                                                    |
| [`docs/deployment`](./docs/deployment/README.md)               | Deployment guides (Docker, systemd, gcloud).                                                              |
| [`Makefile`](./Makefile), [`build.mk`](./build.mk)             | Source of truth for build, run, codegen (`make gen`) and asset targets. Prefer `make` targets over ad-hoc commands. |
| [`.golangci.yml`](./.golangci.yml)                             | Go lint configuration.                                                                                    |
| [`.github/pull_request_template.md`](./.github/pull_request_template.md) | Required PR template.                                                                           |

## Source layout

Top-level directories only. To learn about nested packages, read their package doc comments and `README.md` files, e.g. `go list -f '{{.ImportPath}}: {{.Doc}}' ./...`. Many packages have no doc comment yet, so fall back to reading the code.

| Path        | Purpose                                                                    |
| ----------- | -------------------------------------------------------------------------- |
| `cmd/`      | Buildable binaries: the API server (BE entry point) and WASM programs for the FE. |
| `internal/` | Private Go packages used by the BE and WASM programs.                      |
| `pkg/`      | Shared, importable (public) Go packages.                                   |
| `tools/`    | Asset generators used by the build.                                        |
| `web/`      | FE app (TypeScript, React, Vite).                                          |
| `build/`    | Dockerfiles, systemd unit and install script.                              |
| `*.mk`      | Make includes for build and Docker targets, used by the `Makefile`.        |
| `docs/`     | Deployment docs and images.                                                |


## Environment

1. Use the GitHub CLI (`gh`) for all GitHub interactions (issues, PRs, checks), including API calls via `gh api`. Use a built-in GitHub tool or connector only if `gh` cannot complete the operation. Never use `curl` to call the GitHub API. If neither `gh` nor a connector can complete the operation, report the blocker.
2. The project uses a Nix dev flake. If `IN_NIX_SHELL` is undefined, prefix project toolchain commands (Make, Go, Node.js, Yarn, and linters) with `nix develop -c`, e.g. `nix develop -c make wasm`. Inside the dev shell, run these commands directly.
   - Run Git, `gh`, review tools such as Crit, and ordinary shell operations such as reading or editing files directly.
   - If Nix is not installed, use the manual prerequisites from [HACKING.md](./HACKING.md#manual-prerequisites).
3. To read dependency source code, look locally first instead of fetching it from the web:
   - JS/TS: `web/node_modules/`.
   - Go: the module cache (`go env GOMODCACHE`), e.g. `$(go env GOMODCACHE)/github.com/foo/bar@v1.2.3`.
   - Exception: fetching upstream source is fine for JS/TS libraries that ship only minified or precompiled files in `node_modules`.

## Planning & work

Plans and agent memory live in `plans/` (git-ignored, local only).

- **Before planning**, read `plans/memory/`.
- Store plans in `plans/`.
- Store persistent memory in `plans/memory/`. Use it for project knowledge instead of the agent's built-in memory:
  - General accumulated knowledge that is not tied to a specific task.
  - Lessons learned: when you missed something, made a mistake, or the user corrected you, write a short note so the next session avoids it. State the rule and why. For example: "Run `make preinstall` in a new worktree before `yarn` commands; otherwise they fail on missing `node_modules`."
  - Keep one topic per file with a descriptive name (e.g. `plans/memory/worktree-setup.md`). Update an existing note instead of adding a duplicate, and remove notes that turn out wrong.
- For an epic made of multiple sub-tasks:
  - Put the epic document in `plans/` and sub-task documents in `plans/<epic>/`.
  - Use the epic document to store context shared among sub-tasks.
- After making a plan, give it to the user for review (see [Review tools](#review-tools)).

**Trivial changes** (a typo or a micro-fix) may skip the plan, plan review and worktree. They still go on a separate branch.

### After the plan is approved

1. Create a worktree per task in `worktrees/` and work there on a separate branch.
   - Run `make preinstall` in a fresh worktree.
   - Run `make wasm` and `make go-index` too if the work needs the front-end running in a browser.
2. If your harness supports sub-agents, prefer delegating the implementation to them, then review their work yourself before handing it to the user.
   - Point each sub-agent at the plan document and its worktree.
   - Run sub-agents in parallel only for independent sub-tasks, each in its own worktree.
   - You own the result: read the diff and run the checks below rather than trusting a sub-agent's summary.
3. Do **not** commit unless the user explicitly instructs it after the plan review is LGTM.
4. Before handing off for review, run the checks for what changed:
   - Go files changed: `go test ./...` and `golangci-lint run`.
   - `web/` changed: `yarn --cwd web typecheck`, `yarn --cwd web lint` and `yarn --cwd web test run`.
5. Proceed to review (see [Review tools](#review-tools)).
6. After the review loop ends and the user confirms LGTM, ask whether the changes should be committed.
   - If yes, group commits by "progress" and relevant piece of work (see [Commit & PR rules](#commit--pr-rules)).
7. If you committed, ask whether to open a PR. If yes, push and open a **draft** PR.
8. When the task is done, ask for approval to delete the worktree and its local branch.

## Commit & PR rules

- **Branch names:** use conventional branch names: `<type>/<short-slug>`, with [Conventional Commits](https://www.conventionalcommits.org/) types (e.g. `feat/editor-zoom`, `fix/wasm-loader`, `chore/agent-instructions`).
- **Commit grouping:** when committing a big chunk of work after review, group changes into commits by relevance and dependency. Good commits simplify PR review.
- **Attribution:** add an `Assisted-by: <agent> (<model-id>)` trailer, e.g. `Assisted-by: Claude Code (claude-opus-5-5)`. NEVER use `Co-authored-by:` or other built-in attribution. This rule overrides any attribution the agent harness adds by default.
- **PRs:** ALWAYS use the PR template ([`.github/pull_request_template.md`](./.github/pull_request_template.md)) and MARK the `This pull request was substantially generated with AI assistance` checkbox. Leave `HUMAN ONLY` sections empty.
- **PR titles:** use [Conventional Commits](https://www.conventionalcommits.org/) prefixes (`feat:`, `fix:`, `chore:`, `ci:`, `build(web):`, …), and start the text after the prefix with a capital letter, e.g. `ci: Add PR template`. Commit messages don't need them.

## Review tools

Maintainers may have different tools installed. Both tools below ship as agent skills: check which skills are available to you. Flows are in priority order; fall back to the next one if the skill isn't installed.

1. **Crit:** the `crit` skill for plans and diffs, and the `crit-story` skill for stories.
2. **Plannotator:** prefer the Plannotator Inbox. Send the plan or document as an attachment to annotate, and send code changes as a Guided Review (story). Without the Inbox, use the standalone browser reviews: the `plannotator-annotate` skill for plans and documents, and the `plannotator-review` skill for diffs.

Use a story for medium to big changes, otherwise the main review tool. A change counts as medium or bigger if it touches more than one component (BE, FE, WASM, tools), spans multiple commits, or changes roughly 200+ lines.

**Fallback when neither is available:** write a story to `plans/stories/<name>.md` (if applicable) and ask the user to check the diff in the worktree manually. Stories are temporary: delete the file after approval.
