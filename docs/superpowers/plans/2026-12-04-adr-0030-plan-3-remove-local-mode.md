# ADR 0030 Plan 3: Remove Local Mode and SQLite Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make `agentmesh` a network client only and Postgres the only engine: remove local mode (`internal/client/localmode`, `client.Options.Local`, `mode: local` profiles, the client-side maintenance loop, the TUI's OS-login fallback) and SQLite (`internal/store/sqlite`, `-sqlite`, the `sqlite_*` settings, `modernc.org/sqlite`, the image's `/data`), fold `internal/store/sqlstore` into `internal/store/postgres`, move `.` to the m11 full clause, and move every test, gate, selftest block and document that depends on either.

**Architecture:** The work is ordered by one fact that `make platform-check` enforces in both directions. While the client links local mode, the core, the handlers and the SQLite engine are client code, so a test of a client package that needs a server must already be in a `*_linux_test.go` file before the unlink, and a test of `internal/core/...` or `internal/server` cannot import the Postgres engine until after it. So: (1) two test-only fixtures, `internal/pgtest` (a Postgres store in a schema per test) and `internal/servertest` (the real server composition in the test process, dialed as a server profile); (2) the client packages' tests move onto them, into Linux-only files; (3) the client is unlinked from local mode in one small commit, and the profile, `install`, `config` and TUI changes follow; (4) the server-side tests move from SQLite to Postgres; (5) the black-box end-to-end tests move to a tagged, client-clean package that gets its server from `agentmesh-deploy up -image agentmesh-server:local`; (6) SQLite is deleted and `sqlstore` folded.

The plan has three parts, gates first (Eric's decision 1 of 2026-12-04). **Part 1** (Tasks 1 to 8; the two tasks that grew are split with decimal numbers, Tasks 2.1 to 2.4 and 7.1 to 7.3, so Tasks 9 to 33 keep the numbers the earlier revision gave them) is the gate work that needs no test move. Its core is one applicability model (Eric's decisions 11 to 13): a literal table says what every gate step and every selftest block covers, and one driver runs only the steps whose covered paths changed. `make check` (the commit gate) and `make verify` (the push gate) are that driver over the same table, `make pre-push-checks` and the gate selftest select from it, and the full, unselected run is the release preflight's. Part 1 also moves the gate selftest into one Linux container, CATS onto a Linux server on Postgres and `make test-race` onto Linux, and `check-gates` loses its no-Docker proof. **Part 2** (Tasks 9 to 21) ends with a client that has no local mode while the server still takes `-sqlite`. **Part 3** (Tasks 22 to 33) ends with one engine. Each part ends with `make verify`, `make pre-push-checks` and a push to `origin/main` (Eric approved the three pushes).

**Tech Stack:** Go (`CGO_ENABLED=0`), Postgres through `pgx` and `sqlx`, `docker` and `docker compose`, bash gate scripts, testcontainers (tests only), CATS (Task 5 and the commit of Task 30).

**Spec:** `docs/adr/0030-network-only-server-and-separate-engines.md`: Decisions 1, 3, 9 and 10, Proposals 1, 2, 3, 5, 8, 10 and 11, and the addendum of 2026-12-04 (decisions 13 and 18, "How tests are classified"). The plan 2 document's "Left for the later plans" (`docs/superpowers/plans/2026-12-04-adr-0030-plan-2-deploy-tool.md`) and its plan ruling 22. This is plan 3 of 4; plan 4 is the release archives, installers, `publish-image.yml`, windows-test and the local deployment guide. Eric's fourteen decisions of 2026-12-04 for this plan are the section "Eric's decisions of 2026-12-04 (plan 3)" below; Task 1 records them in the ADR. What is still open is the section "Proposals for Eric".

## Global Constraints

- Decision 1, verbatim: "`internal/client/localmode`, `client.Options.Local`, the `mode: local` profile and the client-side maintenance loop are removed. A "local" profile is an ordinary server profile at `http://localhost:8420`".
- Decision 3, verbatim: "`internal/store/sqlite`, the `-sqlite` flag, the `sqlite_*` settings (`sqlite_budget_mib` included), the SQLite wiring branch of the notifier in `internal/server/cmd` and `modernc.org/sqlite` go (the in-memory notifier stays: `pgnotify` embeds it, and the client keeps its polling notifier). The pre-release rule applies: no migration of SQLite data."
- Decision 9: a test that drives the server only from outside gets the server from the container image the deploy tool starts; a test that needs an in-process seam runs the server code in the test process against a Postgres container; CATS fuzzes a natively built `agentmesh-server` against a Postgres container; "The Docker-free test guarantee of `make test` and the no-Docker proof of `check-gates` are removed."
- Decision 18 and its three rules: a test whose binary links a server-only package runs on Linux only; a client test links none and gets what it needs "from a fake `Bus`, a canned HTTP handler, or a real server reached over the network"; in a package a client links, server tests live in `*_linux_test.go` files. `make platform-check` is the arbiter in every task.
- Decision 13: server code is not built or tested for Windows, and on a Mac only for Linux. A package outside `go run ./tools/pkgsets native` is never run with a native `go test` on a Mac: use `make test-linux CMD='go test ...'`. No task deletes or edits a `_windows.go` or `_darwin.go` file of a server package (issue #98).
- Proposal 2: `internal/bus/local` stays, test-only; no binary links it.
- Proposal 3: `sqlstore` folds into `internal/store/postgres`; the `TestAccessRuleSites` SQL clause applies to the engine package; the m7 rule `internal/store/...` never imports `internal/core/...` is unchanged. The `internal/store` contract does not change (Decision 4).
- Proposal 8: `agentmesh install` stops writing a profile; the built-in `default` is a server profile at `http://localhost:8420`; `agentmesh config` copies `server`, `root_thumbprint`, `installation` and `insecure_http` from `default` and refuses, naming `agentmesh-deploy up`, when `default` has no server; `register`'s refusal of a local profile goes.
- Pre-release rule (Eric 2026-10-25): no shim, no migration, no compatibility layer, no deprecation path. A removed flag, setting, profile member or command is an unknown one.
- The protocol version stays `1.0.0`. `api/openapi.yaml` changes only in Task 20 (descriptions) and Task 30 (the `engine` enum and examples); `make generate` after each; never edit `internal/gen` by hand.
- `go.mod` changes in exactly one way: `modernc.org/sqlite` and what only it needed leave (Task 30, `go mod tidy`). The m10 allowlist stays at 14 modules.
- Out of scope, do not touch: `release/**` except the one preflight step Eric allowed (Task 28: one `preflight_step` line in `release/release.sh`, the pinned step list `pf_names` in `release/test-release.sh`, and the two sentences of `docs/release.md` that list the preflight; Proposals 1 and 2 below ask Eric for two more lines and nothing under `release/` changes for them until he answers), `install.sh`, `install.ps1`, `.github/workflows/publish-image.yml`, `scripts/windows-test.sh`, `scripts/windows-test/` and its selftest, `scripts/lib/devstate.sh` (a change there selects `windows-test`), the rest of `docs/release*.md`, `docs/windows-test.md` (plan 4); records under `docs/adr/` and `docs/superpowers/` except this plan, ADR 0030's addendum (Task 1) and status line, one paragraph each in ADR 0018 (Task 5) and ADR 0020 (Tasks 2.3, 2.4 and 7.1), and the index notes Task 32 names; issue #98's files; the Oracle engine (#86).
- The path rules and the gate-target table of `scripts/pre-push.sh` are Eric's and do not change (his decision 7): the header's "Path rules" block, `select_checks`, `gate_blocks` and `scripts/testdata/pre-push/rows.txt`'s existing rows stay byte for byte, except that `SERVER_ONLY_DIRS` (not a path rule) grows in Task 17 and `rows.txt` gains the two rows Task 17 names. What does change in that script, and is reported as such: the text that names `git worktree prune` (Task 7.1), and how a selected check is run and its pass recorded (Task 7.3: the base reaches the runner, and a pass names its base). The applicability table never selects or deselects one of the three pre-push checks: that would replace Eric's rules, and it is Proposal 3.
- Two gate tiers (Eric's decision 8), one applicability model (his decisions 11 to 13). **Commit gate:** every commit keeps `make check BASE=<task base>` green. **Push gate:** each part's last commit passes `make verify` and then `make pre-push-checks` on the same commit (a pass is a fact about a commit and a base, so nothing is committed after it), then the push. Both gates are `scripts/gate.sh` over the table in `tools/pkgsets/gates.go` (Tasks 2.1 to 2.4): a step runs only when a path it covers changed and otherwise prints `skipped: not applicable`; a selected step that runs nothing fails; a changed path that no row covers fails the gate before any step runs. `make verify` runs the commit-tier steps and the push-tier steps (the conformance suites of the affected packages, `check-gates`, `deploy-e2e`, `pen-check`, `vet-cross`, the harness selftests), each by the same rule, over the diff from `origin/main`. The full, unselected run (`make verify FULL=1`, `make check-gates-selftest FULL=1`) is the release preflight's and the dispatch-only CI's; no task runs it except where a step says so. Work lands on `main`, no PRs.
- The task base. Before the first edit of a task the implementer runs `git rev-parse HEAD` and writes the sha down (a shell variable does not survive between tool calls); every task with a gate step has this as Step 0, and `<task base>` in a task's steps is that sha. The task's gate step is `make check BASE=<task base>`, so the gate selects from this task's change alone and a late task of a part does not select what earlier tasks changed. Only the last task of each part runs `make verify`; Task 2.4 also runs it once, full, because it replaces the recipe.
- `not applicable` is not a skip. A step the table did not select prints `skipped: not applicable` and the gate still passes; that is decided from the changed paths before anything runs. Inside a step that was selected nothing changes: a test that skips, a suite that finds no Postgres, a `go test` that ran no test and a `deploy-e2e` that skipped are failures, as before ("a skip is not a pass").
- The table is part of every change. A task that adds, renames or deletes a script, a gate step, a selftest block or any path outside a Go package updates `tools/pkgsets/gates.go` in the same commit (the gate fails on an uncovered path, and a row that covers no tracked path fails the full mode and `TestRowsCoverTrackedPaths`). A task that adds a test which reads a file outside its package directory, walks the module or builds a binary adds the package's row to `testInputs` (`tools/pkgsets/inputs.go`; `TestTestInputsDeclared` fails without it). A new Go package needs no row: its directory is covered by the package rule.
- `generate-check` (in both gates, when `api/**`, `internal/gen/**` or `go.mod` changed) fails on any uncommitted change under `internal/gen`. A task that regenerates it (Tasks 20 and 30) commits first, runs `make check BASE=<task base>` on the commit, and amends on a failure; every other task may run the gate before or after its commit.
- `make check` never runs a push-tier step or `e2e-image`. A task that changes something only one of those exercises runs that target by name in its steps and shows the result; a breakage that only `make verify` sees surfaces at the part's last task, and the fix is a new commit there.
- `make e2e-image` (Task 28) is not part of `make verify` and not a pre-push check (Eric's decision 2), so it has no row in the table's two tiers. The release preflight is its only automatic run: plan 4 owns `release/release.sh`, and plan 3 may add that one preflight step. From Task 28 on, a task that changes the server, the image, a client binary or `internal/e2ekit` runs `make e2e-image` by hand and shows its result.
- A test move never loses a test silently. Every test-move task records the package's count of `^func Test` before it starts and proves the count after equals it minus the tests the commit message names as deleted, each with its reason.
- `scripts/check-gates-selftest.sh` tests a commit, not the working tree: run it only after committing. A task that edits a block runs that block with `--only` (Task 3) after its commit and amends on a failure. A run with `--only` is a hand tool and never records a pass.
- Mutation and selftest changes go in the same commit as the gate they test. `make anchors-check` (commit tier, selected when the selftest script or a file a block row declares changed) fails when a covered anchor moves, so a task that moves or deletes an anchored file reworks the block and its row in the same commit ("Selftest blocks and their tasks" below).
- A selftest block may name a file that `anchors-check` does not cover (18 blocks mutate with sed, awk or an appended line, test files included). Every task that renames, moves or deletes a file runs `rg -n '<old path>' scripts/ Makefile tools/pkgsets` for each such path, fixes every hit in the same commit, and adds the blocks it fixed to its `--only` run.
- Line numbers in this plan are those of a7da7cc and are hints. Part 1 rewrites `scripts/check-gates-selftest.sh`, and every task moves lines: find a block by its label or its `# --- N.` comment and a function by its name.
- Shell: zsh runs the Bash tool (no word splitting of `$VAR`; a bare word starting with `=` is a command path); scripts are bash with `set -euo pipefail` and absolute paths; search with `rg PATTERN PATH`; no GNU `timeout` or `sha256sum`; shellcheck SC1091 is accepted; `docker build` must run before tests after a Dockerfile edit. Long commands run in the background and are waited for, never polled with `sleep`.
- American English. No private name from the machine-local stack under `.local/docker` in tracked files.

### What needs Docker, the Windows VM, CATS or Touch ID

| Need | Where |
|---|---|
| Docker | `make verify` whenever a push-tier step that needs it is selected (the suites, `check-gates`, `deploy-e2e`) or a selected package has Linux-only tests, every `make test-linux` (as today), `make deploy-e2e`, and `make check` on a Mac whenever the change affects a package that is server-only or has Linux-only test files (Task 2.3). From Part 1: `make cats-selftest`, the CATS harness and the pre-commit hook (Task 5), `make test-race` on a Mac (Task 6), every block of `make check-gates-selftest` (Task 7.1). From Part 3: `make e2e-image` (Task 28; a hand run and the release preflight only), `make docker-smoke` (Task 29) |
| `cats` and Java | Task 5 (`cats-harness-selftest.sh --real`) and the commit of Task 30: its `api/openapi.yaml` change is not documentation-only, so `.githooks/pre-commit` fuzzes the changed paths. Do not bypass it with `--no-verify`. Nothing else runs CATS: the hook, block 40 and `make cats-selftest` run only when a CATS path changed (Eric's decision 12) |
| Windows VM (`vmrun`, the Keychain items) | `make pre-push-checks` at the end of Parts 2 and 3 (client packages and `go.mod` change). Part 1's diff should select `verify-linux` and `gates-selftest` only; Task 8 prints the selection before it runs anything |
| Touch ID | `git push`, once per part, three in all (Eric approved them). A push that blocks is waiting for a touch: retry once, then record the branch and report |

### Measured on 2026-12-04 (a7da7cc); every task that cites a number re-measures it

- Unlinking local mode (deleting the three `Local = localmode.Open` assignments in `internal/cli/cli.go:89`, `common.go:71`, `stophook.go:163`, in a scratch copy): `go list -deps .` then holds no `internal/store`, `internal/server` or `internal/core` package except `internal/core/notify`, and no pgx or `modernc.org` package. `go run ./tools/pkgsets server-only` grows from 14 to 39 packages. The 25 new ones: `internal/auth/token`, `internal/core`, `internal/core/{access,channels,delivery,embed,health,identities,maintenance,memories,messaging,rules,scopes,search,sessions,signingkeys,statuses,tasks}`, `internal/gen/spec`, `internal/keyprovider`, `internal/search`, `internal/server`, `internal/store`, `internal/store/sqlite`, `internal/store/sqlstore`.
- The same run of `go run ./tools/pkgsets check` reports: `internal/cli`, `internal/mcpserver`, `internal/tui` (tests link the core) and `internal/gen` (`openapi31_test.go` imports `internal/gen/spec`) as violations on darwin and windows, the stale `nativeDespite` entry, and the 25 directories `SERVER_ONLY_DIRS` lacks.
- `^func Test` by `rg -c` per package: `internal/cli` 270 (12 already in `*_linux_test.go`), `internal/mcpserver` 83, `internal/tui` 332, `internal/client` 106 (12), `internal/mcpcli` 46 (13): 837 in all (the ADR's scan of the same day says 847). `internal/client/localmode` 16. Server side: `internal/core` 89 and its subpackages 306, `internal/server` 186, `internal/server/cmd` 127, `internal/slackbridge` 43, `internal/e2e` 17, `internal/conformance/store` 227, `/bus` 350, `/access` 8.
- Test files that use no fixture and import no server-side package, so they stay native as they are: `internal/cli` `hosthint`, `stopnudge`, `bridges`, `main`; `internal/mcpserver` `health_signing`, `edition`, `coverage`, `schema_enums`; `internal/tui` `format`, `theme`, `editor_windows`, `editor_cmdline`, `icons`, `icons_windows`, `taskmark`; most of `internal/client` and `internal/mcpcli`. Every other file is classified test by test.
- Test files outside `*_linux_test.go` that import a server-side package directly (`rg -l 'agentmesh/internal/(core|server|store|storetest|bus/local|client/localmode|auth/token|gen/spec)' internal/{cli,mcpserver,tui}/*_test.go | rg -v _linux_test`): `internal/cli` 9, `internal/mcpserver` 8, `internal/tui` 6. `internal/storetest` (it opens the SQLite engine) is imported by `internal/cli/rawsub_test.go`, `internal/mcpserver/rawsub_test.go` and `internal/mcpserver/storelog_test.go`. This command is the exit check of Tasks 11 to 14: after Task 14 it lists only files that hold rule-2 tests, and after Task 17 nothing.
- `client.Options.Notifier` and `PollInterval` are read only by `internal/client/localmode`; no other code of the client reads them.
- Linux run times of the last `make test-linux` (`<state dir>/logs/verify-linux/tree/`): `internal/server/cmd` 149 s, `internal/cli` 94 s, `internal/mcpcli` 66 s, `internal/server` 16 s, `internal/mcpserver` 7 s; `internal/conformance/bus` 151 s per transport, `/store` 21 s.
- 194 tracked files outside `docs/` mention SQLite (`git ls-files -z -- ':!docs/' | xargs -0 rg -l -i sqlite | wc -l`): 174 Go files (121 of them tests) and 20 others.
- Postgres advisory locks and the `NOTIFY` channel are scoped by `current_schema()` (`internal/store/postgres/lock.go`, `notify.go`), so a schema per test isolates tests of different packages that share one database.
- Tests that read outside their own package directory, so the import graph alone does not say when they must run (79586b1; the starting rows of `testInputs`, Task 2.1): `internal/core/access/sites_test.go` and `internal/core/identities/putkey_callers_test.go` walk the module root; `internal/core/ratelimited_sites_test.go` and `main_test.go` walk `internal` and `cmd`; `internal/atomicfile/readers_test.go` reads the source of 9 sibling packages (`../cli`, `../trust`, `../deploy`, ...); `internal/server/routes_test.go` reads `cmd` and `../client/localmode`, `wire_roundtrip_test.go` globs `../gen/*.go`; `internal/server/config/docs_test.go` reads `docs/ops` and `deploy`; `internal/deploy/render_test.go` reads `deploy/docker-compose.yml`; 14 test files of `internal/{arazzotest,e2e,gen,mcpserver,provenance,server,version}` read `api/openapi.yaml` or `api/arazzo.yaml`; `internal/e2e` and `internal/testkit` run `go build` or `go list`.
- Who runs `make verify` with no diff to select from: `release/release.sh:685` (the preflight; `$SRC` is a `git worktree` of the tag, so `origin/main` resolves there), `scripts/ci-sim.sh:18`, `scripts/ci-gate-negative.sh:9` (blocks 5 and 6 run both in a repository with no `origin/main`) and `.github/workflows/ci.yml:37`. The preflight (`release.sh:685-694`) runs neither the gate selftest nor CATS; `ci.yml:85` (dispatch-only) is the selftest's one full run outside pre-push.
- A pass is the empty file `<state>/passes/<check>/<tip>` (`devstate_record_pass`): keyed by the tip alone, whatever base the run had.
- `internal/core/notify` in non-test code is imported by the core, the server, `internal/slackbridge`, `internal/client/options.go` (the `Notifier` field) and `internal/client/localmode`: after Task 17 by no client package. `notify.NewPolling` is called by `internal/client/localmode/localmode.go:107` and by tests only: `internal/server/cmd/replaced_test.go:62`, `internal/conformance/bus/notifier_test.go:33` (the SQLite case of `crossProcessNotifier`), `fixtures_test.go:209` (the `polling` harness option, which no test sets) and its own `polling_test.go`. The same exception for that package is in `scripts/m11-exit-checks.sh:38`, `scripts/m6-exit-checks.sh:36,87` and the probes of selftest blocks 23, 33 and 43.
- Files Eric's `gates-selftest` path rule matches that no selftest block tests: `scripts/m9-exit-checks.sh`, `scripts/check-gates-anchors-selftest.sh`, `scripts/check-gates-signal-selftest.sh` (`rg -n 'm9-exit|anchors-selftest|signal-selftest' scripts/check-gates-selftest.sh` finds one comment and no block that runs them).
- The working tree of 2026-12-04 holds an untracked, not ignored `logs/` at the repository root. No row covers it, so the gate fails on it until it is ignored or removed (Task 2.3 Step 8).

### Selftest blocks and their tasks

Block numbers are the `# --- N.` comments of `scripts/check-gates-selftest.sh`.

| Block | What changes | Task |
|---|---|---|
| every block | `--only`; one group each, `--server` (inside one Linux container) or `--host`; a row in `tools/pkgsets/gates.go` that says what the block covers, and selection by the changed paths | 3, 7.1, 7.2 |
| 1, 44 | `check-gates` has 5 steps (no busybox proof), then 4 (no Docker-free unit step) | 4, 9 |
| 2 `unit-set-leaks-conformance` | deleted with `check-gates` step 2 | 9 |
| 5, 6 `ci-gate-negative`, `ci-sim` | their scripts call `make verify FULL=1`; the `--host` group, in a throwaway repository with `core.hooksPath` set; block 6 asserts the failure is the build's; re-verified when a bad DSN fails `verify` earlier | 2.4, 7.1, 9, 25 |
| 40 `cats-gates-fire` | the harness baselines start containers; the `--host` group; it runs only when a CATS path changed | 5, 7.1, 7.2 |
| 12 `deps-rule-fires` | probes for `internal/pgtest`, `internal/servertest`, `internal/e2ekit` | 9, 10, 27 |
| 26 `tui-hint-mutation` | expectations unchanged; verified after the test move | 12 |
| 24 `replaced-exit-code-ignored` | the `localmode.go` mutation goes; the two e2e runs become runs of four `internal/cli` tests (plan ruling 27) | 17, 28 |
| 33 `m10-deps-rule-fires` | the `client/localmode` probe and the leaf `9-no-local-mode`; the `store/sqlite` probe | 17, 30 |
| 44 `platform-selection-fires` | the probes re-verified after the unlink; the tagged-package probe | 17, 28 |
| 43 `m11-deps-rule-fires` | the root probe expects `[rule full]`; the interim case goes | 18 |
| 23 `m6-exit-script-fires` | `store/sqlite` probes become `store/postgres`; log counts | 28, 30 |
| 25 `m8-exit-script-fires` | `cli=1` (`TestRunTUILocalProfile` goes); the file it appends to after the rename | 12, 17 |
| 1, 7, 8, 9, 10, 11, 14, 15, 20, 21, 27, 28, 31, 32, 37, 41 | one engine: `/sqlite` expectations become `/postgres`, SQLite-only blocks go, and their rows with them | 25 |
| 38, 39 | their detectors stay in routine packages: seam rows of `internal/e2e`, the coverage test of `internal/e2ekit` (plan ruling 27) | 27, 28 |
| 22, 29, 41 | `internal/store/sqlstore/...` paths become `internal/store/postgres/...` | 31 |

## Review Focus

- **A machine that still has an earlier build's files.** A `config.json` whose profile says `"mode": "local"` (every earlier `agentmesh install` wrote one) and an `agentmesh.sqlite` in the data directory. Every command must exit 2 naming the file and the member; the three hooks must stay silent and exit 0; `agentmesh uninstall` (without `-purge`) must still remove the harness entries; `uninstall -purge` must name the leftover database file instead of deleting it. Task 19 (`TestOldLocalProfileRefused`, `TestHooksFallOpenOnOldConfig`, `TestCommandsExitTwoOnOldConfig`, `TestUninstallWithOldConfig`), Task 20 (`TestPurgeRefusesLeftoverSQLite`).
- **A fresh install with no server.** After `agentmesh install` there is no profile and nothing listens on `localhost:8420`. A command must say what to run (`agentmesh-deploy up` or `agentmesh register -server URL`), not only "identity required" or "connection refused"; the Stop hook must fall open inside its 500 ms; `agentmesh mcp` must start and answer its tools with `unavailable`. Task 16 (`TestInstallNextStepNamesDeploy`, `TestConfigRefusesWithoutDefault`), Task 17 (`TestBuiltInDefaultNamesDeploy`, `TestStopHookFallsOpenWithoutServer`, `TestMCPStartsWithoutServer`).
- **A moved test that no longer runs anywhere.** A file renamed to `*_linux_test.go` in a package whose Linux run is skipped, filtered or cached empty passes every gate. Each test-move task proves the count and reads the package's `ok` line in the `make test-linux` output; Task 3 keeps the selftest's own runs from passing on zero tests (case `no-tests-is-a-failure` of the anchors selftest).
- **Server mode is not local mode.** A moved test now goes through registration, a bearer, the trust pin and the client's verification layer, and an identity nobody registered is refused where local mode created it. A test whose assertion changes because of that is rewritten to the server-mode behavior and named in the commit message; it is never weakened to pass. Tasks 11 to 15.
- **Many test binaries on one Postgres.** `go test ./...` runs packages in parallel; after Parts 2 and 3 about 25 packages open Postgres stores. A run must not fail with `too many clients`. Task 9 (`TestParallelStores`) and the stress step of Task 24.
- **A gate that passes because it never ran.** In the selftest's throwaway repository `make verify` stops at `hooks-check` unless `core.hooksPath` is set, so `ci-sim.sh` fails for the wrong reason and block 6 still reports ok; a block sent into a container that lacks a tool it needs fails for the wrong reason too. Both gates select their steps and tests from the change, and a selection that is empty or wrong passes with nothing run. And `make e2e-image` runs in no routine gate, so a broken black-box test shows at the release. Tasks 2.1 to 2.4 (an empty selection for a Go change is a failure, a selected step that runs nothing is a failure, an uncovered path is a failure; the recorded cases), Task 7.1 (the inventory step; block 6 asserts the build error), Task 28 (the `vet-tagged` row, the repointed blocks, the hand runs).
- **A check that no change ever selects.** The applicability table decides what does not run, so a row that is too narrow is a gate that is silently off. Look at each row of `tools/pkgsets/gates.go` against what its step really reads; at `testInputs` against the tests that read outside their package (a test that walks the module must be selected by any `.go` change); at the block rows against the files each block mutates; and at what runs nothing on purpose (the `none` rows, each with its reason). A pass recorded for a small range must not satisfy the hook for a larger one. Tasks 2.1 (`TestTestInputsDeclared`), 2.2 (`TestRowsCoverTrackedPaths`, `TestStepRowsEqualVerify`, the recorded cases), 7.2 (the row check of the anchors mode, `TestPrePushRuleFilesHaveBlocks`), 7.3 (the base file).

---

## Eric's decisions (recorded in ADR 0030; not the planner's)

- Decision 1: network mode only. Tasks 16 to 20 (Proposal 8 is Task 16, the unlink Task 17).
- Decision 3: SQLite is removed, no migration. Tasks 22 to 26 and 30.
- Decision 9: black-box tests through the image, seam tests in-process on Postgres, CATS on a server built from the tree and a Postgres container, no Docker-free guarantee. Tasks 4, 5, 9 to 15 and 22 to 28.
- Decision 10: the generated client behind `internal/bus/remote` is the only `Bus` of the CLI, the MCP server and the hooks. Task 17.
- Decision 11: the TUI stays; the OS-login fallback goes; a human signs in through the profile's `oidc`. Task 20.
- Decisions 13 and 18 (addendum): Linux-only server tests and the three classification rules. Every test task.
- Proposals 1, 2, 3, 5, 8, 10 and 11 (the controller's, approved by Eric 2026-12-03), as quoted in Global Constraints.

## Eric's decisions of 2026-12-04 (plan 3)

These eighteen, and only these, are Eric's for plan 3. Task 1 records them in the ADR 0030 addendum as his, numbered from the ADR's next free number. Everything else in this plan is a controller ruling or a plan ruling and is labeled so.

1. **Order: gates first, three parts, a push per part.** Part 1 is plan 3's gate work only. Part 2: the client leaves local mode. Part 3: one engine. Each part ends with `make verify`, `make pre-push-checks` and a push to `origin/main`; Eric approved pushing each part.
2. **The black-box image suite (`make e2e-image`) runs at the release preflight only.** It is not in `make verify` and not a pre-push check; a hand run is the other way to run it. Plan 4 owns `release.sh`; adding one preflight step for this target is allowed in plan 3.
3. **`config.json`'s `mode` member is removed.** The loader refuses it and names the member.
4. **The full gate selftest runs as one whole script inside one Linux container,** not per `go test`, with a host group for blocks 5, 6 and 40.
5. **`TestAuthEndToEnd` stays in-process on Postgres.**
6. **CATS, option A:** a Linux server binary cross-compiled on the host, run in a container beside the Postgres container; `cats` stays on the host.
7. **The pre-push path rules and gate-target table do not change in plan 3.**
8. **Two gate tiers.** The commit gate is `make check`; the push gate is `make verify` plus `make pre-push-checks`. Eric does not want every commit to take an hour: "All of our done gates require lint/build/unit-test... balance what we test at commit and at PR".
9. **`client.Options.Notifier` and `PollInterval` are removed.** This corrects Decision 3's text, "the client keeps its polling notifier".
10. **(A) Where an affected package runs.** In `make check`, an affected package runs in the Linux container when it is server-only or has Linux-only test files.
11. **(B) The extras stay in `make check`** (`platform-check`, `anchors-check`, `spec-lint`, Linux vet and lint), under his governing principle: "make all tests conditional on applicability. We should never run a test that only tests code that did not change; it's a waste of time and resources and makes our feedback loop more diffuse."
12. **(C) The selftest's host group for blocks 5, 6 and 40 is accepted,** "but make all tests - especially well-bounded tests like CATS - conditional on applicability."
13. **(D) Applicability applies everywhere:** `make check`, the gate selftest (block selection) and the push gate. `make verify` and `make pre-push-checks` select steps, packages and selftest blocks from the diff against `origin/main` by the same rules. The full, unselected run belongs to the release preflight only.
14. **(E) The notifier exception.** If Task 17 finds no client import of `internal/core/notify`, the m11 exception goes, and `notify.NewPolling` goes too if no server code calls it.

15. **The release preflight runs everything, unselected** (his answer to Proposals 1 and 2): `release/release.sh`'s `verify` step runs `make verify FULL=1`, and a new preflight step runs the full gate selftest. Pushes stay selected ("I don't want every freaking push to take 90 minutes"); the full runs happen only at a release. Plan 3 may change these two `release.sh` lines in addition to the e2e-image step.
16. **The pre-push path rules stay for now** (his answer to Proposal 3): they still pick the three pre-push checks; each check selects its blocks and packages from the table. Revisit after plan 3.
17. **`make cats-selftest` is a push-tier row of `make verify`, selected only by the CATS paths** (his answer to Proposal 4).
18. **`/logs/` is added to `.gitignore`**, so the untracked `logs/` (another tool's log) never reaches the gate.

## Controller rulings (the controller's, not Eric's; he may overrule)

- **The first revision's conflict notes 1 to 8 are accepted as written** (2026-12-04; this was listed as Eric's decision 10 in the last revision, which was wrong): the black-box suite has no routine run; the preflight step touches `release/test-release.sh`, `docs/release.md` and `CLAUDE.md`; the compile check of the image suite (plan ruling 26); no selftest block builds an image (plan ruling 27); `make cats-selftest` and the pre-commit hook need Docker; Part 1 does not shorten `windows-test`; the planner's notes below on decisions 5 and 6. (The host group for blocks 5, 6 and 40, which was one of the eight, is Eric's decision 12 now.)

- **Proposal 5 (selection inside `windows-test`) goes to plan 4** with the rest of the windows-test work (controller, 2026-12-04).
- **Proposal 6: "server code" in decision 14 means non-test code** (controller, 2026-12-04): test-only callers do not keep `notify.NewPolling` alive; it goes in Task 25 as the plan describes.

## Planner's notes (the planner's reading, not Eric's words; Eric has not accepted them)

On the decisions above: decision 2 sits next to ADR decision 16, which put `deploy-e2e` in `verify`; decision 5 departs from Proposal 1, which lists `TestAuthEndToEnd` on the image; decision 6 departs from ADR 0018's native SQLite target and reads Decision 9's "natively built" under decision 13; decision 4 settles what plan 2's ruling 22 left open; decision 10 was plan ruling 30 in the last revision, and the planner reads it as the later word over the earlier wording of the two tiers that put a package in the container "only when the change touches server code"; decision 13 makes ADR decision 16 ("the deploy tool's end-to-end test against real Docker is part of `make verify`") conditional: it is a push-tier step that runs when a path it covers changed; decision 10 names `make check`, so at the push tier this plan keeps today's Linux run of every affected package (Task 2.4). Task 1 writes these notes into the ADR under this label, as not accepted.

## Proposals for Eric (answered 2026-12-04: 1, 2 and 4 approved, 3 declined (decisions 15 to 17); 5 and 6 are controller rulings above)

Kept for the record. Where a task says "only if Eric approved Proposal N", read it as: approved for 1, 2 and 4; not approved for 3; plan 4 for 5; the non-test reading for 6.

1. **A second line of `release/release.sh`: the preflight's `verify` step runs `make -C "$SRC" verify FULL=1`.** Release-blocking. Decision 13 makes `make verify` select from the diff against `origin/main`, and the preflight calls it on a worktree of the tag: with the tag on `origin/main` nothing changed and the step refuses (exit 1), and with the tag ahead of `origin/main` it would run a selection, not everything. Plan 3 may change one preflight line and Task 28 uses it. If Eric approves, Task 2.4 changes line 685 (the step name stays `verify`, so `pf_names` does not change) and runs `make release-check`. If he does not, the alternative is a name change in the opposite direction (`make verify` stays the full run the preflight calls, and the selected push gate gets another target name), which departs from the wording of decision 13.
2. **A third line: a preflight step for the full gate selftest** (`preflight_step gates-selftest make -C "$SRC" check-gates-selftest COMMIT="$commit" FULL=1`, plus `pf_names` and the two sentences of `docs/release.md`). The preflight runs no gate selftest today; its full run is the pre-push check. Once a push runs only the matching blocks, a block whose paths never change is run by nothing but the dispatch-only CI job. If Eric approves, Task 7.2 adds the step.
3. **Replace the pre-push path rules by table rows.** The block rows could select `gates-selftest` (a change to a file a block mutates would then run that block; today it selects nothing), and the `windows-test` and `verify-linux` rules could be rows next to the steps. That subsumes Eric's rules, so plan 3 does not do it. Two things it would fix: three files his rule matches have no block (they then run every block: plan ruling 34), and `make verify`'s step list leaves the Makefile in Task 2.4, so his gate-target rule, unchanged, no longer sees a change of that list.
4. **`make cats-selftest` as a push-tier row of `make verify`,** selected by the CATS paths (`scripts/cats-*.sh`, `scripts/testdata/cats-*/**`, `tools/catscheck/**`, `api/cats-false-positives.yaml`, `.githooks/pre-commit`). It is in no gate today; Tasks 5, 8, 30 and 33 run it by hand when those paths changed. If Eric approves, Task 5 adds the row and the hand runs go.
5. **Selection inside `windows-test`.** Decision 13 says the push gate selects packages. The guest job (`scripts/windows-test.sh`, `scripts/windows-test/`) is plan 4's, so in plan 3 a selected `windows-test` still runs the whole native set twice. Either plan 4 applies the table there, or Eric moves it into plan 3 (one more task in Part 1, and a Windows VM run for its push).
6. **What "server code" means in decision 14.** No non-test code but local mode calls `notify.NewPolling`; three test files do ("Measured"). This plan reads "server code" as non-test code, so the polling notifier goes in Task 25, once the SQLite case of `crossProcessNotifier` is gone, with `replaced_test.go` moved to `notify.NewMemory` and the unused harness option deleted. If tests count, it stays and Task 25 leaves it alone.

## Plan rulings (the planner's, not Eric's; he may overrule)

1. **Two fixtures, both test-only.** `internal/pgtest` (imports `internal/dbtest`, `internal/store` and the Postgres engine only, so a test inside package `core` or `server` can import it without a cycle) and `internal/servertest` (the full server over it). The m4 rule keeps both, and `internal/e2ekit`, out of every binary, as it does `internal/trusttest`.
2. **`servertest` is the real composition, not a test authenticator.** It runs `cmd.Serve` with the trust fixture, a real issuer and open registration, and a test registers a real key. One clock drives the trust fixture, the core, the issuer and the client (`client.Options.Now`), so the fake-clock tests (the largest jump is the session lease plus two hours, far inside the 168-hour leaf) keep working. The serving loop's maintenance interval is pinned at 3600 s and a test ticks through `Server.Tick`.
3. **A second core for the seam.** `Server.Core` is a core over the same store, configuration and clock as the serving one; it replaces every `localmode.Core(conn)` (`MakeAdmin`, `Store.Tx`, `NowMs`).
4. **Old and new fixtures coexist** until Task 17, so each batch of files is a green commit. A test that asserts a local-mode-only behavior (the SQLite path, the OS-login identity, the client maintenance loop, the missing opener) is not moved: it stays on local mode and Task 17 deletes it by name.
5. **The unlink is one commit** (Task 17): the three assignments, the package, the options that only local mode read, `client.Open`'s branch, the built-in `default`, `nativeDespite`, `SERVER_ONLY_DIRS` and the blocks that anchor on the deleted package. `install` and `config` change before it (Task 16), so no command writes a `mode: local` profile when the mode stops working; the m11 clause, the profile format and the TUI follow in Tasks 18 to 20. Between Task 17 and Task 19 a `mode: local` profile still parses and `client.Open` refuses it by name; Task 19 removes that interim refusal with the member.
6. **`mode` and `sqlite` leave `config.json`** (Task 19; Eric's decision 3). A file that still has either gets the strict loader's unknown-member error, which names the file and the member. No special message for the old values: that would be a deprecation path.
7. **Proposal 8's "`default` has no server"** means "`config.json` defines no `default` profile". The built-in fallback always has a server, so no other reading leaves the refusal reachable; and copying from the built-in would write a repository profile with no `root_thumbprint`. `agentmesh config` then exits 2 naming `agentmesh-deploy up` and `agentmesh register -server URL`. It copies the four members the ADR names and never `oidc`, `credential_process` or `identity`.
8. **Resolution errors on the built-in `default` name the fix.** When the profile is the built-in fallback (no `default` in `config.json`), an identity or credential resolution error ends with ``run `agentmesh-deploy up` to start a local server, or `agentmesh register -server URL` `` (Review Focus 2).
9. **`uninstall -purge` treats a leftover `agentmesh.sqlite` like any entry agentmesh does not write:** it refuses and names it (Proposal 10; no shim).
10. **`RegisterLocalHuman` goes with the OS-login fallback; `RegisterLocal`, `server.InProcess` and `server.InProcessTransport` stay** as the seam of Decision 9 ("a test authenticator"): `internal/server`'s tests and the TUI's `TestBothModes` use them. No binary reaches them after Task 17.
11. **`TestBothModes` keeps its two legs and their names** (`local`, the in-process transport; `server`, a TCP listener): they name transports, as `AGENTMESH_BUS_TRANSPORT=local` does, not profile modes. `TestRunTUILocalProfile` goes in Task 17, so the m8 count `cli` becomes 1 in that commit.
12. **The selftest's mechanism** (Task 7.1; that it is one script in one Linux container with a host group is Eric's decisions 4 and 12, how is mine). The worktree becomes a throwaway repository made from `git archive COMMIT`: on the host for the `--host` group, and inside the Linux container, copied from the read-only archive mount to a writable directory, for the `--server` group. The content under test is exactly the tracked files of COMMIT, as before. What changes: `HEAD` inside the snapshot is a synthetic commit (no block reads a sha), and the main repository gets no worktree entry, so nothing is left for `git worktree prune`. Blocks 5, 6 and 40 are the `--host` group: they run `make verify`, `ci-sim.sh` and the CATS harness, which need the host's Docker and tools; every other block runs in the container, with one sibling Postgres for the run. `--only LABEL[,LABEL...]` (Task 3) runs chosen blocks, so a task can verify the blocks it edits in minutes.
13. **Server-side tests go straight to a schema per test** through `pgtest`; nothing is converted twice. `internal/storetest` (raw SQLite writes) is replaced by `pgtest.SubscribeRaw` and `pgtest.ScopedAdminRaw` and deleted in Task 22.
14. **The conformance suites keep `dbtest.ForEachEngine` and the `postgres` subtest level.** `dbtest.Engines()` returns one engine; the Oracle engine of #86 becomes the second. Tests named `...AcrossEngines` keep their names and bodies. The exit scripts drop the SQLite half of each count and keep the Postgres half unchanged (m3 `matrix_postgres=52`, `search_agree=1`, `concurrent_send=1`; m5 `auth_postgres=12`; m7 `wake_postgres=6 maint_postgres=2 trust_postgres=4 human_postgres=2`).
15. **`check-gates` loses step 5 in Part 1 and step 2 in Part 2.** Decision 9 removes both guarantees. The busybox no-Docker proof goes in Task 4: nothing depends on it, and the selftest's container has no Docker to run it. The step that runs `make test` with an unreachable DSN and requires a pass goes in Task 9, with the first package whose tests need Postgres inside `make test` (it would fail from that commit on). `--list` prints 5 steps from Task 4 on and 4 steps from Task 9 on. Step 1 keeps "an unreachable Postgres fails, never skips".
16. **The black-box tests are a tagged, client-clean package** (Task 28; Eric's decision 2: not in `make verify`, not a pre-push check): `internal/e2eimage`, build tag `e2eimage`, run on the host by `make e2e-image` next to `make deploy-e2e`, sharing its image build. It reads `api/openapi.yaml` from the working tree for response validation, because `internal/gen/spec` and `internal/server` are server-only. `tools/pkgsets check` gains a literal table of tagged packages (`internal/e2eimage`: `e2eimage`, `internal/deploy`: `deploye2e`) whose tagged test binaries must link no server-only package.
17. **What stays in `internal/e2e` (seam, Linux container, Postgres):** the in-process server with the Slack fake, everything that needs the fake OIDC provider on the test host (`TestHumanSignIn`, the human journeys), and the rows of `TestRequestExamples` and the workflows of `TestArazzoWorkflows` that need either. A container cannot reach a provider on the test host's loopback, which is Decision 9's "host-side `httptest`" seam. The shared helpers move to `internal/e2ekit` so both packages run one replay engine and one workflow table; the totals (58 example rows, 15 workflows) are asserted across the two.
18. **`TestAuthEndToEnd` keeps all 12 leaves** (that it stays in-process on Postgres is Eric's decision 5): its `signing-key-rotation` leaf forges a human bearer with the trust fixture's key and reads the core.
19. **CATS on a Mac** (Task 5; Eric's decision 6): the harness cross-compiles `agentmesh-server` for Linux and runs it in a container next to a Postgres container on a private network, publishing the port on `127.0.0.1`; `cats` runs on the host. On Linux the server runs natively against a Postgres container. No image build. The harness goes straight to Postgres in Part 1, while the server still takes `-sqlite`, so it is not converted twice. Its selftest's existing cases start the real server, so `make cats-selftest` needs Docker from Task 5 on.
20. **`make test-race`** on a host that is not Linux runs `go test -race -count=1 ./...` through `scripts/verify-linux.sh --tree` with `CGO_ENABLED=1` (the Go image has a C compiler); on Linux it is unchanged.
21. **`docker-smoke` gets its database from `agentmesh-deploy up`** (one deployment, `down -purge` at exit); the steps that start their own container join the deployment's network and take the server's settings from the state directory's env file with `--env-file`, so no DSN is an argument or printed.
22. **The fold is a move, not a rewrite.** The SQL text and its `?` placeholders (rebound by sqlx) do not change; the `Dialect`, `Locker` and `Backoffer` seams and the branches only SQLite took (the `leases`-row lock, `Stamp`, `CheckStamp`) go; `sqlstore.Options` and `sqlstore.Migration` become `postgres.Options` (flattened) and `postgres.Migration`. The schema file does not change: the now unused `leases` table stays, and a follow-up issue is filed for it.
23. **Docs in three cuts.** Task 8 corrects what describes the gates Part 1 changed (`CLAUDE.md`; `docs/cats.md` changes in Task 5 with the harness). Task 21 corrects what describes local mode (`CLAUDE.md`, `README.md`, `docs/tui.md`, `docs/install.md`, the skill text, the local-mode sentences of `docs/ops/`, `docs/journeys.md`, `docs/security/threat-model-server.md`); Task 32 corrects what describes SQLite (`docs/ops/`, `docs/cats.md`, `CLAUDE.md` again, `deploy/`). In `docs/install.md` only the four statements that become false change; plan 4 rewrites its flow. `release/notes-v2.0.0.md`, the three `release/*.tmpl` descriptions and the installer comments ("no local mode") are plan 4's and are listed under "Left for the later plans".
24. **`api/arazzo.yaml`'s "use SQLite" strings and `internal/deploy/render.go`'s `type: sqlite3`** are message content and Dex's own storage. They stay.
25. **`client.Options.Notifier` and `PollInterval` go with local mode** (Task 17; Eric's decision 9). What follows is his decision 14: Task 17 measures whether a client still imports `internal/core/notify` (expected: none, "Measured"), and if none does, Task 18 removes the m11 exception. Mine: how the rest of that edge is treated (plan ruling 37) and when the polling notifier goes (Proposal 6).
26. **The tagged test packages are compiled by both gates.** One target, `vet-tagged` (commit tier), holds the literal table of tag-gated test packages (`./internal/deploy/` with `deploye2e`; `./internal/server/cmd/` with the four key-provider tags, for Linux; `./internal/e2eimage/` with `e2eimage` from Task 28) and runs `go vet -tags` on each one the change affects. A `_test.go` file with a build tag that is not an operating system, an architecture or a Go version and not in the table fails the target, naming the file.
27. **No selftest block needs the image.** The gate selftest is a pre-push check and `e2e-image` is not, so the detectors of blocks 24, 38 and 39 stay in routine packages. Block 24's two e2e runs become runs of `internal/cli`'s `TestWaitReplacedExits3`, `TestWatchReplacedExits3Silent`, `TestWaitHarnessGoneExits4` and `TestWatchHarnessGoneExits4`. The example rows `createTask` and `createChannel` are `seam` rows; the coverage check of `TestRequestExamples` becomes a test of `internal/e2ekit`; `register-and-login` already runs on both servers and `TestSlackBridgeFixture` is a seam test. Two example rows that need no seam therefore stay off the image, where Proposal 1 would put them; the alternative is an image build inside a pre-push check.
28. **Nothing in Part 1 shortens `windows-test`.** The guest runs `go vet` and `go test` over `go run ./tools/pkgsets native` twice, for arm64 and amd64 (`scripts/windows-test/job.ps1`). That set comes from the import graph: it loses 25 packages at the unlink (Task 17) and most of the client packages' 837 tests when they move to Linux-only files (Tasks 11 to 15). Both need the test moves, and `make platform-check` refuses a `SERVER_ONLY_DIRS` that runs ahead of the graph. Part 1's own diff selects no `windows-test`, and selection inside the guest is Proposal 5. What Part 1 shortens is the per-commit gate, the push gate and the gate selftest.
29. **What "the change" and "affected" mean** (Tasks 2.1 and 2.3; mine. That `platform-check`, `anchors-check`, `spec-lint` and the Linux vet and lint are in `make check` is Eric's decision 11). "The change" is the merge-base of `HEAD` with `origin/main` compared with the working tree (committed, staged, unstaged and untracked files that are not ignored; `BASE=<rev>` overrides). "Affected" is the packages that hold a changed file, every package whose own or test dependencies include one, and every package whose declared test inputs (plan ruling 33) match a changed path; `go.mod` and `go.sum` affect every package. At the push tier the container runs every affected package, as `test-server` does today, not only those of decision 10 (Task 2.4). Vet and lint run for the host over the affected native packages and for Linux (one architecture) over the affected packages; the second Linux architecture, Windows and the cross-compiles stay in `vet-cross`, in the push tier.
30. (Now Eric's decision 10: an affected package is tested in the Linux container when it is server-only or has a test file that only builds for Linux, and natively when it is in the native set; a package can be in both lists.)
31. **One table, one driver** (Tasks 2.2 to 2.4). The table is the literal `gates` in `tools/pkgsets/gates.go`; `go run ./tools/pkgsets plan` turns changed paths into the steps to run; `scripts/gate.sh` runs them. `make verify` is not a second recipe: it is the same driver with the push-tier rows added, so for one base `verify` runs everything `check` runs, the two cannot drift, and one selftest (`make gate-selftest`) covers both. Of the two shapes the brief offered ("verify reuses check's machinery" or "verify is check plus the push-only steps") this is both: the second, built by the first. Full mode is not a second selection either: it is the same selection with every tracked path as the change.
32. **What a row may declare, and the three special cases.** A row covers path globs, package patterns matched against the affected set, or "any affected package". (a) `hooks-check` is the one precondition: it runs on every `make verify`, because it is what makes the push gate enforceable and it tests the clone, not code. (b) Paths that no step of either tier tests have explicit `none` rows, each with its reason (`docs/**` except `docs/ops/**`, the root `*.md` files, `LICENSE`, `release/**`, `install.sh`, `install.ps1`, `.github/**`, the CATS scripts, `scripts/docker-smoke.sh`, `scripts/m3-exit-counts.sh`, `scripts/m9-exit-checks.sh`): the release preflight or a hand run is what tests them, and the row says which. (c) The table and the driver cover themselves narrowly: `tools/pkgsets/**` selects that package's tests, `platform-check` and `gate-selftest`; `scripts/gate.sh` selects `gate-selftest`. A new row therefore does not run everything; what guards a row that is too narrow is the recorded cases and the review, not a full run.
33. **Test inputs outside the import graph** (Task 2.1). `testInputs` in `tools/pkgsets/inputs.go` lists, per package, the paths its tests read outside its own directory and whether they build the module's binaries ("Measured" has the starting rows). A package whose row matches a changed path is affected. `TestTestInputsDeclared` scans every `_test.go` file for a path literal that climbs out of the package (`..`), a module walk or an `exec.Command("go", ...)` and fails for a package with a hit and no row, and for a row with no hit. `api/**` therefore no longer selects every package: it selects the packages that read it, the generator check and the spec lint.
34. **How selftest blocks are selected, and the fallback** (Tasks 7.2 and 7.3). A block row lists the files the block mutates or probes, the gate or exit script it runs, and the directory of the test that must detect the mutation; it is matched by path, not by the affected set (transitively, most blocks would match any core change, which is what today's path rule never did). A change inside one block's function in `scripts/check-gates-selftest.sh` selects that block; a change anywhere else in that script selects every block. When the changed paths match no block row, every block runs: Eric's path rule selected the check, so it never passes on zero blocks (three files have no block today, "Measured" and Proposal 3). `verify-linux` has the same fallback: a selected run whose change affects no package runs every package.
35. **A pass names its base** (Task 7.3). `make pre-push-checks` hands the base to the `gates-selftest` and `verify-linux` runners, which select from it, and records next to the pass file a `<tip>.base` file holding that base. The hook, and `--run`'s "already passed", accept a pass that has no base file (a full run: the runner called directly, the preflight, a pass recorded before this plan) or whose base file names the base in question. This is a change to `scripts/pre-push.sh` outside its path rules, and it is needed: without it a pass recorded for a small range would satisfy the hook for a larger one.
36. **Who runs the full mode.** `scripts/ci-sim.sh`, `scripts/ci-gate-negative.sh` and the `verify` job of `.github/workflows/ci.yml` call `make verify FULL=1` (Task 2.4): they have no `origin/main` to select from, and blocks 5 and 6 assert texts that only the test and build steps print. `ci.yml`'s `gates-selftest` job calls `make check-gates-selftest FULL=1` (Task 7.2). The release preflight is Proposals 1 and 2.
37. **The rest of the notify edge** (Task 18; follows Eric's decision 14, which names m11). When the m11 exception goes, the same exception in the m6 rule (`scripts/m6-exit-checks.sh:36,87`) and the notify probes of blocks 23 and 33 that expect a pass go with it, so one gate does not allow what another bans. If Task 17 finds a client import, none of this happens and Task 18 keeps the exception.
38. **Part 1's task numbers.** The applicability work is Tasks 2.1 to 2.4 and 7.1 to 7.3, so that Tasks 9 to 33 keep their numbers and every reference to them (in this plan, in Eric's decision 14 and in the controller's notes) stays true.

---

# Part 1: the gates select by applicability and move to Linux

### Task 1: Record Eric's decisions of 2026-12-04 in ADR 0030

**Files:**
- Modify: `docs/adr/0030-network-only-server-and-separate-engines.md` (the addendum of 2026-12-04: a new subsection after "How tests are classified")

**Interfaces:**
- Produces: a subsection `### Eric's decisions of 2026-12-04 for plan 3` that holds exactly the fourteen decisions of this plan's section "Eric's decisions of 2026-12-04 (plan 3)", labeled as Eric's and numbered from the ADR's next free decision number (the addendum ends at 18 on 2026-12-04, which gives 19 to 32; read the file, do not assume). Decisions 8, 11 and 12 are written with Eric's quoted sentences, word for word. Decision 9 is written as his correction of Decision 3's text and names the sentence it corrects. Nothing else is added to a decision: what a decision implies for an earlier one (decision 10 for the container wording of the two tiers, decision 13 for ADR decision 16) is the planner's reading and goes in the planner's notes below, not into Eric's text.
- Produces: after the fourteen, two short paragraphs, each under its own label and neither as Eric's: `Controller ruling of 2026-12-04 (not Eric's)`, the acceptance of the first revision's conflict notes as this plan's "Controller rulings" section lists them; and `Planner's notes (not accepted by Eric)`, the notes of this plan's section of that name.
- The subsection records decisions only. The mechanisms of this plan (the table, the driver, the throwaway repository, how blocks are selected: plan rulings 12 and 29 to 38) and the open proposals stay in the plan and are not written there, least of all as Eric's.

- [ ] **Step 0: Record the task base:** `git rev-parse HEAD`.
- [ ] **Step 1: Read the addendum** and note its last decision number.
- [ ] **Step 2: Write the subsection** in Eric's words, as quoted in this plan. No private detail.
- [ ] **Step 3: Check.** `rg -n 'for plan 3' docs/adr/0030-network-only-server-and-separate-engines.md` prints one heading; the numbering continues without a gap or a repeat; `rg -n -i 'accepted by Eric|Eric accepted' docs/adr/0030-network-only-server-and-separate-engines.md` prints only the line that says the planner's notes are not accepted.
- [ ] **Step 4: Commit** (one document; `make check` does not exist yet, and a change under `docs/adr/` selects no step once it does):

```bash
git add docs/adr/0030-network-only-server-and-separate-engines.md
git commit -m "docs(adr): Eric's plan 3 decisions of 2026-12-04: gates first in three parts, two gate tiers, applicability everywhere, e2e-image at release only, the selftest in one Linux container, no client notifier options (#84)"
```

### Task 2.1: `pkgsets affected`: the packages a change affects, test inputs included

Eric's decision 10 (which list a package is in) and plan rulings 29 and 33.

**Files:**
- Create: `tools/pkgsets/affected.go`, `tools/pkgsets/inputs.go` (the `testInputs` table and the scanner), `tools/pkgsets/affected_test.go`, `tools/pkgsets/inputs_test.go`, `tools/pkgsets/testdata/inputs/` (small `_test.go` samples for the scanner's own tests)
- Modify: `tools/pkgsets/main.go` (the `affected` command, the usage text and the package comment)

**Interfaces:**
- Produces: `go run ./tools/pkgsets affected [-goos G]` reads repository paths on standard input, one per line, and prints `native <import path> <how>`, `linux <import path> <how>` and `suite <import path> <how>` lines, sorted, where `<how>` is `code` or `inputs` (below). A package may be `native` and `linux`. Exit 0; 2 usage or a `go list` failure; 1 when a `.go` file, `go.mod` or `go.sum` is in the input and no line is printed.
- Which packages a path selects:
  1. `go.mod` and `go.sum` select every package.
  2. A path under a package's directory selects that package: the nearest ancestor directory that is a package for Linux or for the host, with or without one of the tags of `taggedTests` (so a file that only builds with `deploye2e` still has a package). This covers `.go` files, `testdata`, embedded files and a deleted file. The module root is itself a package, so there only a `.go` file directly in the root selects it; `docs/`, `scripts/`, `Makefile` and every other path with no package directory between it and the root select none by this rule.
  3. A path that matches a glob of a `testInputs` row selects that row's package.
  4. A package whose row says `Binaries` is selected when rule 1 or 2 selects a package that one of the four binaries links (`.`, `./cmd/agentmesh-mcponly`, `./cmd/agentmesh-deploy`, `./cmd/agentmesh-server`).
- The affected set has two parts. `code`: the packages rules 1 and 2 select plus every package whose dependencies or test dependencies include one (`go list -deps -test`, for Linux and for the host). `inputs`: the packages only rules 3 and 4 select; their importers are not added, because a test input changes what one package's tests read and not its code. The build, vet, lint and import-rule steps apply to the `code` part; the `tests` and `suites` steps to both.
- Which list: `suite` for a package under `internal/conformance/` (the commit tier never runs these; the push tier does); otherwise `linux` when the package is server-only or its test files for Linux differ from its test files for the host, and `native` when it is in `pkgsets native`.
- Produces: `var testInputs = map[string]inputs{...}` with `type inputs struct { Paths []string; Binaries bool; None string }`. `Paths` are globs relative to the module root (`**` crosses directories). `None` is the reason a package has a row and no input (a test that only uses `..` as data, such as `internal/cli/uninstall_test.go:428`). The starting rows are the ones under "Measured"; each is checked against its test file in Step 3, not copied.
- Produces: `var taggedTests = map[string]string{"internal/deploy": "deploye2e", "internal/server/cmd": "awskms,gcpkms,azurekms,hashivault"}` (Task 28 adds `internal/e2eimage`; `scripts/vet-tagged.sh` of Task 2.3 reads the same table through `pkgsets tagged`, which prints `<dir> <tags> <goos>` lines).
- Produces: `TestTestInputsDeclared` (it reads the real tree): a `_test.go` file is a hit when it has a string literal equal to `..` or starting with `../`, a call of `filepath.WalkDir`, `filepath.Walk` or `filepath.Glob`, a call of `runtime.Caller`, or the text `exec.Command("go"` (`main_test.go` walks `internal` and `cmd` with no `..` at all, so the walk itself must be a trigger). Every package with a hit has a `testInputs` row (`Paths`, `Binaries`, or `None` with the reason, such as "walks its own temporary directory"), and every row belongs to a package with a hit; either miss fails naming the package and the file.

- [ ] **Step 0: Record the task base:** `git rev-parse HEAD`.
- [ ] **Step 1: Write the failing tests** over the fake lister the package's tests already use. `affected_test.go`: `TestAffectedClientPackage` (itself and its importers, all `native`), `TestAffectedServerPackage` (`linux` for it and for a client package whose `_linux_test.go` imports it; no `native` line for a server-only package), `TestAffectedLinuxTestFile` (a client package with a Linux-only test file is in both lists), `TestAffectedGoModSelectsAll`, `TestAffectedTestdataMapsToPackage`, `TestAffectedDeletedFile`, `TestAffectedDocsSelectNothing` (exit 0, no line, for `docs/x.md`, `scripts/x.sh` and `Makefile`), `TestAffectedRootGoFileSelectsRoot`, `TestAffectedGoFileSelectsNothingIsAnError` (exit 1), `TestAffectedSuiteLine` (a change under `internal/core/delivery` prints `suite` lines for the conformance packages that import it and no `linux` line for them), `TestAffectedInputPath` (`docs/ops/x.md` selects the package whose row lists `docs/ops/**`, marked `inputs`, and none of its importers), `TestAffectedCodeWinsOverInputs` (a package selected both ways is marked `code`), `TestAffectedBinaries` (a change to a package the server binary links selects the `Binaries` package; one no binary links does not), `TestAffectedTaggedOnlyFile` (a file that builds only with a tag of `taggedTests` selects its package), `TestAffectedListFailure` (exit 2). `inputs_test.go`: the scanner over `testdata/inputs/` (`dotdot-literal`, `exec-go`, `module-walk-without-dotdot`, `runtime-caller`, `dotdot-in-comment-is-ignored`, `clean`), `TestTestInputsDeclared`, `TestInputGlobs` (`**`, a trailing `/**`, a literal path, a path that only shares a prefix does not match).
- [ ] **Step 2: Run** `go test ./tools/pkgsets/`. Expected: FAIL, `undefined: affected`.
- [ ] **Step 3: Implement.** Fill `testInputs` by running the scanner and reading each file it names: write down, per package, the directories and files the test really opens, not a wider glob. A test that walks the whole module gets `**/*.go`; one that walks `internal` and `cmd` gets those two; one that only walks a temporary directory gets `None` and that reason.
- [ ] **Step 4: Run** `go test ./tools/pkgsets/` (PASS). Then by hand: `printf 'docs/ops/health.md\n' | go run ./tools/pkgsets affected` prints `linux github.com/ericfitz/agentmesh/internal/server/config inputs` (a server-only package) and nothing else; `printf 'internal/core/delivery/receive.go\n' | go run ./tools/pkgsets affected | rg '^suite '` prints `suite github.com/ericfitz/agentmesh/internal/conformance/bus code` (the one suite package that imports it on 2026-12-04; check with `GOOS=linux go list -deps -test ./internal/conformance/...`).
- [ ] **Step 5: Gate.** `make check` does not exist yet: run `go test ./tools/pkgsets/`, `make fmt-check vet lint platform-check` and show the results (Task 2.3 Step 8 runs the new gate over this task's commit too). Commit:

```bash
git add tools/pkgsets
git commit -m "build(pkgsets): affected: the packages a change affects, with the test inputs the import graph does not show (#84)"
```

### Task 2.2: The applicability table and `pkgsets plan`

Eric's decisions 11 and 13; plan rulings 31 and 32. This task writes the table and the function that reads it; nothing calls it yet.

**Files:**
- Create: `tools/pkgsets/gates.go` (the one literal table), `tools/pkgsets/plan.go`, `tools/pkgsets/plan_test.go`, `tools/pkgsets/testdata/plan/` (recorded inputs: `<case>.paths`, `<case>.tracked` where a case needs a tree, and `<case>.want`)
- Modify: `tools/pkgsets/main.go` (the `plan` and `tagged` commands, the usage text)

**Interfaces:**
- Produces the table:

```go
// gates is the applicability table: what every gate step and every selftest block covers.
// It is the only place that says so (ADR 0030, Eric's decisions of 2026-12-04 for plan 3).
type gate struct {
	Name   string   // the step (make check, make verify) or the selftest block's label
	Tier   string   // "commit", "push", "block" (Task 7.2) or "none"
	Run    string   // the command of a step; "tests" and "suites" are the driver's own
	Paths  []string // globs over repository paths; "**" crosses directories
	Pkgs   []string // import path patterns matched against the affected set ("..." as in go list)
	AnyGo  bool     // applies when any package is affected
	Always string   // the reason a precondition runs on every change (hooks-check only)
	Why    string   // Tier "none": what tests these paths instead
}
var gates = []gate{ ... }
```

- The step rows, in run order. Every row is checked against the Makefile target or script it names before it is written (Step 3); a glob that matches no tracked file is a stale row.

| Step | Tier | Covers |
|---|---|---|
| `hooks-check` | push | always (plan ruling 32); it runs first |
| `build`, `build-mcponly`, `build-deploy`, `build-server`, `build-all` | commit | any affected package |
| `vet-tagged` | commit | an affected package of `taggedTests`; `scripts/vet-tagged.sh` |
| `fmt-check` | commit | `**/*.go` |
| `vet`, `lint` (host: the affected native packages; Linux: the affected packages) | commit | any affected package |
| `tidy-check` | commit | `go.mod`, `go.sum`, `**/*.go` |
| `generate-check` | commit | `api/**`, `internal/gen/**`, `go.mod`, `go.sum` |
| `m10`, `m11`, `m5`, `m6`, `m4`, `m7`, `m8` (`--deps-only`) | commit | any affected package; the row's own script |
| `platform-check` | commit | any affected package; `tools/pkgsets/**`; `scripts/pre-push.sh` |
| `anchors-check` | commit | `scripts/check-gates-selftest.sh`; from Task 7.2, every path a block row declares |
| `spec-lint` | commit | `api/openapi.yaml`, `api/vacuum-ruleset.yaml` |
| `gate-selftest` | commit | `scripts/gate.sh`, `scripts/gate-selftest.sh`, `scripts/testdata/gate/**`, `scripts/vet-tagged.sh`, `tools/pkgsets/**` |
| `tests` | commit | any affected package that is not a suite |
| `suites` | push | an affected package under `internal/conformance/...` |
| `check-gates` | push | `scripts/check-gates.sh`, `internal/dbtest/**`, an affected suite, `internal/gen/**`, `api/openapi.yaml` |
| `deploy-e2e` | push | `internal/deploy` or `cmd/agentmesh-deploy` affected; a package `./cmd/agentmesh-server` links affected; `Dockerfile`, `.dockerignore`, `deploy/**` |
| `pen-check` | push | `internal/pki/eku.go`, `scripts/pen-gate.sh` |
| `vet-cross` | push | any affected package; `scripts/vet-tags.sh` |
| `pre-push-selftest` | push | `scripts/pre-push.sh`, `scripts/pre-push-selftest.sh`, `scripts/testdata/pre-push/**`, `scripts/lib/devstate.sh`, `.githooks/pre-push` |
| `check-gates-signal-selftest`, `check-gates-anchors-selftest` | push | `scripts/check-gates-selftest.sh`, the row's own script, `scripts/lib/snapshot.sh` (from Task 7.1) |
| `verify-linux-selftest` | push | `scripts/verify-linux.sh`, `scripts/verify-linux-selftest.sh`, `scripts/testdata/verify-linux/**`, `scripts/lib/devstate.sh` |
| `windows-test-selftest` | push | `scripts/windows-test.sh`, `scripts/windows-test/**`, `scripts/windows-test-selftest.sh`, `scripts/testdata/windows-test/**`, `scripts/lib/devstate.sh` |

- The `none` rows (plan ruling 32), each with `Why`: `docs/**` and the root `*.md` files ("documents; `docs/ops/**` and `deploy/**` are also test inputs of `internal/server/config`"), `LICENSE`, `.gitignore`, `.gitattributes`, `release/**`, `install.sh`, `install.ps1`, `.github/**` ("the release preflight's `release-check`, `release-lint` and `release-install-check`"), the CATS paths ("the pre-commit hook, selftest block 40 and `make cats-selftest` by hand"), `scripts/docker-smoke.sh` ("the release preflight"), `scripts/m3-exit-counts.sh`, `scripts/m9-exit-checks.sh`, `scripts/ci-sim.sh`, `scripts/ci-gate-negative.sh` ("selftest blocks 5 and 6, or a hand run").
- The `Makefile` is covered by its own rule, the one Eric's gate-target rule uses for the push checks: `plan` takes `-old-makefile FILE` (the driver passes the Makefile at BASE) and compares the rule block of each target, without `##` help text, blank lines and comments. A step whose `Run` is `make X` is selected when the block of `X` differs; a difference outside every rule block (a variable, a `define`) selects every step; a difference only in help text or `.PHONY` selects none.
- Produces: `go run ./tools/pkgsets plan -gate check|verify|tests [-full] [-old-makefile FILE]` reads the changed paths on standard input (with `-full` the caller pipes every tracked path, and that is the change). Output, in table order: `run <name><TAB><command>` or `skip <name><TAB>not applicable` for each step row of the gate (`check`: the commit rows; `verify`: the commit rows, then the push rows; `tests`: the `tests` and `suites` rows only), then the `native`, `linux` and `suite` lines of `affected`. Exit 0; 2 usage or a `go list` failure; 1, after printing one `uncovered <path>` line per path, when a changed path selects no package and matches no row of any tier; 1 with `stale <name>: covers no tracked path` under `-full`; 1 with `plan: no changed path` on an empty input.
- A row applies when one of its `Paths` matches a changed path, one of its `Pkgs` matches an affected package, `AnyGo` is set and a package is affected by `code` (the `tests` and `suites` rows also apply for a package affected by `inputs`), or `Always` is set. A `none` row only makes a path covered.
- What a docs-only change selects: a change under `docs/` (outside `docs/ops/`) or to a root `*.md` file is covered by a `none` row, selects no package and no step, and every step prints `skipped: not applicable`. A change under `docs/ops/` or `deploy/` also selects `internal/server/config` by its test inputs (its tests read both), so `tests` runs that one package in the Linux container and every other commit-tier step is `skipped: not applicable`; `deploy/**` also selects `deploy-e2e` at the push tier. At the push tier `hooks-check` runs on every change.

- [ ] **Step 0: Record the task base:** `git rev-parse HEAD`.
- [ ] **Step 1: Write the failing tests** (`plan_test.go`; each case is a `.paths` file and a `.want` file compared whole, over the fake lister): `docs-only`, `docs-ops` (`tests` for the config package alone; the builds, vet and lint skipped), `client-change`, `server-change` (`verify`: `suites` and `check-gates` run; `check`: no push row is printed), `go-mod` (every `AnyGo` row and every package), `api-openapi` (`spec-lint`, `generate-check`, the packages whose inputs name it; `check-gates` at `verify`), `one-exit-script` (`scripts/m7-exit-checks.sh`: the `m7` row and nothing else), `makefile-one-target` (the `spec-lint` recipe differs: `spec-lint` alone), `makefile-variable` (every step), `makefile-help-text-only` (no step), `dockerfile` (`deploy-e2e` at `verify`; all skipped at `check`), `tagged-test-file` (`internal/deploy/e2e_real_test.go`: `vet-tagged`, and `deploy-e2e` at `verify`), `deleted-go-file`, `root-go-file`, `uncovered-untracked` (`logs/x.log`: exit 1, `uncovered logs/x.log`), `uncovered-new-script` (`scripts/new.sh`), `mixed-covered-and-uncovered` (exit 1, only the uncovered path is named), `full` (the recorded tracked paths of 79586b1: every step row is `run`, no `uncovered`, no `stale`), `full-stale-row` (a table with one extra row in the test: exit 1), `empty-input` (exit 1), `tests-gate` (only the two test rows). Plus `TestStepRowsEqualVerify`: a literal map from each of the 32 lines of today's `verify` recipe to a row (`test` becomes the host half of `tests`, `test-server` the container half of `tests` plus `suites`; every other line keeps its name) covers every commit and push row except the two new ones, `vet-tagged` and `gate-selftest`, so no step is lost in the move; `TestRowsDeclareCoverage` (every row has `Paths`, `Pkgs`, `AnyGo` or `Always`; a `none` row has `Why`; only `hooks-check` has `Always`); `TestRowsCoverTrackedPaths` (it reads the real tree: every file under the module root that is not ignored is covered).
- [ ] **Step 2: Run** `go test ./tools/pkgsets/`. Expected: FAIL, `undefined: gates`.
- [ ] **Step 3: Implement.** For each step row open the Makefile target (or the script) and list what it reads; where the table above is narrower or wider than the code, the code wins and the commit message names the row and the reason.
- [ ] **Step 4: Run** `go test ./tools/pkgsets/` (PASS). Then on the real tree: `git ls-files | go run ./tools/pkgsets plan -gate verify -full` prints one `run` line per step row and no `uncovered` or `stale` line; `printf 'docs/tui.md\n' | go run ./tools/pkgsets plan -gate verify` prints only `skip` lines and `run hooks-check`.
- [ ] **Step 5: Gate** as Task 2.1 Step 5, then commit:

```bash
git add tools/pkgsets
git commit -m "build(pkgsets): the applicability table: what every gate step covers, and plan, which selects the steps for a change (#84)"
```

### Task 2.3: `scripts/gate.sh` and `make check`, the commit gate

Eric's decisions 8, 10 and 11. From this task on every task's gate step is `make check BASE=<task base>`.

**Files:**
- Create: `scripts/gate.sh`, `scripts/vet-tagged.sh` (`make vet-tagged` calls it), `scripts/gate-selftest.sh`, `scripts/testdata/gate/` (the recorded cases)
- Modify: `Makefile` (`check`, `vet-tagged`, `gate-selftest`; `.PHONY`; the `verify` recipe is not touched here), `CLAUDE.md` (a Commands entry for `make check` and `make gate-selftest`; the `Done gate:` line changes in Task 2.4), `docs/adr/0020-local-ci.md` (one paragraph: the two tiers and the table, pointing at the ADR 0030 decisions Task 1 wrote)

**Interfaces:**
- Produces: `make check [BASE=rev]` is `bash scripts/gate.sh check [--base REV] [--list]`.
- The change. BASE defaults to `git merge-base HEAD origin/main`. The changed paths are `git diff --no-renames --name-only BASE` (BASE against the working tree: committed, staged, unstaged, deleted; a renamed file's old path is in it) plus `git ls-files -o --exclude-standard` (untracked, not ignored). With no changed path the run fails: exit 1, `check: nothing changed between <base> and the working tree (name a base: make check BASE=<rev>)`. Exit 2: usage, `BASE` not a commit, or no merge-base (the message names `BASE=`).
- The run. `gate.sh` pipes the changed paths to `go run ./tools/pkgsets plan -gate check -old-makefile <the Makefile at BASE>` once and then walks its lines in order. An `uncovered` line ends the run before any step: exit 1, `check: FAILED: no gate covers <path> (add it to a row of tools/pkgsets/gates.go, or ignore it)`, one line per path. Each step prints `check: <step> ok (<s> s)`, `check: <step> FAILED` (then the path of `<state dir>/logs/gate/<pid>/<step>.log` and its last 20 lines) or `check: <step> skipped: not applicable`. A step's output goes to its log only; with `--stream` (`VERBOSE=1`, and always under `FULL=1`: Task 2.4) it is also copied to standard output as it comes. The first failed step ends the run. The last two lines of a pass: `check: <r> steps ran, <k> skipped: not applicable (base <short sha>, <n> changed paths; tests: <a> native, <b> linux packages)` and `check: OK`. Of a failure: `check: FAILED <step>`.
- `tests`, at the commit tier (Eric's decision 10). On Linux: one `go test` of the union of the `native` and `linux` lists. Elsewhere: `go test` of the `native` list on the host, then one `bash scripts/verify-linux.sh --tree -- go test <the linux list>` (Docker; no call when the list is empty). `suite` lines are not run here. The step fails, and never reports ok, when it was selected and both lists are empty, when the plan could not be computed, when Docker is missing for a list that is not empty, or when the `go test` output holds no `ok` line for a package it named that has test files.
- `vet` and `lint` take the same two lists; the build steps and the import rules run as the Makefile has them.
- Produces: `make vet-tagged` (plan ruling 26): `go vet -tags <tags>` for each `pkgsets tagged` line (`./internal/deploy/` `deploye2e`; `GOOS=linux` `./internal/server/cmd/` with the four key-provider tags), and the scan that fails on a tagged `_test.go` file the table lacks.
- Produces: `make gate-selftest` is `bash scripts/gate-selftest.sh`: it runs `scripts/gate.sh` in a throwaway repository with a fake `make`, `go`, `golangci-lint` and `docker` first on `PATH` (each records its arguments; the fake `go run ./tools/pkgsets plan` answers from the case's recorded plan) and a fake `origin/main`, and compares the recorded calls and the output of each case with a file under `scripts/testdata/gate/`. It prints `cases: N passed: N failed: N` and exits 1 on a failure.
- State (Definition of Done D): `make check` records nothing; a second run is a first run. Overlapping runs have their own log directory and container names. A killed run leaves what `verify-linux.sh --tree` names in its header and a log directory.

- [ ] **Step 0: Record the task base:** `git rev-parse HEAD`.
- [ ] **Step 1: Write the failing cases** in `scripts/gate-selftest.sh`: `nothing-changed` (exit 1, the message, no step ran), `docs-only` (every step `skipped: not applicable`, the two last lines, exit 0, no fake was called but `go run`), `docs-ops-only` (the one container call holds exactly `internal/server/config`; no build, vet or lint step ran), `client-change` (one host `go test`, no `docker` call), `server-change` (one container call holding exactly the `linux` list), `both-lists`, `untracked-go-file` (it is in the selection), `staged-only`, `base-override`, `base-not-a-commit` (exit 2), `no-merge-base` (exit 2, names `BASE=`), `uncovered-path` (exit 1, the path named, no step ran), `plan-fails` (the fake `go run` exits 2: exit 1, `check: FAILED plan`), `tests-selected-but-empty` (exit 1, `check: FAILED tests`), `tests-ran-nothing` (the fake `go test` prints `[no test files]` for a named package that has tests: `check: FAILED tests`), `docker-missing-for-linux-list` (exit 1, not a skip), `step-fails-fast` (a failing `lint`: no later step ran, the log tail printed, last line `check: FAILED lint`), `skipped-step-format` (a spec-only change: `check: tests skipped: not applicable`), `old-makefile-reaches-plan` (the recorded `go run` arguments hold `-old-makefile` and a file with BASE's text), `list-runs-nothing`, `tag-not-in-table` (the selftest calls `scripts/vet-tagged.sh` itself on a throwaway tree holding a `_test.go` file with an unknown tag: exit 1 naming the file).
- [ ] **Step 2: Run** `bash scripts/gate-selftest.sh`. Expected: every case FAILS (no `scripts/gate.sh`).
- [ ] **Step 3: Implement** `gate.sh` (the `check` mode only), `vet-tagged.sh` and the three Makefile targets.
- [ ] **Step 4: Run** `make gate-selftest` (`cases: 21 passed: 21 failed: 0`), `shellcheck scripts/gate.sh scripts/vet-tagged.sh scripts/gate-selftest.sh`, `make vet-tagged`.
- [ ] **Step 5: Documents.** The Commands entries of `CLAUDE.md`; the paragraph in ADR 0020. Check each statement against the script, not memory.
- [ ] **Step 6: Commit.**

```bash
git add scripts/gate.sh scripts/vet-tagged.sh scripts/gate-selftest.sh scripts/testdata/gate Makefile CLAUDE.md docs/adr/0020-local-ci.md
git commit -m "build: make check, the commit gate: one driver over the applicability table runs only the steps a change selects (#84)"
```

- [ ] **Step 7: Run it for real, four times,** and record each wall time in an amended commit message: (a) `make check BASE=<task base>` (this task: `gate-selftest` and the document rows; the tests list is empty and `tests` is `skipped: not applicable`); (b) `make check BASE=<the task base of Task 2.1>` (Tasks 2.1 to 2.3 together: `tools/pkgsets` natively, the static steps, nothing in the container; last line `check: OK`); (c) `make check BASE=HEAD` after a scratch edit of one comment in `internal/core/access/decide.go` (the `linux` list is not empty; revert the edit); (d) `make check BASE=HEAD` on a clean tree (exit 1, `nothing changed`). If (c) takes more than 15 minutes, report it: the tier is meant to be short.
- [ ] **Step 8: The untracked `logs/`.** If a run fails with `no gate covers logs/...`, that is the gate working. Do not add a row for it and do not edit `.gitignore` on your own: report it to the controller, who asks whose file it is. Continue with `logs/` moved aside for the runs of Step 7 and say so in the report.

### Task 2.4: `make verify` is the same driver with the push tier

Eric's decision 13; plan rulings 31 and 36. This task replaces the `verify` recipe.

**Files:**
- Modify: `Makefile` (the `verify` recipe and its help text; `BASE`, `FULL`), `scripts/gate.sh` (the `verify` and `tests` modes, `--full`), `scripts/gate-selftest.sh` and `scripts/testdata/gate/`, `scripts/ci-sim.sh:18`, `scripts/ci-gate-negative.sh:9`, `.github/workflows/ci.yml:37` (each calls `make verify FULL=1`), `CLAUDE.md` (the `Done gate:` line), `docs/adr/0020-local-ci.md` (the same paragraph)
- Modify only if Eric approved Proposal 1: `release/release.sh:685`

**Interfaces:**
- Produces: `make verify [BASE=rev] [FULL=1]` is `bash scripts/gate.sh verify [--base REV] [--full] [--list]`. Without `FULL` the change is computed as in `make check` and the plan is `plan -gate verify`: the commit-tier rows in order, then the push-tier rows. With `FULL=1` the change is every tracked path (`git ls-files`), so every row applies and every package is tested; it needs no `origin/main` and no base. Output lines are `verify: <step> ...` in the three forms of Task 2.3; the last line of a pass is exactly `verify: OK` (the scripts and the hook texts that look for it keep working), with the summary line before it.
- `tests`, at the push tier. Eric's decision 10 is about `make check`. Today's `make verify` on a Mac runs every package on Linux (`test-server` is `make test test-conformance` in the container), and the push tier keeps that for what the change affects: the host runs the affected `native` packages, and the container runs every affected package that is not a suite (on Linux every package is native), not only the `linux` list. So a client package's tests run on both systems before a push, as today, and only for an affected package.
- `suites`: `go test -count=1 -p 1 -timeout 30m` of the `suite` packages, then the `inproc` run of `./internal/conformance/bus/` when that package is among them. `tests` and `suites` on a host that is not Linux share one container: `bash scripts/verify-linux.sh --tree -- bash scripts/gate.sh tests --lists <file>`, where the file under the snapshot holds the package and `suite` lines the host computed. The `tests` mode runs only those two rows and prints the same step lines.
- Output. `FULL=1` implies `--stream`: `scripts/ci-gate-negative.sh` looks for the `dbtest` text in the output of `make verify`, block 6 looks for `stray.go` in the log of `ci-sim.sh`, and the release preflight keeps the whole output as its step log; a 20-line tail would hide all three. A selected run prints the step lines and the tail of a failed step.
- A selected push step that runs nothing fails: `suites` with no `ok` line for a named suite, a `deploy-e2e` log that holds `SKIP`, as today.
- Exit 1 with `verify: nothing changed between <base> and the working tree (name a base, or FULL=1 for every step)` when no path changed; exit 2 with no merge-base, naming `BASE=` and `FULL=1`.
- Who calls the full mode (plan ruling 36): `scripts/ci-sim.sh`, `scripts/ci-gate-negative.sh`, `ci.yml`'s `verify` job. The release preflight's `verify` step is Proposal 1: with Eric's approval this task changes `release/release.sh:685` to `preflight_step verify make -C "$SRC" verify FULL=1` (the step name and `pf_names` do not change) and runs `make release-check`; without it the line stays, this task's report says the preflight's `verify` step now refuses or selects, and "Left for the later plans" keeps the item as release-blocking.
- Produces: the `Done gate:` line of `CLAUDE.md`, in this shape (the present list of steps stays in it, regrouped by tier): Done gate: commit gate `make check BASE=<rev>` and push gate `make verify`, both `scripts/gate.sh` over the applicability table `tools/pkgsets/gates.go`: a step runs when a path it covers changed and otherwise prints `skipped: not applicable`; a changed path no row covers fails the gate; a selected step that runs nothing fails. Commit tier: (the builds, `vet-tagged`, gofmt, vet, lint, `tidy-check`, `generate-check`, the seven import rules, `platform-check`, `anchors-check`, `spec-lint`, `gate-selftest`, the unit tests of the affected packages, in the Linux container for a package that is server-only or has Linux-only test files). Push tier, added by `make verify` over the diff from `origin/main`: (`hooks-check`, the conformance suites of the affected packages, `check-gates`, `deploy-e2e`, `pen-check`, `vet-cross`, the five harness selftests). `make verify FULL=1` runs every step and is the release preflight's and the dispatch-only CI's. The sentence "Work is done when `make verify` passes locally on the final commit" becomes: a commit is done when `make check` passes; a push is done when `make verify` passed on its final commit and `make pre-push-checks` recorded every check the push selects. "A run that skips the Postgres suites is not a pass" gains: a step printed as `skipped: not applicable` was not selected and is not such a skip.
- Not changed: the pre-push gate-target rule. Its text and code stay; what it sees changes, because the `verify` recipe is one line after this task and the step list lives in `tools/pkgsets/gates.go`. A later change of the step list is tested by `tools/pkgsets`' own tests and `gate-selftest` (commit tier) and selects no `gates-selftest` (Proposal 3).

- [ ] **Step 0: Record the task base:** `git rev-parse HEAD`.
- [ ] **Step 1: Write the failing cases** in `scripts/gate-selftest.sh`: `verify-docs-only` (only `hooks-check` runs), `verify-client-change` (`suites`, `check-gates` and `deploy-e2e` are `skipped: not applicable`; `vet-cross` runs), `verify-server-change` (`suites` runs in the same container call as the Linux tests; `deploy-e2e` runs), `verify-dockerfile` (`deploy-e2e` runs; no test step), `verify-one-harness` (`scripts/verify-linux.sh` changed: `verify-linux-selftest` runs and the other four selftests are skipped), `verify-full` (the recorded list of every step, in order: 34 rows, the 32 lines of the old recipe plus `vet-tagged` and `gate-selftest`), `verify-full-no-origin` (a repository with no `origin/main`: exit 0), `verify-nothing-changed` (exit 1, names `FULL=1`), `verify-no-merge-base` (exit 2), `suites-ran-nothing` (`verify: FAILED suites`), `verify-ok-last-line` (the last line is exactly `verify: OK`), `tests-mode-in-container` (the recorded `docker` call holds `gate.sh tests`), `push-tier-runs-client-package-on-linux` (a client-package change: the host `go test` and the container list both name it; under `check` the same change makes no container call), `full-streams-step-output` (a failing step's whole output is on standard output under `FULL=1`, and only its tail without).
- [ ] **Step 2: Run** `make gate-selftest`. Expected: the 14 new cases FAIL.
- [ ] **Step 3: Implement,** replace the recipe, and change the three callers to `FULL=1`.
- [ ] **Step 4: Run** `make gate-selftest` (`cases: 35 passed: 35 failed: 0`) and `shellcheck scripts/gate.sh scripts/gate-selftest.sh scripts/ci-sim.sh scripts/ci-gate-negative.sh`.
- [ ] **Step 5: The `Done gate:` line** and the ADR 0020 paragraph, each statement checked against the table and the script.
- [ ] **Step 6: Commit.**

```bash
git add Makefile scripts/gate.sh scripts/gate-selftest.sh scripts/testdata/gate scripts/ci-sim.sh scripts/ci-gate-negative.sh .github/workflows/ci.yml CLAUDE.md docs/adr/0020-local-ci.md
git commit -m "build: make verify is the push tier of the same driver: steps, packages and suites are selected by the diff from origin/main; FULL=1 runs everything (#84)"
```

- [ ] **Step 7: Run it for real, twice,** in the background, and record both wall times and the list of skipped steps in an amended commit message. First `make verify FULL=1` (expected last line `verify: OK`; this is the one full run of Part 1). Compare it with the old recipe and put the comparison in the commit message: the 32 old lines each ran (as a row), the host `go test` named the native set, and the container call named every package and the three suite packages, which is what `make test` and `make test-server` ran. Then, as a negative check, `AGENTMESH_TEST_POSTGRES_DSN='postgres://agentmesh:agentmesh@127.0.0.1:1/agentmesh?sslmode=disable&connect_timeout=2' bash scripts/ci-gate-negative.sh 'postgres from AGENTMESH_TEST_POSTGRES_DSN is unreachable'` prints `gate-negative: ok` (the streamed output still carries the text that block 5 and the two `ci.yml` gate-negative jobs look for). Then `make verify` (the diff from `origin/main` is Tasks 1 to 2.4: expected `suites`, `check-gates`, `deploy-e2e` and `pen-check` `skipped: not applicable`, last line `verify: OK`; if another push step is skipped, or one of these runs, explain it from the table before going on). Then `make check BASE=<task base>`: `check: OK`.

### Task 3: The gate selftest takes `--only`

**Files:**
- Modify: `scripts/check-gates-selftest.sh` (header, the argument parsing at 38-48, the helpers that run `go test`, the dispatch list at 2206-2249, the last lines), `scripts/check-gates-anchors-selftest.sh`, `Makefile:57-58` (`check-gates-selftest` passes `ONLY`)

**Interfaces:**
- Produces: `scripts/check-gates-selftest.sh [COMMIT] [--only LABEL[,LABEL...]] | --anchors-only`, and `make check-gates-selftest [COMMIT=x] [ONLY=a,b]`. `--only` runs the named blocks in dispatch order; an unknown label is exit 2 with `check-gates-selftest: unknown block '<label>'` and the list of labels; `--only` with `--anchors-only` is exit 2. The last line of a `--only` run is `check-gates-selftest: OK (<n> of <total> blocks)`. `--only` is a hand tool: the pre-push runner never passes it, so a run of hand-picked blocks never records a pass (the selection a push gets is Task 7.2's, from the changed paths).
- Produces: a run of a block whose `go test` log holds `no tests to run` or `[no test files]` for the package it named is reported `selftest: FAIL <label>: no test ran` (Review Focus 3).
- The mechanism (the worktree, native `go test`) does not change in this task: it only gives every later task a check that takes minutes.

- [ ] **Step 0: Record the task base:** `git rev-parse HEAD`.
- [ ] **Step 1: Write the failing cases** in `scripts/check-gates-anchors-selftest.sh`: `only-unknown-label` (exit 2, stderr names the label), `only-with-anchors` (exit 2), `only-runs-one` (with `--only gen-stray-file` the log holds that block's label and no other block's), `no-tests-is-a-failure`.
- [ ] **Step 2: Run** `make check-gates-anchors-selftest`. Expected: the four new cases FAIL.
- [ ] **Step 3: Implement** the argument parsing, the label table (one entry per dispatch line; a block function without a label, or a label without a function, is exit 2) and the no-test check.
- [ ] **Step 4: Run** `make check-gates-anchors-selftest` (PASS), `make check-gates-signal-selftest` (PASS: the supervisor passes the new arguments through) and `shellcheck scripts/check-gates-selftest.sh`.
- [ ] **Step 5:** `make check BASE=<task base>` (it selects `anchors-check` and nothing that tests Go; last line `check: OK`), then

```bash
git add scripts/check-gates-selftest.sh scripts/check-gates-anchors-selftest.sh Makefile
git commit -m "test(gates): the gate selftest takes --only and fails a block whose go test ran nothing (#84)"
```

- [ ] **Step 6: Run** `bash scripts/check-gates-selftest.sh --only gen-stray-file,acl-check-removed` in the background. Expected last line: `check-gates-selftest: OK (2 of <total> blocks)`.

### Task 4: `check-gates` loses the no-Docker proof

**Files:**
- Modify: `scripts/check-gates.sh` (header 16-21, `check_no_docker` at 124-146, `ALL_STEPS` and the groups at 162-164), `scripts/check-gates-selftest.sh` (`CHECKS` at 96, block 1's expectation at 232, block 44's `--list` expectation), `Makefile:55` (the help text of `check-gates`)

**Interfaces:**
- Produces: `scripts/check-gates.sh` has five steps: `postgres-unreachable-fails`, `unit-tests-exclude-conformance`, `no-skip-in-test-wiring`, `generator-reacts-to-schema`, `transport-env-rejects-unknown`. `check_no_docker` and the `busybox` image reference are deleted (Decision 9: "the no-Docker proof of `check-gates` [is] removed"; plan ruling 15). `--server` keeps its three steps, `--host` has two, and no step needs Docker on the host. `--list` prints 5 lines.
- Step 2 (`unit-tests-exclude-conformance`: `make test` passes with an unreachable DSN) stays: it goes in Task 9, with the first package inside `make test` that needs Postgres.
- Why now: Task 7.1 runs the selftest's `make check-gates` blocks inside a container that has no Docker.

- [ ] **Step 0: Record the task base:** `git rev-parse HEAD`.
- [ ] **Step 1: Change the selftest first:** `CHECKS` has five names; block 1 (`skip-in-wiring`) expects `postgres-unreachable-fails` and `no-skip-in-test-wiring` to FAIL and nothing else; block 44 expects 5 lines from `--list`.
- [ ] **Step 2: Delete the step** from the script, `ALL_STEPS` and the `--host` group, in the same commit.
- [ ] **Step 3: Run** `bash scripts/check-gates.sh --list` (5 lines), `make check-gates` (exit 0, five `ok` lines across the two groups; `make check` does not run this push-tier step), `shellcheck scripts/check-gates.sh`. `rg -n 'busybox|postgres-no-docker' scripts Makefile` prints nothing. `.github/workflows/ci.yml`'s job `gate-negative-no-docker` is a different check (`ci-gate-negative.sh`) and is unchanged.
- [ ] **Step 4:** `make check BASE=<task base>`, commit `test(gates): check-gates loses the busybox no-Docker proof (ADR 0030 Decision 9) (#84)`, then `bash scripts/check-gates-selftest.sh --only skip-in-wiring,unit-set-leaks-conformance,gen-hand-edited,platform-selection-fires`. Expected last line: `check-gates-selftest: OK (4 of <total> blocks)`.

### Task 5: The CATS target runs on Linux against Postgres

Eric's decision 6. Part 1: the server still takes `-sqlite`; the harness goes straight to Postgres (plan ruling 19). CATS stays conditional on its paths (Eric's decision 12): the pre-commit hook fuzzes only a staged, non-documentation change of `api/openapi.yaml`, as today; selftest block 40 gets its row in Task 7.2; and `make cats-selftest` is in neither gate tier, so this task and the last task of a part run it by hand when a CATS path changed (Proposal 4 would make it a row).

**Files:**
- Modify: `scripts/cats-harness.sh` (header 4-7, the builds at 309-314, `db=` at 316, the `admin -sqlite` calls at 287-322, the server start at 327, `down`, `status`), `scripts/cats-harness-selftest.sh` (the server command assertion at 369 and the fake-docker cases), `scripts/cats-precommit.sh` (the tool list at 60-72 gains `docker` on a host that is not Linux), `scripts/cats-precommit-selftest.sh`, `scripts/check-gates-selftest.sh` block 40, `docs/cats.md` (the target and the tool list: Docker), `docs/adr/0018-api-fuzzing-with-cats.md` (one paragraph under its status: the target is amended by ADR 0030 Decisions 9 and 13 and Eric's plan 3 decision on CATS)
- Modify only if Eric approved Proposal 4: `tools/pkgsets/gates.go` (a push-tier row `cats-selftest` with the CATS paths, in place of their `none` row) and its recorded cases

**Interfaces:**
- Produces: `cats-harness.sh up` builds `agentmesh` and `agentmesh-deploy` for the host and `agentmesh-server` for Linux (`GOOS=linux GOARCH=$(go env GOARCH)`); starts a Postgres container (the image of `internal/dbtest`) and, on a host that is not Linux, the server binary in a container of the pinned Go image with the binary and the trust directory mounted read-only, both on a private network named `agentmesh-cats-<pid>`, the server published on `127.0.0.1:$PORT`. On Linux the server runs natively with the DSN in `AGENTMESH_SERVER_POSTGRES`. `admin` calls run the same way. The docker binary is `AGENTMESH_DOCKER`, else `docker` (the seam the selftest's fake uses).
- Produces: exit codes unchanged (0 CATS completed, 1 a check failed, 2 usage or a missing tool, 3 server or seed, 4 CATS failed). `down` removes the containers and the network; `up` after a killed run removes that run's leftovers first (a pid file in `--dir`); two overlapping runs use different pids and ports.
- Produces: the DSN and the Postgres password are never an argument of a `docker` call: they go through an env file in `--dir` (mode 0600), removed by `down`.

- [ ] **Step 0: Record the task base** (`git rev-parse HEAD`), then **read `scripts/cats-harness-selftest.sh` before writing anything.** Its existing cases run the real server with the fake `cats`. They keep doing so: on a host that is not Linux the server container and the Postgres container are then real, so `make cats-selftest` needs Docker from this commit on (say so in its help text). Only the new cases below use a fake `docker`. The existing cases compare against the recorded files in `scripts/testdata/cats-harness/`: where the server's command or output lines change, re-record with `bash scripts/cats-harness-selftest.sh --record` (that run exits 1 by design), review `git diff scripts/testdata/cats-harness/` line by line, and name each changed expectation in the commit message.
- [ ] **Step 1: Write the failing selftest cases** (fake `docker`, fake `cats`): `up-starts-postgres-then-server` (the recorded docker calls, in order), `no-secret-in-arguments` (no recorded argument contains the password), `down-removes-network`, `up-after-killed-run` (leftovers of a dead pid are removed), `docker-missing` (exit 2, the message names `docker`), `server-does-not-listen` (exit 3).
- [ ] **Step 2: Run** `make cats-selftest`. Expected: the new cases FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `make cats-selftest` (PASS), `shellcheck` on the four scripts, then the real path once: `bash scripts/cats-harness-selftest.sh --real` (needs `cats`, Java, Docker). Expected: its summary line with 0 failed.
- [ ] **Step 5:** `make check BASE=<task base>` (the CATS scripts are `none` rows: it runs `anchors-check` for the block 40 edit and nothing else), commit `test(cats): the harness fuzzes a Linux agentmesh-server on a Postgres container (#84)`, then `--only cats-gates-fire`.

### Task 6: `make test-race` runs on Linux

**Files:**
- Modify: `Makefile:29-30`, `scripts/verify-linux.sh` (pass `CGO_ENABLED` through when the caller sets it), `scripts/verify-linux-selftest.sh`

**Interfaces:**
- Produces: `test-race` is `go test -race -count=1 ./...` on Linux and `CGO_ENABLED=1 bash scripts/verify-linux.sh --tree -- go test -race -count=1 ./...` elsewhere. It stays a hand target, in neither tier.

- [ ] **Step 0: Record the task base:** `git rev-parse HEAD`.
- [ ] **Step 1: Selftest case** `tree-passes-cgo` (with `CGO_ENABLED=1` in the caller's environment the recorded `docker run` holds `-e CGO_ENABLED=1`; without it, no such argument). Run `make verify-linux-selftest`: FAIL.
- [ ] **Step 2: Implement;** the recipe sets `AGENTMESH_VERIFY_LINUX_RUN_TIMEOUT` (unless the caller did) to a bound above the measured run: the container's default is 3000 s, and a race run of `./...` may pass it. Run `make verify-linux-selftest` (PASS) and `make test-race` in the background; record its wall time in the commit message. Expected last line: `verify-linux: tree OK`. A race it finds is a bug: stop and report it, do not skip the package.
- [ ] **Step 3:** `make check BASE=<task base>`, commit `build: make test-race runs in the Linux container on a host that is not Linux (#84)`.

### Task 7.1: The gate selftest runs as one script in one Linux container

Eric's decisions 4 and 12; the mechanism is plan ruling 12.

**Files:**
- Create: `scripts/lib/snapshot.sh` (the snapshot function, sourced by the selftest)
- Modify: `scripts/check-gates-selftest.sh` (header 1-34; the worktree at 98-119 and `cleanup`; `go_test_linux` at 178-188, deleted; `revert` at 190-194; block 6; the dispatch list), `scripts/verify-linux.sh` (tree mode gains `--commit`), `scripts/verify-linux-selftest.sh`, `scripts/check-gates-signal-selftest.sh`, `scripts/check-gates-anchors-selftest.sh` (line 79 asserts `git worktree list`), `scripts/pre-push.sh:87,359` and `scripts/pre-push-selftest.sh:477` (the text that names `git worktree prune`; no path rule), `Makefile:57` (help text), `tools/pkgsets/gates.go` (`scripts/lib/snapshot.sh` joins the rows of the two selftests that source it), `docs/adr/0020-local-ci.md` (one paragraph under its ADR 0030 addendum bullets)

**Interfaces:**
- Produces: `verify-linux.sh --tree [--commit COMMIT] [--log FILE] [-- COMMAND...]`. With `--commit` the snapshot mounted at `/src` is `git archive COMMIT` (made as the default mode makes it) instead of the working tree. Everything else is tree mode: no pass is recorded and no per-commit lock is taken, because `make pre-push-checks` runs `verify-linux` and `gates-selftest` on the same tip, and the default mode's lock and pass record belong to `verify-linux`. A COMMIT that is not a commit is exit 2.
- Produces: `snapshot_tree TREEISH DIR` in `scripts/lib/snapshot.sh`: `git archive --format=tar TREEISH | tar -x -C DIR`, then a check that the sorted list of paths in DIR (files and symlinks) equals `git ls-tree -r --name-only TREEISH` (exit 2 naming the first difference, so an `export-ignore` attribute can never thin the tree silently). `snapshot_repo DIR` makes DIR a throwaway repository: `git init -q`, one commit of everything (identity `selftest`, `selftest@localhost`), `git config core.hooksPath .githooks`.
- Produces: the selftest's tree `$wt` is a throwaway repository, never a worktree of the main repository, and one code path makes it for both groups:
  - The working tree's script is only a launcher. It archives COMMIT once (`snapshot_tree COMMIT "$tmp/src"`) and runs that archive's own `scripts/check-gates-selftest.sh` with `CHECK_GATES_SELFTEST_SNAPSHOT=1`: on the host for the `--host` group, and through `verify-linux.sh --tree --commit` (which mounts the same archive at `/src`) for the `--server` group.
  - The snapshot's script (its tree has no `.git`; with the variable set and a `.git` present it exits 2) copies its own tree to a writable directory (`/tmp/selftest/wt` in the container, a fixed path so the build cache volume has its best chance of hitting: measure it, do not assume it; `$tmp/wt` on the host) and runs `snapshot_repo` there.
  - `--anchors-only` (the host; the `anchors-check` step) is the exception: the working tree's script does `snapshot_tree` of `git stash create` (else `HEAD`) and checks anchors in it; no repository is made, because that mode runs nothing.
  - `revert` (`git checkout -- .`, `git clean -fd -- internal`), `git show HEAD:api/openapi.yaml` at line 1505 and `make generate-check` work unchanged in the throwaway repository.
- What "tests a commit, not the working tree" means from this task on, exactly. The content under test is `git archive COMMIT`, the tracked files of COMMIT, as before. Two things change. (a) The driver is COMMIT's too: both groups run the archive's copy of `check-gates-selftest.sh` and of every script it calls, where today the working tree's driver runs against the commit's tree; only the launcher lines and `scripts/lib/snapshot.sh` come from the working tree. (b) `HEAD` inside the snapshot is a synthetic commit with COMMIT's content, not COMMIT's sha; no block reads a sha (the script's one `rev-parse` checks its argument). A COMMIT whose driver predates this task is refused: exit 2, `check-gates-selftest: <sha> predates the snapshot driver`. The main tree and its `.git` are never written.
- Produces: two groups, as `check-gates.sh` has. Every block is in exactly one (exit 2 `check-gates-selftest: block <label> is in no group` or `is in 2 groups` otherwise).
  - `--host`: `ci-gate-negative-fires` (5), `ci-sim-fails-and-cleans-up` (6) and `cats-gates-fire` (40): they run `make verify FULL=1` (through `ci-gate-negative.sh` and `ci-sim.sh`, Task 2.4) and the CATS harness, which need the host's Docker and the host's lint tools. They run on the host in the host snapshot. The snapshot has no `origin/main`, which is why those two scripts call the full mode.
  - `--server`: every other block. On Linux it runs in place. On any other host the script runs itself once in the container: `bash scripts/verify-linux.sh --tree --commit <sha> --log <log> -- env CHECK_GATES_SELFTEST_INNER=1 CHECK_GATES_SELFTEST_SNAPSHOT=1 bash scripts/check-gates-selftest.sh --server [--only ...]`, with `AGENTMESH_VERIFY_LINUX_RUN_TIMEOUT` set to 5400 unless the caller set it (the default 3000 s is below the selftest's bound) and `AGENTMESH_STOP_GRACE=10`. The container's `selftest: ok` and `selftest: FAIL` lines stream to the caller.
  - no group: `--server`, then `--host`; the last line is `check-gates-selftest: OK` only when both passed. `--only` selects within the groups, and a group none of whose blocks is selected is not started (no container for a run of host blocks only).
  - `CHECK_GATES_SELFTEST_IN_PLACE=1` runs the `--server` group on the host instead of in the container (through the same snapshot path), on any host. It is a seam for the signal selftest, named as such in the header; a developer on a Mac does not use it.
- Produces: block 6 also requires the log of `ci-sim.sh` to name `stray.go` (the build error). Without `core.hooksPath` in the throwaway repository `make verify FULL=1` stops at `hooks-check` and the block would pass for the wrong reason.
- State (Definition of Done D). A second run starts from a new temporary directory. Overlapping full runs are still refused by the pre-push lock (block 6's container name and port). A signal: the supervisor's TERM reaches the `verify-linux.sh` child, whose cleanup stops its client inside the 10 s grace and removes both containers and the network, inside the supervisor's 30 s; the temporary directory is removed. A SIGKILL leaves the temporary directory `check-gates-selftest.*`, the containers and network `agentmesh-verify-linux-*-<pid>` and maybe `agentmesh-ci-sim-selftest`; the header and the pre-push message name the commands that remove them, and no longer name `git worktree prune`.

- [ ] **Step 0: Record the task base:** `git rev-parse HEAD`.
- [ ] **Step 1: Inventory, before any design is fixed.** On a scratch branch, with the smallest change that runs the `--server` blocks in the container, run every block once and list each one that fails because the image (`golang:1.27.3-bookworm`) lacks a tool. Expected from reading the blocks: `vacuum` for the blocks that run `make spec-lint`. The rule: a Go tool is installed at the start of the container command with `go install <module>@<the version the Makefile pins>` (the module and build caches are named volumes); a block that needs Docker, a package manager or a host tool joins the `--host` group, and the commit message says that it is outside the three blocks Eric accepted there. Record the list and each choice in the commit message of Step 7. Delete the scratch branch.
- [ ] **Step 2: Write the failing cases.** `verify-linux-selftest.sh`: `tree-commit-archives-the-commit` (a tracked file edited and not committed: the mounted snapshot holds the committed content), `tree-commit-records-nothing` (no pass file and no lock directory after the run), `tree-commit-bad-commit` (exit 2). `check-gates-anchors-selftest.sh`: `snapshot-is-the-commit`, `snapshot-runs-the-commits-driver` (a marker line added to the working tree's driver and not committed does not appear in the run's output), `snapshot-refuses-old-driver` (exit 2), `snapshot-anchors-sees-the-edit` (the anchors mode still sees an uncommitted edit of a tracked file), `snapshot-leaves-no-worktree` (`git worktree list` has one line during and after a run), `snapshot-refuses-thinned-archive` (an `export-ignore` attribute: exit 2), `snapshot-sets-hooks-path`, `block-in-no-group` (exit 2), `host-only-starts-no-container` (`--only ci-gate-negative-fires` makes no `verify-linux.sh` call). `check-gates-signal-selftest.sh`: its fake repository gains a fake `scripts/verify-linux.sh` that records its pid and sleeps; for TERM, INT, HUP and ALRM on the container path the script exits 143, 130, 129 or 142, the fake is gone and no `check-gates-selftest.*` directory is left under its `TMPDIR`; the four existing cases run with `CHECK_GATES_SELFTEST_IN_PLACE=1`, and the assertion on `git worktree list` becomes the directory assertion.
- [ ] **Step 3: Run** `make verify-linux-selftest check-gates-anchors-selftest check-gates-signal-selftest`. Expected: the new cases FAIL.
- [ ] **Step 4: Implement.** Delete `go_test_linux`; block 25 calls `go test` like every other block.
- [ ] **Step 5: Run** the three selftests (PASS), `make pre-push-selftest` (PASS with the changed message), `shellcheck` on the six scripts, `make anchors-check` (`check-gates-selftest: anchors OK (<n> checked)`, the same `<n>` as before this task).
- [ ] **Step 6:** `make check BASE=<task base>`, then commit:

```bash
git add scripts/lib/snapshot.sh scripts/check-gates-selftest.sh scripts/verify-linux.sh scripts/verify-linux-selftest.sh scripts/check-gates-signal-selftest.sh scripts/check-gates-anchors-selftest.sh scripts/pre-push.sh scripts/pre-push-selftest.sh Makefile tools/pkgsets/gates.go docs/adr/0020-local-ci.md
git commit -m "test(gates): the gate selftest runs as one script in one Linux container, on a throwaway repository of the commit's archive (#84)"
```

- [ ] **Step 7: Run it for real,** in the background: first `bash scripts/check-gates-selftest.sh --only acl-check-removed,gen-stray-file,tui-hint-mutation,ci-sim-fails-and-cleans-up` (expected last line `check-gates-selftest: OK (4 of <total> blocks)`), then every block once: `make check-gates-selftest` (after Task 7.2 this is `FULL=1`). Record the wall time of each group and the Step 1 list in an amended commit message. If the run is above 4500 s, stop and report to Eric: the 5400 s bound of `make pre-push-checks` is his.
- [ ] **Step 8: Kill test.** Start a run of every block, wait for the container, send the outer process a TERM. Expected: exit 143 within 60 s; `docker ps -a --filter name=agentmesh-verify-linux` lists nothing of this run; no `check-gates-selftest.*` directory is left; `git worktree list` has one line.

### Task 7.2: The selftest's blocks declare what they cover, and a run selects them

Eric's decisions 12 and 13; plan ruling 34.

**Files:**
- Modify: `tools/pkgsets/gates.go` (one `block` row per dispatch label; the `anchors-check` row), `tools/pkgsets/plan.go` (`-gate selftest`), `tools/pkgsets/plan_test.go` and `tools/pkgsets/testdata/plan/`, `scripts/check-gates-selftest.sh` (the launcher: `--base`, `--full`; the label check; the row check of the anchors mode; the header), `scripts/check-gates-anchors-selftest.sh`, `Makefile` (`check-gates-selftest` passes `BASE` and `FULL`), `.github/workflows/ci.yml:85` (`make check-gates-selftest FULL=1`)
- Modify only if Eric approved Proposal 2: `release/release.sh` (one `preflight_step` line after `verify-linux`), `release/test-release.sh:565` (`pf_names`), `docs/release.md` (the two lists of preflight checks)

**Interfaces:**
- Produces: a `block` row per label. `Paths` holds (a) every file the block mutates, deletes or adds a probe to, (b) the gate or exit script the block runs (`scripts/m7-exit-checks.sh` for the m7 blocks, `scripts/check-gates.sh` for blocks 1 to 4 and 44, the CATS scripts, `tools/catscheck/**` and `internal/respcheck/**` for block 40), and (c) the directory of the test that must detect the mutation (`internal/conformance/bus/**` for `TestACLMatrix`). Rows are matched by path only (plan ruling 34).
- Produces: `go run ./tools/pkgsets plan -gate selftest [-old-script FILE -new-script FILE] [-full]` reads the changed paths on standard input and prints `run <label>` or `skip <label><TAB>not applicable` for every block row, in dispatch order. Rules, in this order: (1) a row whose `Paths` match a changed path is selected; (2) when `scripts/check-gates-selftest.sh` is a changed path, the two script texts are compared block function by block function (`block_<name>() {` to its closing `}` at column 0): a block whose function text differs is selected, and a difference outside every block function selects every block; (3) when no block is selected, every block is, and standard error says `plan: no block declares a changed path: every block runs`; (4) `-full` selects every block. An uncovered path is not this gate's to refuse (`make check` and `make verify` do that).
- Produces: `scripts/check-gates-selftest.sh [COMMIT] [--base REV | --full | --only LABEL[,LABEL...]] | --anchors-only`, and `make check-gates-selftest [COMMIT=x] [BASE=y] [FULL=1] [ONLY=a,b]`. Without `--full` and `--only` the launcher (which has the repository; the container has none) computes `git diff --no-renames --name-only BASE COMMIT`, with BASE defaulting to `$AGENTMESH_GATE_BASE` (Task 7.3), else the merge-base of COMMIT and `origin/main` (none: exit 2 naming `--base` and `--full`), asks `plan -gate selftest` with the script at BASE and at COMMIT, and passes the selected labels down as `--only`. Every block not selected prints `selftest: skipped <label>: not applicable`. The last line is `check-gates-selftest: OK (<n> of <total> blocks; <k> skipped: not applicable)`, and plain `check-gates-selftest: OK` for `--full`. A selected block that runs no test still fails (Task 3).
- Produces: two checks that keep the table and the script together. At start (every mode) the script's label table must equal the `block` rows (`go run ./tools/pkgsets plan -gate selftest -full` lists them): exit 2 naming the label that is in one and not the other. In `--anchors-only` mode every covered helper (`anchor_once`, `anchor_file`) also requires its FILE to match a glob of its block's row: `selftest: FAIL <label>: <file> is not in the block's row (tools/pkgsets/gates.go)`. So `make anchors-check`, in the commit tier, fails when a block starts mutating a file its row does not declare.
- Produces: the `anchors-check` row applies when the selftest script or any path of a `block` row changed.
- Produces: `TestPrePushRuleFilesHaveBlocks` (`tools/pkgsets`, reading the real tree): every tracked file that matches a glob of Eric's `gates-selftest` path rule (the globs are a literal in the test, and the test also requires each to occur in the header of `scripts/pre-push.sh`, so the copy cannot drift from his text) matches a `block` row or is in the literal list `noBlock`, each entry with its reason. On 2026-12-04 `noBlock` is `scripts/m9-exit-checks.sh`, `scripts/check-gates-anchors-selftest.sh` and `scripts/check-gates-signal-selftest.sh`; a change to only those runs every block (rule 3), which is what happens today.
- Not changed: which pushes select `gates-selftest` (Eric's path rule). A change to a file a block mutates still selects no selftest unless his rule matches another path of the push (Proposal 3).
- State (Definition of Done D): a selected run records nothing itself (the pre-push runner records: Task 7.3). Two runs with different bases are independent.

- [ ] **Step 0: Record the task base:** `git rev-parse HEAD`.
- [ ] **Step 1: Fill the rows from the script, not from memory.** Add a debug variable to the anchors mode (`CHECK_GATES_SELFTEST_PRINT_ANCHORS=1` prints `anchor <label> <file>` for every covered helper call) and take the covered blocks' files from its output; for the 18 uncovered blocks the header lists, read each block and write down the files its `sed`, `awk`, `printf >` and `rm` lines touch. For every block add the script it runs and the directory of the test it names.
- [ ] **Step 2: Write the failing tests.** `plan_test.go`, recorded cases for `-gate selftest`: `one-anchor-file` (`internal/core/delivery/receive.go`: `acl-check-removed` and no other), `one-exit-script` (`scripts/m7-exit-checks.sh`: the m7 blocks), `suite-directory` (`internal/conformance/bus/acl_test.go`: every block whose detector is in that directory), `cats-path` (`scripts/cats-harness.sh`: `cats-gates-fire` alone), `spec` (`api/openapi.yaml`: the blocks whose rows name it), `script-one-block-changed` (old and new script differ inside `block_gen_stray`: that block alone), `script-helper-changed` (a difference in `mutate_block`: every block), `script-new-block` (a block function only in the new script: that block), `no-row-matches` (`scripts/m9-exit-checks.sh`: every block, and the stderr line), `full`. Plus `TestPrePushRuleFilesHaveBlocks` and `TestBlockRowsDeclarePaths`. `check-gates-anchors-selftest.sh`: `select-by-base` (a throwaway repository with two commits; the run's log holds the selected block's label and a `skipped: not applicable` line for another), `select-full`, `select-no-merge-base` (exit 2), `labels-differ-from-table` (exit 2 naming the label), `anchor-file-not-in-row` (anchors mode: exit 1 with the FAIL line), `only-overrides-selection`.
- [ ] **Step 3: Run** `go test ./tools/pkgsets/` and `make check-gates-anchors-selftest`. Expected: the new tests and cases FAIL.
- [ ] **Step 4: Implement.**
- [ ] **Step 5: Run** `go test ./tools/pkgsets/` (PASS), `make check-gates-anchors-selftest` (PASS), `make check-gates-signal-selftest` (PASS), `make anchors-check` (`anchors OK`, and no `is not in the block's row` line), `shellcheck scripts/check-gates-selftest.sh`. Then `git ls-files | go run ./tools/pkgsets plan -gate verify -full`: no `uncovered` and no `stale` line.
- [ ] **Step 6:** `make check BASE=<task base>` (`tools/pkgsets` natively, `platform-check`, `gate-selftest`, `anchors-check`), then commit:

```bash
git add tools/pkgsets scripts/check-gates-selftest.sh scripts/check-gates-anchors-selftest.sh Makefile .github/workflows/ci.yml
git commit -m "test(gates): every selftest block declares the paths it covers; a run selects the blocks a change touches, FULL=1 runs them all (#84)"
```

- [ ] **Step 7: Run it for real,** in the background, and record the times and the selected labels in an amended commit message: `bash scripts/check-gates-selftest.sh --base HEAD~1` (this task changed the script outside the block functions: every block runs; that is the rule, and the full run this task needs anyway); then, on a scratch branch with one commit that edits a comment in `internal/core/delivery/receive.go`, `bash scripts/check-gates-selftest.sh --base HEAD~1` (expected: `acl-check-removed` runs, last line `check-gates-selftest: OK (1 of <total> blocks; <total-1> skipped: not applicable)`). Delete the scratch branch.

### Task 7.3: `make pre-push-checks` hands the base down, and a pass names its base

Eric's decision 13; plan ruling 35. The path rules and the gate-target table do not change in this task: `select_checks`, `gate_blocks`, the header's "Path rules" block and the existing rows of `scripts/testdata/pre-push/rows.txt` stay byte for byte (Step 5 proves it).

**Files:**
- Modify: `scripts/pre-push.sh` (`run_check`, `main_run`, `main_hook`; the header's "The checks" and "State" paragraphs), `scripts/pre-push-selftest.sh`, `scripts/gate.sh` (the `tests` mode gains `--paths FILE`), `scripts/gate-selftest.sh` and `scripts/testdata/gate/` (one case, `tests-mode-from-paths`), `scripts/verify-linux.sh` (the default mode reads `AGENTMESH_GATE_BASE`; it removes the base file where it clears a commit's pass), `scripts/verify-linux-selftest.sh`, `scripts/testdata/verify-linux/`, `CLAUDE.md` (the pre-push paragraph)

**Interfaces:**
- Produces: `pre-push.sh --run` calls each selected runner as before (`bash <runner> <tip>`) with `AGENTMESH_GATE_BASE=<base>` in its environment, the base it selected the checks with.
  - `gates-selftest`: `check-gates-selftest.sh` selects its blocks from that base (Task 7.2).
  - `verify-linux`: with the variable set, `verify-linux.sh COMMIT` writes `git diff --no-renames --name-only BASE COMMIT` into the snapshot directory before it mounts it and runs `bash scripts/gate.sh tests --paths <that file>` in the container in place of `make test test-conformance`: every package the change affects and every affected suite (on Linux every package is native), computed from the snapshot's own import graph. When the change affects no package (Eric's rule also selects this check for the `Dockerfile`, `scripts/verify-linux.sh` and `scripts/lib/devstate.sh`, which are in no package), everything runs, as without the variable, and the log says `verify-linux: the change affects no package: running everything`: the check never passes on nothing, and a push of only those paths can still pass. `go.mod` selects every package. Without the variable nothing changes: `make verify-linux COMMIT=x` and the release preflight run everything.
  - `windows-test`: the variable is ignored and the whole native set runs, as today (its scripts are plan 4's: Proposal 5).
- Produces: the base file. After a `gates-selftest` or `verify-linux` runner exits 0, `--run` records the pass as today and writes `<state>/passes/<check>/<tip>.base` holding the base (through `devstate_dir`; `scripts/lib/devstate.sh` does not change). `verify-linux.sh` stops recording its own pass when the variable is set, and removes the base file where it clears a commit's pass, so a later full run is not read as a selected one. `windows-test` gets no base file.
- Produces: the rule, in the hook and in `--run`'s "already passed": a pass counts when the pass file exists and either there is no base file (a full run, or a pass from before this task) or the base file holds the base in question. Otherwise the hook prints `<check> at <tip>: the recorded pass is for base <recorded>, this push needs <base>` and, as today, the `make pre-push-checks TIP=<tip> [BASE=<base>]` line; `--run` runs the check again and replaces the base file.
- State (Definition of Done D). A second `--run` with the same tip and base prints "already passed" and runs nothing. A second with another base reruns the two selected checks and leaves `windows-test`'s pass alone. Overlap: unchanged (the gates lock, the per-commit lock). A run killed between the pass file and the base file leaves a pass with no base file, which reads as a full pass: so the base file is written first and the pass file second, and a base file with no pass file is ignored and overwritten.

- [ ] **Step 0: Record the task base:** `git rev-parse HEAD`.
- [ ] **Step 1: Write the failing cases.** `pre-push-selftest.sh` (fake runners that record their environment): `base-reaches-the-runners`, `base-file-written-before-pass`, `already-passed-same-base`, `rerun-for-another-base`, `hook-refuses-pass-for-another-base` (exit 1, the message, the printed command carries `BASE=`), `hook-accepts-pass-without-base-file`, `windows-test-has-no-base-file`, `base-file-without-pass-is-ignored`. `verify-linux-selftest.sh` (fake `docker`): `base-selects-tests` (the recorded container command is `bash scripts/gate.sh tests --paths ...` and the snapshot holds the path list), `base-affects-no-package-runs-everything` (a `Dockerfile`-only change: the container runs `make test test-conformance`, and the log line), `no-base-is-everything` (the recorded command is `make test test-conformance`), `base-run-records-no-pass`, `full-run-removes-base-file`.
- [ ] **Step 2: Run** `make pre-push-selftest verify-linux-selftest`. Expected: the new cases FAIL.
- [ ] **Step 3: Implement.** `scripts/gate.sh tests --paths FILE` is the mode Task 2.4 added, reading changed paths from a file instead of the lists the host computed: it runs `plan -gate tests` inside the container, on the snapshot's own graph.
- [ ] **Step 4: Run** the two selftests (PASS), `make gate-selftest` (PASS), `shellcheck scripts/pre-push.sh scripts/verify-linux.sh scripts/gate.sh`.
- [ ] **Step 5: Prove the rules did not move.** `git diff <task base> -- scripts/testdata/pre-push/rows.txt` is empty; `git diff <task base> -- scripts/pre-push.sh` shows no changed line between `# Path rules` and `# A deleted .go file is read at BASE` and none inside `gate_blocks` or `select_checks`. Show both.
- [ ] **Step 6:** `make check BASE=<task base>`, then commit:

```bash
git add scripts/pre-push.sh scripts/pre-push-selftest.sh scripts/verify-linux.sh scripts/verify-linux-selftest.sh scripts/testdata/verify-linux scripts/gate.sh scripts/gate-selftest.sh scripts/testdata/gate CLAUDE.md
git commit -m "build(pre-push): the push checks select from the push's base: the gate selftest its blocks, verify-linux its packages; a pass names its base (#84)"
```

### Task 8: Part 1's documents, done gate and push

**Files:**
- Modify: `CLAUDE.md` (Commands: `make check`, `make verify` and `FULL=1`, `make gate-selftest`, `make vet-tagged`, `make test-race`, `check-gates` and its five steps, the CATS campaign and the hook's need for Docker, `make check-gates-selftest` with `BASE`, `FULL`, `ONLY` and the two groups, `--anchors-only`'s "worktree" wording, `verify-linux.sh --tree --commit`, the pre-push paragraph (the base file), `tools/pkgsets` (`affected`, `plan`, `tagged`); Design: the CATS paragraph's "native SQLite server"), `docs/adr/0030-network-only-server-and-separate-engines.md` (status line: "plan 3 part 1 built")

- [ ] **Step 0: Record the task base:** `git rev-parse HEAD`.
- [ ] **Step 1: Correct each statement** against the code of this commit, not memory. `rg -n -i 'busybox|no-Docker proof|throwaway worktree|native SQLite server' CLAUDE.md docs/cats.md docs/adr/0020-local-ci.md` shows only statements that are still true. Every sentence of `CLAUDE.md` that says a target is "part of `verify`" now says which tier it is in.
- [ ] **Step 2: Private-detail check** of the changed documents.
- [ ] **Step 3: Commit** `docs: the gates of ADR 0030 plan 3 part 1 (#84)` after `make check BASE=<task base>` (documents only: every step `skipped: not applicable`, `check: OK`).
- [ ] **Step 4: The selection.** `bash scripts/pre-push.sh --select "$(git merge-base HEAD origin/main)" HEAD`. Expected: `verify-linux` and `gates-selftest`, and no `windows-test` (Part 1 touches no path of that rule; `scripts/lib/devstate.sh` was not changed). If `windows-test` is listed, name the path that selected it in the report; it then runs in Step 5 and needs the Windows VM.
- [ ] **Step 5: Push gate, on that commit.** `make verify` in the background (the diff from `origin/main` is all of Part 1; last line `verify: OK`; list the steps it printed as `skipped: not applicable` in the report), then `make pre-push-checks` in the background (Part 1 changed `scripts/check-gates-selftest.sh` outside its block functions, so every block runs once more here; `verify-linux` runs the packages Part 1 affects). Show both results. Also `make cats-selftest` (a CATS path changed in Task 5, and it is in neither tier).
- [ ] **Step 6: Push** to `origin/main` (Touch ID; Eric approved the push of each part). Report the commits; the wall times of `make check` (Task 2.3 Step 7), of `make verify` selected and full (Task 2.4 Step 7) and of the selftest before (the last `gates-selftest` log under `<state dir>/logs/gates-selftest/`) and after; the answers to Proposals 1 to 6 and what was built for each; and that issue #98 is unblocked for the 14 packages that are server-only today.

---

# Part 2: the client leaves local mode

### Task 9: `internal/pgtest`, a Postgres store per test

**Files:**
- Create: `internal/pgtest/pgtest.go`, `internal/pgtest/raw.go`, `internal/pgtest/pgtest_test.go`
- Modify: `scripts/m4-exit-checks.sh` (the test-only list that holds `internal/respcheck`, `internal/arazzotest`, `internal/trusttest`), `scripts/check-gates-selftest.sh` blocks 2, 12 and 44, `tools/pkgsets/gates.go` (the row of block 2 goes), `scripts/check-gates.sh` (the header, step 2 `check_unit_excludes`, the groups), `Makefile` (the help text of `test` and `check-gates`)

**Interfaces:**
- Produces (package `pgtest`):
  - `func Run(m *testing.M) int`: `dbtest.Run(m)`. Every package that calls `pgtest` has `func TestMain(m *testing.M) { os.Exit(pgtest.Run(m)) }` or calls it from its own `TestMain`.
  - `func Schema() (dsn string, drop func(), err error)`: the same schema without a `testing.TB`, for a `TestMain` fixture (Task 26); the caller runs `drop`.
  - `func DSN(t testing.TB) string`: creates the schema `p_<unix seconds>_<8 hex>` on the database of `dbtest`'s Postgres, returns the DSN scoped to it (`postgres.WithSearchPath`), drops the schema in `t.Cleanup`, and sweeps `p_` schemas older than one hour once per process when `AGENTMESH_TEST_POSTGRES_DSN` is set (the rule of `internal/conformance/bus/helpers_test.go` `sweepStale`).
  - `func Open(t testing.TB) store.Store`: `OpenDSN(t, DSN(t), postgres.Options{})`.
  - `func OpenDSN(t testing.TB, dsn string, o postgres.Options) store.Store`: opens, fails the test on an error, closes in `t.Cleanup` before the schema is dropped.
  - `func SubscribeRaw(t testing.TB, st store.Store, identity, channel string)` and `func ScopedAdminRaw(t testing.TB, st store.Store, dsn, identity, scope string)`: the two helpers of `internal/storetest`, over a store and a schema-scoped DSN instead of a SQLite path; `const NormalizationError` moves with them.
- Nothing here skips: an unreachable Postgres fails the test, as `dbtest` does.
- Produces: `scripts/check-gates.sh` has four steps (`check_unreachable`, `check_no_skip`, `check_generator`, `check_transport_env`): `check_unit_excludes` is deleted (Decision 9; plan ruling 15; step 5 went in Task 4). `--server` runs the first and the last, `--host` the other two; `--list` prints 4 lines. This package is the first whose tests need Postgres inside `make test`, so the step that ran `make test` with an unreachable DSN and required a pass goes in this commit.

- [ ] **Step 0: Record the task base:** `git rev-parse HEAD` (it is `<task base>` in this task's gate step).
- [ ] **Step 1: Write the failing tests** in `pgtest_test.go`: `TestOpenIsIsolated` (a channel created through one `Open` is `store.ErrNotFound` through a second), `TestSchemaDroppedAtCleanup` (a subtest's schema name is absent from `pg_namespace` after the subtest ends), `TestSweepLeavesYoungSchemas`, `TestSubscribeRawAndScopedAdminRaw` (the row each writes is read back through the store), and `TestParallelStores` (64 goroutines each `Open`, append one message and close; no error contains `too many clients`).
- [ ] **Step 2: Run** `make test-linux CMD='go test -count=1 ./internal/pgtest/'`. Expected: build failure, `undefined: Open`.
- [ ] **Step 3: Implement.** If `TestParallelStores` fails with `too many clients`, start the test Postgres with `max_connections=400` in both places that start one (`internal/dbtest/postgres.go` `startPostgresContainer` and the sibling of `scripts/verify-linux.sh`), run `make verify-linux-selftest`, and say so in the commit message.
- [ ] **Step 4: Run** the same command. Expected: `ok  	github.com/ericfitz/agentmesh/internal/pgtest`.
- [ ] **Step 5: Add `internal/pgtest` to the m4 test-only list and one probe to block 12** (a file in `cmd/agentmesh-mcponly` that imports it; expected line `deps_violation=` naming `internal/pgtest`). Run `bash scripts/m4-exit-checks.sh --deps-only` (`deps_ok=1`).
- [ ] **Step 6: `check-gates`.** Delete the step; in the selftest delete block 2 and its row in `tools/pkgsets/gates.go`, drop its name from `CHECKS`, and change block 44's expectation of `check-gates.sh --list` from 5 steps to 4 (its three mutations of the script keep their anchors: check each still occurs once). Run `make check-gates`. Expected: exit 0, four steps named in the output. `.github/workflows/ci.yml`'s jobs `gate-negative` and `gate-negative-no-docker` keep their expected texts (`postgres from AGENTMESH_TEST_POSTGRES_DSN is unreachable`, `AGENTMESH_TEST_POSTGRES_DSN is unset and testcontainers could not start`): `dbtest` still prints both, now from `make test`; block 5 proves the first.
- [ ] **Step 7:** `make check BASE=<task base>`, commit `test(pgtest): a Postgres store in a schema per test; check-gates loses the Docker-free unit step (ADR 0030 Decision 9) (#84)`, then `bash scripts/check-gates-selftest.sh --only deps-rule-fires,platform-selection-fires,skip-in-wiring,ci-gate-negative-fires`.

### Task 10: `internal/servertest`, the server in the test process

**Files:**
- Create: `internal/servertest/servertest.go`, `internal/servertest/servertest_test.go`
- Modify: `scripts/m4-exit-checks.sh`, `scripts/check-gates-selftest.sh` block 12

**Interfaces:**
- Consumes: `pgtest.DSN`, `pgtest.OpenDSN`; `trusttest.New(t, now)`, `(*trusttest.Fixture).InstallStore`, `.Manager`; `cmd.Serve(ctx, cmd.Config)`; `token.NewIssuer`; `server.Bearer{Verifier: token.Verifier{Own: issuer}}` (the composition of `internal/server/cmd/cmd.go` lines 190 to 250).
- Produces (package `servertest`):

```go
type Options struct {
	Config       *core.Config     // nil: Pinned()
	Now          func() time.Time // nil: time.Now; the clock of the trust fixture, both cores and the issuer
	Registration identities.Mode  // "": identities.ModeOpen
	Notifier     notify.Notifier  // nil: Serve's default
}

type Server struct {
	URL   string             // http://127.0.0.1:<port>
	DSN   string             // the schema-scoped DSN
	Store store.Store        // a handle on the server's database
	Core  *core.Core         // a second core over Store with the same Config and clock (plan ruling 3)
	Trust *trusttest.Fixture
}

func Pinned() *core.Config // core.Defaults with WatchMergeSeconds 0 and MaintenanceIntervalSeconds 3600
func Start(t testing.TB, o Options) *Server // serves until t.Cleanup; fails the test if Serve returns an error
func (s *Server) Tick(ctx context.Context) (ran bool, report []maintenance.JobResult)
func (s *Server) MakeAdmin(t testing.TB, identity string, on bool)
// Profile is the server profile for this server: Server, RootThumbprint and Installation of the fixture.
func (s *Server) Profile(name, identity string) profile.Profile
// Register creates a key for identity, registers it, saves it under
// profile.CredentialDir(configDir, profileName) and makes the first contact (the pin and one
// bearer exchange into dataDir), so a later command prints no trust notice.
func (s *Server) Register(t testing.TB, configDir, dataDir, profileName, identity string, now func() time.Time)
```

- [ ] **Step 0: Record the task base:** `git rev-parse HEAD` (it is `<task base>` in this task's gate step).
- [ ] **Step 1: Write the failing tests:** `TestStartServesAndRegisters` (after `Register`, `client.Open` on the profile lists `general`), `TestRegisterLeavesNoNotice` (`client.Options.Notice` receives nothing on the Open after `Register`), `TestFakeClockSurvivesTwoHours` (a clock advanced by `SessionLeaseSeconds+LeaseSkewSeconds+7200` seconds; a call through the same profile still succeeds, with exactly one more token exchange), `TestTickRunsMaintenance` (`Tick` returns `ran == true` twice in a row), `TestMakeAdminThroughSecondCore` (an admin-only call is `forbidden` before and succeeds after), `TestTwoServersDoNotShareData`, `TestEnrollmentRegistration` (`Options.Registration` enrollment: a registration without a token is refused).
- [ ] **Step 2: Run** `make test-linux CMD='go test -count=1 ./internal/servertest/'`. Expected: build failure.
- [ ] **Step 3: Implement.** `Start` listens on `127.0.0.1:0` itself and passes the listener in `cmd.Config.Listener`; the issuer URL is the listener's address.
- [ ] **Step 4: Run** the same command. Expected: `ok`. Run it with `-count=5` once: no flake.
- [ ] **Step 5: m4 list and block 12 probe** for `internal/servertest`, as in Task 9 Step 5.
- [ ] **Step 6:** `make check BASE=<task base>`, commit `test(servertest): the server in the test process, dialed as a server profile (#84)`, then `--only deps-rule-fires`.

### Task 11: The `internal/mcpserver` tests leave local mode

**Files:**
- Create: `internal/mcpserver/serverenv_linux_test.go`
- Modify or rename: the test files of `internal/mcpserver` that use `newTestEnv`, `localmode` or `storetest` (`server_test.go`, `sessions_test.go`, `run_test.go`, `provenance_test.go`, `senderkind_test.go`, `health_test.go`, `storelog_test.go`, `rawsub_test.go` and the rest `rg -l 'newTestEnv|localmode\.|storetest\.' internal/mcpserver` lists, 13 fixture files plus `rawsub_test.go`)

**Interfaces:**
- Consumes: `servertest.Start`, `Pinned`, `(*Server).Register`, `.Profile`, `.Core`, `.Tick`, `.MakeAdmin`; `pgtest.SubscribeRaw`, `ScopedAdminRaw`.
- Produces (test-only, package `mcpserver`, in `serverenv_linux_test.go`): `type serverEnv struct { *testEnv; srv *servertest.Server }`; `func newServerEnv(t *testing.T, o ...servertest.Options) *serverEnv` (a `testEnv` whose `default` profile is `srv.Profile("default", "pat")`, with `pat` registered); `func (e *serverEnv) register(t *testing.T, identities ...string)`; `clientOptions` and `conn` as today without `Local`.

The rule for every test function of the package (the same rule in Tasks 12 to 15):
1. It opens a Bus or starts a server, directly or through a helper: it moves to a `*_linux_test.go` file and uses `newServerEnv`. A file whose tests all move is renamed with `git mv x_test.go x_linux_test.go`; a mixed file is split.
2. It asserts a behavior only local mode has (plan ruling 4): it stays as it is, on local mode. List these in the commit message; Task 17 deletes them.
3. Neither: it stays where it is.

- [ ] **Step 0: Record the task base:** `git rev-parse HEAD` (it is `<task base>` in this task's gate step).
- [ ] **Step 1: Record the baseline:** `cat internal/mcpserver/*_test.go | rg -c '^func Test'` (83 on 2026-12-04).
- [ ] **Step 2: Write `serverenv_linux_test.go`** and move `sessions_test.go` first (the fake clock and the eight maintenance ticks): `o.Local = localmode.Opener(...)` becomes `newServerEnv(t, servertest.Options{Config: &cfg, Now: clk.now})` with `o.Now = clk.now` on the client; `maintenance.New(localmode.Core(c)).Tick(ctx)` becomes `e.srv.Tick(ctx)`.
- [ ] **Step 3: Run** `make test-linux CMD='go test -count=1 -run "TestSession|TestResume" ./internal/mcpserver/'`. Expected: `ok`. A test that fails because the identity it uses was never registered gets `e.register(t, ...)`; one that fails because server mode behaves differently is rewritten to the server-mode behavior and named in the commit message (Review Focus 4).
- [ ] **Step 4: Move the remaining files** by the rule.
- [ ] **Step 5: Verify.** The count of Step 1 is unchanged; `make test-linux CMD='go test -count=1 ./internal/mcpserver/'` prints `ok  	github.com/ericfitz/agentmesh/internal/mcpserver`; native `go test -count=1 ./internal/mcpserver/` passes; the direct-import command of "Measured" lists, for this package, only files that hold rule-2 tests; `make platform-check` exits 0; `make lint` and `make vet-cross` pass (a helper left in a native file without a caller trips `unused`; one moved to a Linux file breaks the darwin and windows compile).
- [ ] **Step 6:** `make check BASE=<task base>`, commit `test(mcpserver): the tests dial an in-process server on Postgres; Linux-only files (#84)`, then `--only tool-coverage-fires`.

### Task 12: The `internal/tui` tests leave SQLite

**Files:**
- Rename: `internal/tui/fixture_test.go` to `fixture_linux_test.go`, and every test file whose tests use `busFixture`, `newCore`, `newFixture` or `newFixtureWith` (28 files by `rg -l` on 2026-12-04)
- Modify: `internal/tui/client_test.go:696` (its own `sqlite.Open`), `view_test.go:68`, `health_test.go:22-36` (the `local · /tmp/x/bus.sqlite` strings are host descriptions passed in: keep the tests, change the literal to `http://localhost:8420` and the expected health line to the Postgres engine)
- Add: `func TestMain` calling `pgtest.Run` in a `main_linux_test.go`

**Interfaces:**
- Consumes: `pgtest.Open`.
- Produces: `newCore(t)` opens `pgtest.Open(t)` instead of `sqlite.Open`; nothing else of the fixture changes (`internal/bus/local` stays: Proposal 11).

- [ ] **Step 0: Record the task base:** `git rev-parse HEAD` (it is `<task base>` in this task's gate step).
- [ ] **Step 1: Baseline** (332).
- [ ] **Step 2: Change `newCore` and the second `sqlite.Open`, rename the files,** split a file that also holds tests without the fixture (the seven files listed under "Measured" stay as they are).
- [ ] **Step 3: Verify** as Task 11 Step 5 for `./internal/tui/`. Also `make test-linux CMD='go test -count=1 -v -run "^(TestBothModes|TestNoInboxView)$" ./internal/tui/'`: both legs of `TestBothModes` pass.
- [ ] **Step 4: Selftest paths.** Block 25 appends to `internal/tui/run_test.go` and block 26 mutates files of the package: `rg -n 'internal/tui/' scripts/` and fix each renamed path.
- [ ] **Step 5:** `make check BASE=<task base>`, commit `test(tui): the fixture's core runs on Postgres; Linux-only files (#84)`, then `--only tui-hint-mutation,m8-exit-script-fires`.

### Task 13: The `internal/cli` tests, part 1: the fixture and the command tests

**Files:**
- Create: `internal/cli/serverenv_linux_test.go`
- Modify or rename: the command tests of `internal/cli` (`messages`, `channels`, `sessions`, `memories`, `tasks`, `scopes`, `status`, `health`, `agentstatus`, `search`, `history`, `identities`, `signingkeys`, `bridges`-adjacent and `common_test.go`'s Bus tests: every file `rg -l 'newTestEnv|storetest\.|localmode\.' internal/cli` lists that Task 14 does not name, `rawsub_test.go` included)
- Modify: `internal/cli/testenv_test.go` (`newTestEnv` stays native and keeps the local opener until Task 17)

**Interfaces:**
- Consumes: as Task 11.
- Produces (test-only, package `cli`): `type serverEnv struct { *testEnv; srv *servertest.Server }`; `func newServerEnv(t *testing.T, o ...servertest.Options) *serverEnv` (sets `testClientOptions` to a function that pins nothing: server mode reads neither `PollInterval` nor `Notifier`, and the wake speed comes from `servertest.Pinned`; writes `default` as `srv.Profile("default", "pat")`, registers `pat`, restores the package variables in `t.Cleanup` as `newTestEnv` does); `func (e *serverEnv) register(t *testing.T, identities ...string)`; `conn` without `Local`.

- [ ] **Step 0: Record the task base:** `git rev-parse HEAD` (it is `<task base>` in this task's gate step).
- [ ] **Step 1: Baseline** (270, 12 of them already in Linux files).
- [ ] **Step 2: Write `serverenv_linux_test.go`** and move `messages_test.go` first (`TestSendReceiveAck` and the `Store.Read` at line 99, which becomes `e.srv.Store.Read`).
- [ ] **Step 3: Run** `make test-linux CMD='go test -count=1 -run "TestSend|TestReceive" ./internal/cli/'`. Expected: `ok`.
- [ ] **Step 4: Move the rest of this task's files** by the rule of Task 11. `MakeAdmin` through `localmode.Core` becomes `e.srv.MakeAdmin`. `status_test.go`'s assertion of the SQLite path is rule 2: it stays.
- [ ] **Step 5: Verify** as Task 11 Step 5 for `./internal/cli/`.
- [ ] **Step 6:** `make check BASE=<task base>`, commit `test(cli): the command tests dial an in-process server on Postgres (#84)`.

### Task 14: The `internal/cli` tests, part 2: hooks, `wait`, `watch`, `park`, the TUI entry, `install`, `config`, `uninstall`

**Files:**
- Modify or rename: `stophook_test.go`, `subagenthook`, `sessionstarthook_test.go`, `wait_test.go`, `watch_test.go`, `park`, `unpark`, `session` tests, `tui_test.go`, `tui_log_test.go`, `logs`, `skew_test.go`, `human_test.go`, `homeid_test.go`, `install_test.go`, `config_test.go`, `uninstall_test.go`, `uninstall_purge_test.go`, and the existing `*_linux_test.go` files that start a server through `cmd.Run` with `-sqlite` (`register`, `login`, `human`, `trust`, `renewal`, `signingkeys`, `notoken`, `tui`)

**Interfaces:**
- Consumes: `newServerEnv` (Task 13), `pgtest.DSN`.
- Produces: in the existing Linux files, `startServer` passes `-postgres pgtest.DSN(t)` and `trusttest` settings that do not name SQLite (until Task 23 renames them, call `trusttest.New(t, time.Time{})`, `InstallStore` on `pgtest.OpenDSN` and `Sets()` as `internal/conformance/bus/helpers_test.go` `serverTrust` does).

- [ ] **Step 0: Record the task base:** `git rev-parse HEAD` (it is `<task base>` in this task's gate step).
- [ ] **Step 1: Move the hook, `wait`, `watch` and `park` tests.** The Stop hook's count now goes through a bearer: every identity a hook test uses is registered first, so the hook finds a cached bearer (`Register` warms it).
- [ ] **Step 2: Run** `make test-linux CMD='go test -count=1 -run "Hook|TestWait|TestWatch|TestPark|TestUnpark" ./internal/cli/'`. Expected: `ok`; run it with `-count=3` once.
- [ ] **Step 3: Move the rest.** `install`, `config`, `uninstall` and `homeid` tests open no Bus: they stay native, untouched (Tasks 16 and 20 change them). `TestRunTUILocalProfile`, `TestRunTUIOSUserFallback`, `TestRunTUINoIdentityNoUser`, `TestRunTUIOSUserWithKeys`, `TestRunTUIHostnameFallback` and `TestRunTUIWarnsOnSharedIdentity` are rule 2: they stay.
- [ ] **Step 4: Verify** as Task 11 Step 5. After this task `rg -l 'localmode\.' internal/cli --glob '*_test.go'` lists only files that hold rule-2 tests; the commit message lists those tests.
- [ ] **Step 5:** `make check BASE=<task base>`, commit `test(cli): hook, wake and server tests on Postgres; Linux-only files (#84)`, then `--only access-rule-sites-fires,m6-exit-script-fires`.

### Task 15: The `internal/client` and `internal/mcpcli` server tests move to Postgres; `internal/gen`'s spec test becomes Linux-only

**Files:**
- Modify: `internal/client/server_linux_test.go` (`startServer`, `registerServerProfile`), `human_linux_test.go`, `probe_linux_test.go`, `registration_linux_test.go`, `trust_linux_test.go`; `internal/mcpcli/server_linux_test.go` and the four Linux files that call it
- Rename: `internal/gen/openapi31_test.go` to `openapi31_linux_test.go`, and any test of `internal/gen` that reaches `spec.GetSpec` through a helper of that file
- Create: `main_linux_test.go` with `TestMain` calling `pgtest.Run` in each package that lacks one

**Interfaces:**
- Consumes: `pgtest.DSN`, `pgtest.OpenDSN`, the `trusttest` calls named in Task 14.
- Produces: `startServer(t, extra ...string) string` in both packages runs `cmd.Run` with `-postgres` on a fresh schema. The tests of `internal/client` that only resolve profiles (`resolve_test.go`, `conn_test.go`, `trust_test.go`) are untouched here: Tasks 17 and 19 change them.

- [ ] **Step 0: Record the task base:** `git rev-parse HEAD` (it is `<task base>` in this task's gate step).
- [ ] **Step 1: Baselines** (106 and 46; `internal/gen` by the same count).
- [ ] **Step 2: Change the two `startServer` helpers** and `registerServerProfile`.
- [ ] **Step 3: Run** `make test-linux CMD='go test -count=1 ./internal/client/ ./internal/mcpcli/ ./internal/gen/'`. Expected: three `ok` lines.
- [ ] **Step 4: Rename the `internal/gen` test file(s).** Native `go test ./internal/gen/` still passes with what stays.
- [ ] **Step 5: Verify** as Task 11 Step 5 for the three packages. `rg -n '"-sqlite"|SQLiteSets|SQLiteFixture' internal/cli internal/client internal/mcpcli internal/mcpserver internal/tui` prints nothing.
- [ ] **Step 6:** `make check BASE=<task base>`, commit `test(client,mcpcli,gen): server tests on Postgres; the embedded-spec test is Linux-only (#84)`, then `--only spec-validation-fires,spec-examples-fire` (they run `./internal/gen`).

### Task 16: `install` writes no profile; `config` copies the server from `default` (Proposal 8)

**Files:**
- Modify: `internal/cli/install.go` (delete `defaultProfile` at 310-333 and its call; the final "next" line), `internal/cli/config.go` (the new-profile branch at 137-152, `nextStep` at 310-320, `validIdentity` at 355-366), `internal/mcpserver/prompt.go` (`ConfigPrompt`, the register steps), `internal/cli/install_test.go`, `internal/cli/config_test.go`, the mcpserver prompt tests

**Interfaces:**
- Produces: `agentmesh install` never creates or changes `config.json`. When `config.json` defines no `default` profile its last line is ``next: run `agentmesh-deploy up` to start a local server, or `agentmesh register -server URL` to use an existing one``.
- Produces: `agentmesh config` on an undefined repository profile writes `{mode: server, server, root_thumbprint, installation, insecure_http}` copied from `cfg.Profiles["default"]` plus the identity (plan ruling 7). With no `default` defined it writes nothing and exits 2: `agentmesh config: <path> defines no default profile to copy the server from: run agentmesh-deploy up (a local server) or agentmesh register -server URL first`. `-dry-run` refuses the same way.
- Produces: `nextStep` prints the `agentmesh register` line whenever the profile's identity has no credential; `ConfigPrompt` and the full edition's register steps say to run `agentmesh register` for the repository identity when `agentmesh config` printed that line.
- Produces: `validIdentity` calls `names.FileNameRule` (it no longer builds a `mode: local` profile).

- [ ] **Step 0: Record the task base:** `git rev-parse HEAD` (it is `<task base>` in this task's gate step).
- [ ] **Step 1: Write the failing tests.** `TestInstallWritesNoProfile` (after `install` in an empty config directory, `config.json` does not exist; stdout holds no `wrote` line for it), `TestInstallLeavesConfigAlone` (an existing file is byte-identical), `TestInstallNextStepNamesDeploy`, `TestConfigCopiesDefaultServer` (a `default` with all four members; the repository profile equals them and has the repository's identity), `TestConfigDoesNotCopyOIDCOrCredentialProcess`, `TestConfigRefusesWithoutDefault` (exit 2, stderr contains `agentmesh-deploy up`, no `.local/agentmesh.json`, no `config.json`), `TestConfigDryRunRefusesWithoutDefault`, `TestConfigPromptNamesRegister`.
- [ ] **Step 2: Run** `go test -count=1 -run 'TestInstall|TestConfig' ./internal/cli/ ./internal/mcpserver/`. Expected: the new tests FAIL.
- [ ] **Step 3: Implement.** Existing `config` tests that relied on a local repository profile get a `default` server profile in their fixture; a test that asserted `mode: local` in the written profile is rewritten to the copy.
- [ ] **Step 4: Run** the same command (PASS), `make lint`.
- [ ] **Step 5:** `make check BASE=<task base>`, commit `feat(cli)!: install writes no profile; config copies the server from default and names agentmesh-deploy up (#84)`.

### Task 17: The client stops linking local mode

**Files:**
- Delete: `internal/client/localmode/` (4 files, 16 tests)
- Modify: `internal/cli/cli.go:89`, `common.go:58-80` (the opener line and the `OpenLogger` block), `stophook.go:163`, `tui.go` (the two `OpenLogger` uses), `internal/mcpserver/run.go:63`; `internal/client/options.go` (delete `Local`, `LocalOpener`, `Maintenance`, `OpenLogger`, `Notifier`, `PollInterval`, `NoLocalModeError`), `conn.go` (delete `Conn.Local`, `NewConn`; `Open`'s local branch), `doc.go`; `internal/profile/config.go:236` (`DefaultProfile`); `internal/mcpcli/help.go` (the troubleshoot entry at 395-401) and `internal/mcpcli/testdata/help/troubleshoot.txt`
- Modify (tests): `internal/cli/testenv_test.go`, `internal/mcpserver/server_test.go` (`newTestEnv`), `internal/client/conn_test.go`, `resolve_test.go`, `internal/e2e/mcponly_test.go:225-240`, `internal/server/routes_test.go:40`, and every rule-2 test the commit messages of Tasks 11 to 14 listed
- Modify (gates): `tools/pkgsets/sets.go` (`nativeDespite` becomes empty), `tools/pkgsets/sets_test.go`, `scripts/pre-push.sh:103` (`SERVER_ONLY_DIRS`), `scripts/testdata/pre-push/rows.txt`, `scripts/check-gates-selftest.sh` blocks 24 (lines 977-982) and 33 (line 1331 and `M10_LEAVES`), `scripts/m10-exit-checks.sh:22-23,114`, `scripts/m6-exit-checks.sh:35-38`, `scripts/m8-exit-checks.sh:5-12,71` and block 25 (`cli=1`)

**Interfaces:**
- Produces: `profile.DefaultProfile()` returns `{Name: "default", Mode: ModeServer, Server: "http://localhost:8420"}`.
- Produces: `client.Open` on a profile whose mode is `local` returns a `ResolveError`: `profile "<name>": mode "local" is not supported: every profile is a server profile (agentmesh-deploy up starts a local server)`. Task 19 removes this branch with the member.
- Produces (plan ruling 8): when the resolved profile is the built-in fallback, the identity-required and the missing-credential `ResolveError`s end with ``; run `agentmesh-deploy up` to start a local server, or `agentmesh register -server URL` ``.
- Produces: the test environments' native `newTestEnv` writes `default` as a server profile at `http://127.0.0.1:1` (a port nothing listens on, so a native test that dials by mistake fails at once and never reaches a developer's deployment on 8420).
- Produces: m8 expects `modes=2 noinbox=1 cli=1` (`TestRunTUIServerProfile` alone; plan ruling 11).
- Produces: `SERVER_ONLY_DIRS` gains the 25 directories listed under "Measured"; `rows.txt` gains one `none` row for a `_windows.go` file in `internal/core` and one in `internal/server`.

- [ ] **Step 0: Record the task base:** `git rev-parse HEAD` (it is `<task base>` in this task's gate step).
- [ ] **Step 1: Write the failing tests.** `TestBuiltInDefaultIsLocalhostServer` (`internal/profile`), `TestBuiltInDefaultNamesDeploy` (`internal/client`: `Resolve` with no `config.json` and no identity; the error contains `agentmesh-deploy up`; with a `default` defined it does not), `TestOpenRefusesLocalMode` (`internal/client`), `TestStopHookFallsOpenWithoutServer` (`internal/cli`, native: a registered-looking credential, the server at `http://127.0.0.1:1`; exit 0, empty stdout, a `hook-<pid>.log` in the log directory, and a return inside the hook's own 500 ms bound plus scheduling slack: the bound, not the refusal, ends it, because a refused loopback connect takes about two seconds on Windows), `TestMCPStartsWithoutServer` (`internal/mcpserver`, native: the server starts and a tool call answers `unavailable`).
- [ ] **Step 2: Run them.** Expected: FAIL (the default is local; the hook opens a SQLite file).
- [ ] **Step 3: Unlink.** Delete the three assignments, the options (`Notifier` and `PollInterval` among them: Eric's decision 9), the package and the rule-2 tests; update the two `newTestEnv` functions. Then measure for Eric's decision 14 and put both outputs in the commit message: `go list -deps . ./cmd/agentmesh-mcponly ./cmd/agentmesh-deploy | rg 'agentmesh/internal/core/notify$'` (expected: nothing; if it prints a line, name the importing package with `go list -deps -f '{{.ImportPath}}: {{.Imports}}'` and Task 18 keeps the exception) and `rg -n 'NewPolling' --glob '*.go' .` (expected: its own file and tests, `internal/server/cmd/replaced_test.go` and two files of `internal/conformance/bus`; the polling notifier is not deleted here: Proposal 6 and Task 25). Replace `TestMCPOnly`'s leaf `9-no-local-mode` with `9-local-profile-refused` (the same profile, the new message); `mcponly=9` is unchanged.
- [ ] **Step 4: Gates.** Empty `nativeDespite`; extend `SERVER_ONLY_DIRS` and `rows.txt`; in block 24 delete the `localmode.go` mutation; in block 33 point the transitive probe at `internal/server` in place of `internal/client/localmode` and rename the leaf; drop `client/localmode` from the m10 regex and the m6 header; `routes_test.go:40` loses `"../client/localmode"`, and the `testInputs` row of `internal/server` loses that path.
- [ ] **Step 5: Verify.**

```bash
go build . ./cmd/agentmesh-mcponly ./cmd/agentmesh-deploy
go list -deps . | rg 'agentmesh/internal/(store|server|core)|jackc/pgx|modernc'   # prints nothing
go run ./tools/pkgsets server-only | wc -l                                       # 39
go run ./tools/pkgsets check                                                      # exit 0, no platform_violation= line
make pre-push-selftest
```

- [ ] **Step 6: Counts.** For `internal/cli`, `internal/mcpserver` and `internal/client`: the count of `^func Test` equals the baseline of Tasks 11, 13 and 15 plus the tests of Step 1 minus the deleted tests, each named with its reason in the commit message. `make test-linux CMD='go test -count=1 ./internal/cli/ ./internal/mcpserver/ ./internal/client/ ./internal/mcpcli/ ./internal/e2e/'`: five `ok` lines.
- [ ] **Step 7:** `make check BASE=<task base>`, commit `feat(client)!: remove local mode: the client links no core, server or store; the built-in default is http://localhost:8420 (#84)`, then `--only replaced-exit-code-ignored,m10-deps-rule-fires,m6-exit-script-fires,m8-exit-script-fires,platform-selection-fires`.

### Task 18: `.` joins the m11 full clause

**Files:**
- Modify: `scripts/m11-exit-checks.sh` (header 4-23, `FULL`, delete `INTERIM` and `interim_re`; `full_skip` at 38), `scripts/check-gates-selftest.sh` block 43 (2063-2109)
- Modify when Task 17 measured no client import of `internal/core/notify` (plan ruling 37): `scripts/m6-exit-checks.sh:36,87`, the notify probes of blocks 23 (line 899) and 33 (lines 1292 and 1334-1337), and whatever else `rg -n 'core/notify' scripts/` lists as an allowed edge

**Interfaces:**
- Produces: `FULL=(. ./cmd/agentmesh-mcponly ./cmd/agentmesh-deploy)`; two clauses, `full` and `sdk`; a violation line is `deps_violation=<binary> links <package> [rule full|sdk]`.
- Produces (Eric's decision 14): when Task 17's commit message records no client import of `internal/core/notify`, the m11 full clause has no exception: `full_skip` goes, and a client that links `internal/core/notify` is a `[rule full]` violation. The same edge goes from the m6 rule and from the probes of blocks 23 and 33, which then expect a violation where they expected a pass (plan ruling 37). When Task 17 found an import, none of that happens: the exception and the three probes stay, and the commit message names the importer.

- [ ] **Step 0: Record the task base:** `git rev-parse HEAD` (it is `<task base>` in this task's gate step).
- [ ] **Step 1: Change block 43 first:** the root probe (`probe_m11.go`, package main, importing `internal/server/cmd`, `internal/store/postgres` and `pgx/v5/stdlib`) expects three `[rule full]` lines naming `github.com/ericfitz/agentmesh`; add a root probe importing `internal/core/rules` (expects `[rule full]`); the `internal/core/notify` probe expects `[rule full]` too when the exception goes (and `deps_ok=1` when Task 17 found an import and it stays). Change the probes of blocks 23 and 33 the same way.
- [ ] **Step 2: Change the script** in the same commit as the block (a block that expects a rule the script lacks is a red selftest on `main`). Run `bash scripts/m11-exit-checks.sh --deps-only`. Expected: `deps_ok=1`. Run it with a scratch file `probe_m11.go` at the root importing `internal/core/rules`: expected `deps_violation=github.com/ericfitz/agentmesh links github.com/ericfitz/agentmesh/internal/core/rules [rule full]`, exit 1; delete the file. With the exception gone, `bash scripts/m6-exit-checks.sh --deps-only` and `bash scripts/m10-exit-checks.sh --deps-only` still print `deps_ok=1` on the unprobed tree.
- [ ] **Step 3:** `make check BASE=<task base>`, commit `test(gates): the agentmesh client joins the m11 full clause; the interim clause and the notify exception go (#84)`, then `--only m11-deps-rule-fires,m6-exit-script-fires,m10-deps-rule-fires`.

### Task 19: `mode` and `sqlite` leave `config.json`

Eric's decision 3: the member is removed, and the loader refuses it and names it.

**Files:**
- Modify: `internal/profile/config.go` (delete `Mode`, `ModeLocal`, `ModeServer`, `Profile.Mode`, `Profile.SQLite`, `SQLitePath`; `Validate` is the server branch alone), `select.go:86-90`; `internal/client/options.go` (the `Mode` sites at 170, 176, 210, 214, 230, 274), `conn.go` (`Open` calls `openServer`), `probe.go:62-64`, `registration.go:125-130,237`; `internal/mcpcli/check.go:38,50`, `help.go:57` and `testdata/help/overview.txt`; `internal/cli/config.go`, `login.go:44`, `signingkeys.go:93`, `skew.go:26`, `status.go:33-34`, `tui.go:61,244-247`; `internal/deploy/profile.go:24,91-93`, `down.go:181`; `internal/testkit/testkit.go`; `internal/servertest/servertest.go` (`Profile`)
- Modify (tests): every `Mode: profile.ModeServer` literal (delete the member) and every `ModeLocal` case in `internal/profile/config_test.go`, `select_test.go`, `internal/client/resolve_test.go`, `conn_test.go`, `trust_test.go`, `registration_test.go`, `internal/mcpcli/check_test.go`, `internal/deploy/profile_test.go`, `internal/e2e/mcponly_test.go`

**Interfaces:**
- Produces: a profile is `{server, identity, credential_process, oidc, insecure_http, root_thumbprint, installation}`; `server` is required. `config.json` with a `mode` or `sqlite` member fails `profile.Load` with the strict loader's error naming the path and the member; nothing special-cases the old values (plan ruling 6).
- Produces: `agentmesh register` has no local-profile refusal (`internal/client/registration.go:129-130` goes; Proposal 8): on a defined profile it registers, on an undefined one it needs `-server` as today. `TestRegisterHasNoLocalRefusal` (`internal/client`, the message `a local profile needs no registration` occurs nowhere in the tree).
- Produces: `status`'s `where` is the profile's server URL; the TUI's host description is `<server URL>`; `agentmesh-deploy up`'s profile notice no longer has a "local-mode profile" case.

- [ ] **Step 0: Record the task base:** `git rev-parse HEAD` (it is `<task base>` in this task's gate step).
- [ ] **Step 1: Write the failing tests.** `TestProfileHasNoModeMember` (a saved profile's JSON has no `mode` key), `TestOldLocalProfileRefused` (`internal/profile`: `{"profiles":{"default":{"mode":"local"}}}` fails `Load`; the error contains the path and `mode`), `TestOldSQLiteMemberRefused`, `TestHooksFallOpenOnOldConfig` (`internal/cli`, native, table over `stop-hook`, `subagent-hook`, `session-start-hook`, `unpark`: exit 0, empty stdout), `TestCommandsExitTwoOnOldConfig` (`send`, `status`, `mcp`: exit 2, stderr names the file), `TestUninstallWithOldConfig` (`uninstall` without `-purge` removes the harness entries and exits 0; `-purge` exits 2 naming the file, and deletes nothing).
- [ ] **Step 2: Run them.** Expected: FAIL.
- [ ] **Step 3: Remove the members and every use.** `ResolveIdentity`'s `sel.Fallback != "" && p.Mode != ModeServer` case goes; the credential-file case stays until Task 20.
- [ ] **Step 4: Tests.** Delete the `ModeLocal` cases by name; a case that tested a server-only member's refusal on a local profile has no successor.
- [ ] **Step 5: Verify.** `rg -n 'ModeLocal|ModeServer|SQLitePath|\.SQLite\b' --glob '*.go' internal cmd . | rg -v 'internal/server/|internal/store/'` prints nothing. Counts as Task 17 Step 6 for `internal/profile`, `internal/client`, `internal/cli`, `internal/mcpcli`, `internal/deploy`. `make test-linux CMD='go test -count=1 ./internal/...'` prints `ok` for each.
- [ ] **Step 6:** `make check BASE=<task base>`, then `make deploy-e2e` (the deploy tool writes the profile, and no commit gate runs it); commit `feat(profile)!: a profile is a server profile: mode and sqlite leave config.json (#84)`.

### Task 20: The TUI's OS-login fallback, the leftovers and `uninstall -purge`

**Files:**
- Modify: `internal/cli/tui.go:50-75` (the fallback branch, `HumanIdentity`), `internal/client/options.go` (`FallbackIdentity`, `HumanIdentity` and their use in `Resolve`), `internal/profile/select.go` (`IdentitySelection.Fallback`, `SkipProfile`, the `os-user` source), `internal/cli/uninstall.go:296-312,390-420` (`dataDirNames`, `profileDatabases`, the help text at 111 and 173), `internal/core/identities/human.go:150` (`RegisterLocalHuman`) and its test, `internal/bus/signingkeys.go:6` (the text `(local mode)`), `api/openapi.yaml` descriptions at 2512, 2546, 3418, 3771, 3995 and 5131 (documentation only)
- Modify (tests): `internal/cli/tui_test.go`, `uninstall_purge_test.go`, `internal/profile/select_test.go`, `internal/client/resolve_test.go`

**Interfaces:**
- Produces: `agentmesh tui` always signs a human in through the profile's `oidc`: `-identity` is exit 2, a profile without `oidc` is exit 2 naming `agentmesh-deploy up -human EMAIL`. Identity sources are `flag`, `env`, `profile`, `credential` and `sign-in`; `os-user` is gone. `internal/osuser` stays (Decision 16's guard and the `<user>-home` identity of `agentmesh config` use it).
- Produces: `dataDirNames` is `tokens`, `sessions`, `logs`, `.DS_Store`; a leftover `agentmesh.sqlite` (or `-wal`, `-shm`, `-journal`) makes `uninstall -purge` refuse, naming it (plan ruling 9).

- [ ] **Step 0: Record the task base:** `git rev-parse HEAD` (it is `<task base>` in this task's gate step).
- [ ] **Step 1: Write the failing tests.** `TestRunTUINoOIDCNamesDeployHuman`, `TestResolveHasNoOSUserSource`, `TestPurgeRefusesLeftoverSQLite` (exit 2, stderr contains `agentmesh.sqlite`, the directory is intact), `TestPurgeAllowedNames` (the literal list above).
- [ ] **Step 2: Run them.** Expected: FAIL.
- [ ] **Step 3: Implement,** then `make generate` (the embedded spec changes; `git diff --stat internal/gen` shows `spec` only) and `make spec-lint`.
- [ ] **Step 4: Verify.** `rg -n -i 'local mode|local profile|os-user|FallbackIdentity|RegisterLocalHuman' --glob '*.go' --glob '*.yaml' internal cmd api . | rg -v '^docs/'` prints only `internal/mcpserver/guard.go` and `internal/mcpcli/check.go` (Decision 16). Then the m8 log (its counts changed in Task 17), which must come from a Linux run: `bash scripts/verify-linux.sh --tree --log "$SCRATCH/tui.log" -- go test -count=1 -v -run '^(TestBothModes|TestNoInboxView|TestRunTUI.*)$' ./internal/tui/ ./internal/cli/` and `bash scripts/m8-exit-checks.sh "$SCRATCH/tui.log"` (`$SCRATCH` is the session's scratch directory). Expected: `modes=2`, `cli=1`, exit 0.
- [ ] **Step 5:** `make check BASE=<task base>`, commit `feat(tui)!: a human always signs in: the OS-login fallback and the SQLite purge exceptions go (#84)`, then `--only m8-exit-script-fires,error-responses-fire,spec-examples-fire`.

### Task 21: Part 2's documents, done gate and push

**Files:**
- Modify: `CLAUDE.md` (the client commands, `internal/profile`, `internal/client`, `internal/sessionstate`, `tui`, `install`, `config`, `uninstall`, the m11 and m6 entries, the Decision 20 paragraph's "local mode" wording), `README.md:7,27,43,56,60`, `docs/tui.md` (Start, Server profiles and sign-in, Identity, Health, Settings, What differs from v1), `docs/install.md:85,101,165,204`, `docs/journeys.md:428`, `docs/ops/inspection.md:16`, `docs/ops/health.md:131-141`, `docs/ops/signing-keys.md:3,269`, `docs/ops/admin-bootstrap.md:108`, `docs/security/threat-model-server.md:5,25`, `internal/cli/skills/using-agentmesh/SKILL.md:15`, `docs/adr/0030-network-only-server-and-separate-engines.md` (status line: "plan 3 part 2 built")

- [ ] **Step 0: Record the task base:** `git rev-parse HEAD` (it is `<task base>` in this task's gate step).
- [ ] **Step 1: Correct each file.** Every statement is checked against the code of this commit, not memory. `docs/install.md` changes only at the four lines. Run `rg -n -i 'local mode|local profile|mode: local|"mode": "local"|os login|os-user' CLAUDE.md README.md docs/*.md docs/ops docs/security internal/cli/skills`: what remains is Decision 16's guard and nothing else.
- [ ] **Step 2: Private-detail check** of the changed documents (no hostname, user id or email of the machine-local stack).
- [ ] **Step 3:** `make check BASE=<task base>` (documents only, but `docs/ops/**` is a test input of `internal/server/config`, so its tests run), then commit `docs: the client has no local mode (ADR 0030 plan 3 part 2) (#84)`.
- [ ] **Step 4: Push gate, on that commit.** `make verify` in the background: it selects from Part 2's diff against `origin/main`; expected last line `verify: OK`. Report the steps it printed as `skipped: not applicable`; `tests`, `suites`, `vet-cross` and `deploy-e2e` must not be among them (Part 2 changes the core's importers and the deploy tool's profile code), and if one is, that is a table bug: stop. Then `make pre-push-checks` in the background: it selects `windows-test` (the Windows VM and the Keychain items; the whole native set), `verify-linux` (the packages Part 2 affects) and `gates-selftest` (the blocks Part 2's paths select; Docker; bounded at 5400 s). Show both results. A fix is a new commit and both run again.
- [ ] **Step 5: Push** to `origin/main` (Touch ID; Eric approved the push of each part). Report the commits, the selftest's wall time and the `windows-test` wall time next to the last run before this plan.

---

# Part 3: one engine

### Task 22: The `internal/core/...` tests move to Postgres; `internal/storetest` goes

**Files:**
- Modify: the 16 test files of `internal/core` and its subpackages that open SQLite (`rg -l 'store/sqlite"|storetest"' internal/core`: `internal/core` 3, `channels`, `embed`, `health` 2, `identities`, `maintenance` 2, `messaging`, `sessions`, `signingkeys` 2, `statuses`, `access` 1)
- Create: a `TestMain` calling `pgtest.Run` in each of those packages that has none
- Delete: `internal/storetest/`

**Interfaces:**
- Consumes: `pgtest.Open`, `pgtest.DSN`, `pgtest.OpenDSN`, `pgtest.SubscribeRaw`, `pgtest.ScopedAdminRaw`.
- Produces: no file under `internal/core` imports `internal/store/sqlite` or `internal/storetest`. After Task 17 these packages are server-only, so their ordinary `_test.go` files may import `pgtest`; no file is renamed.

- [ ] **Step 0: Record the task base:** `git rev-parse HEAD` (it is `<task base>` in this task's gate step).
- [ ] **Step 1: Baselines** per package (`internal/core` 89, `signingkeys` 112, `identities` 50, `rules` 37, `maintenance` 20, the rest as counted).
- [ ] **Step 2: Replace each opener.** A helper such as `openCore(t)` keeps its name and signature and opens `pgtest.Open(t)`. A test that asserted a SQLite-only behavior (a file mode, a page count, the `leases` row, `PRAGMA`) is deleted and named in the commit message; a test of the `sqlite_budget_mib` setting stays until Task 30.
- [ ] **Step 3: Run** `make test-linux CMD='go test -count=1 ./internal/core/...'`. Expected: one `ok` line per package with tests, no `[no test files]` where there were tests.
- [ ] **Step 4: Verify.** The counts; `rg -n 'store/sqlite"|storetest' internal/core` prints nothing; `make platform-check`; `make lint`.
- [ ] **Step 5:** `make check BASE=<task base>`, commit `test(core): the core's tests run on Postgres; storetest goes (#84)`, then `--only access-rule-sites-fires,agent-status-rules,provenance-gates-fire`.

### Task 23: The `internal/server`, `internal/slackbridge` and `internal/trusttest` tests move to Postgres

**Files:**
- Modify: `internal/server/testenv_test.go:99` (the package's one opener), `internal/slackbridge` (2 test files), `internal/trusttest/trusttest.go:283-311` (`SQLiteSets`, `SQLiteFixture`), `trusttest_test.go`, `internal/store/postgres` (the one test file that imports the SQLite engine)
- Modify: every caller of `trusttest.SQLiteSets` and `SQLiteFixture` (`rg -n 'SQLiteSets|SQLiteFixture' internal`)

**Interfaces:**
- Produces: `func StoreSets(t testing.TB, dsn string) []string` and `func StoreFixture(t testing.TB, dsn string) *Fixture` in `internal/trusttest` replace the two SQLite functions: the same behavior over `pgtest.OpenDSN(t, dsn, postgres.Options{})`. The SQLite functions are deleted in this commit when Step 3 leaves them no caller; otherwise in Task 24.

- [ ] **Step 0: Record the task base:** `git rev-parse HEAD` (it is `<task base>` in this task's gate step).
- [ ] **Step 1: Baselines** (`internal/server` 186, `internal/slackbridge` 43, `internal/trusttest` 4).
- [ ] **Step 2: Replace the openers** as in Task 22 Step 2.
- [ ] **Step 3: Run** `make test-linux CMD='go test -count=1 ./internal/server/ ./internal/slackbridge/ ./internal/trusttest/ ./internal/store/postgres/'`. Expected: four `ok` lines.
- [ ] **Step 4: Verify** as Task 22 Step 4 for these directories.
- [ ] **Step 5:** `make check BASE=<task base>`, commit `test(server,slackbridge,trusttest): tests run on Postgres (#84)`, then `--only wire-roundtrip-fires,error-responses-fire,spec-bounds-fire,slackbridge-overlap-row`.

### Task 24: The `internal/server/cmd` tests move to Postgres

**Files:**
- Modify: `internal/server/cmd/cmd_test.go` (25 sites), `config_test.go` (23), `admin_test.go` (9), `startup_test.go`, `stdout_test.go`, `replaced_test.go` and the rest `rg -l '"-sqlite"|sqlite\.' internal/server/cmd --glob '*_test.go'` lists; `cmd/agentmesh-server` (1 test file)

**Interfaces:**
- Produces: a package helper `storeArgs(t) []string` returning `{"-postgres", pgtest.DSN(t)}`; every test that passed `-sqlite <temp file>` only to have a database passes `storeArgs(t)...`. Tests of the `-sqlite` flag itself, of the `sqlite` and `sqlite_budget_mib` settings, of "exactly one of sqlite or postgres" and of the SQLite file-mode refusal are not touched here: Task 30 deletes or rewrites them with the code.

- [ ] **Step 0: Record the task base:** `git rev-parse HEAD` (it is `<task base>` in this task's gate step).
- [ ] **Step 1: Baseline** (127) and the list of the tests left on SQLite on purpose (in the commit message).
- [ ] **Step 2: Replace.**
- [ ] **Step 3: Run** `make test-linux CMD='go test -count=1 ./internal/server/cmd/ ./cmd/agentmesh-server/'`. Expected: two `ok` lines; the package's time is within twice the 149 s measured before.
- [ ] **Step 4: Stress** (Review Focus 5): `make test-linux CMD='go test -count=1 ./internal/...'` twice in a row. Neither log contains `too many clients` or `FAIL`. If one does, apply the `max_connections` fix of Task 9 Step 3.
- [ ] **Step 5:** `make check BASE=<task base>`, commit `test(server/cmd): tests run on Postgres (#84)`.

### Task 25: The conformance suites and their gates run on one engine

**Files:**
- Modify: `internal/dbtest/dbtest.go` (`Engines`, the `sqlite` cases of `dsn` and `openDB`, the `modernc.org/sqlite` import, the package comment), `dbtest_test.go`; `internal/conformance/store/helpers_test.go`, `internal/conformance/bus/helpers_test.go`, `internal/conformance/access/helpers_test.go` (the `sqlite` branches of `isolate`, `openStoreDSN`, `migrationsFor`); every test of the three suites that names the SQLite engine outside `ForEachEngine` (`rg -n 'sqlite\.|"sqlite"|"-sqlite"' internal/conformance`; `open_test.go` and `replicas_test.go:67` among them)
- Modify (gates): `scripts/m3-exit-counts.sh:28-39`, `scripts/m5-exit-checks.sh:118-126`, `scripts/m7-exit-checks.sh:397-416` and their headers, `scripts/m4-exit-checks.sh:8`, `scripts/check-gates.sh:51` (the `PASS TestScaffold/sqlite` requirement), `Makefile:51` (help text), `scripts/check-gates-selftest.sh` blocks 1, 7, 8, 9, 10, 11, 14, 15, 20, 21, 27, 28, 31, 32, 37 and 41, the synthetic logs those blocks feed the exit scripts, `tools/pkgsets/gates.go` (the rows of blocks 8 and 20 go)
- Delete, unless Eric answered Proposal 6 with "tests count": `internal/core/notify/polling.go`, `polling_test.go` (and the sentence of `doc.go` that names it); modify `internal/server/cmd/replaced_test.go:62` (`notify.NewMemory()`), `internal/conformance/bus/fixtures_test.go` (the `polling` option and its branch), `notifier_test.go:33` (the SQLite case)

**Interfaces:**
- Produces: `dbtest.Engines()` returns `[]Engine{{"postgres", "pgx"}}`; `ForEachEngine` and the `postgres` subtest level stay (plan ruling 14).
- Produces: the exit counts of plan ruling 14, exactly: m3 `matrix_postgres=52 search_agree=1 concurrent_send=1`; m5 `auth_postgres=12`; m7 `wake_postgres=6 maint_postgres=2 trust_postgres=4 human_postgres=2`. A log that still holds a `/sqlite` subtest is refused by each script (exit 1, `unexpected engine sqlite`), so a stale log cannot pass.
- Produces (Eric's decision 14, read as Proposal 6 says): `notify.NewPolling` and the `Polling` type are gone; the helper process of `replaced_test.go` serves with the in-memory notifier, which is enough for one process (if `TestWaitReplaced*` or the test that starts that helper fails with it, stop and report: the polling notifier then still has a use). `rg -n 'NewPolling|notify\.Polling' --glob '*.go' .` prints nothing.
- Produces: blocks 8 (`search-sqlite-prefix`) and 20 (`sqlite-lease-ignored`) are deleted, with their rows; every other listed block expects the `/postgres` subtest it already had, or the `/postgres` twin of its `/sqlite` one (`TestAuthEndToEnd/postgres/...`, `TestReplicasWake/postgres/assertion-single-use-across-replicas`, `TestSlackBridgeState/postgres/...`, `TestAgentStatusAccess/postgres`, `TestRestore/postgres/bundle-after-restore`, `TestTrustNumber/postgres`).

- [ ] **Step 0: Record the task base:** `git rev-parse HEAD` (it is `<task base>` in this task's gate step).
- [ ] **Step 1: Baselines:** the three suites' `^func Test` counts (227, 350, 8) and, from a `-v` log of today's run (`bash scripts/verify-linux.sh --tree --log "$SCRATCH/before.log" -- go test -count=1 -p 1 -v ./internal/conformance/...`), the number of `--- PASS` lines under `/postgres`.
- [ ] **Step 2: Write the failing checks:** in each exit script's selftest block, the synthetic log with only Postgres subtests must pass and one with a `/sqlite` line must be refused. Run `--only` for one of them after a throwaway commit on a scratch branch, or run the script by hand on the two logs. Expected before the change: the Postgres-only log is refused.
- [ ] **Step 3: Remove the engine** from `dbtest`, the helpers and the suites. A test that existed only for SQLite (a file permission, the application id stamp, `VACUUM`, the SQLite lease) is deleted and named in the commit message; no test that ran on both engines is deleted.
- [ ] **Step 4: Change the exit scripts, `check-gates.sh:51` and the blocks.**
- [ ] **Step 5: Verify.** `make test-server` in the background; then a `-v` log as in Step 1: the number of `--- PASS` lines under `/postgres` is not lower than the baseline, and `rg -c '/sqlite' "$SCRATCH/after.log"` is 0. `bash scripts/m3-exit-counts.sh`, `m5` and `m7` on the matching logs exit 0. `make check-gates`.
- [ ] **Step 6:** `make check BASE=<task base>`, commit `test(conformance)!: the suites and their exit counts run on Postgres only (#84)`, then `--only` with every label this task touched plus `ci-gate-negative-fires`.

### Task 26: The `internal/e2e` fixtures run on Postgres

**Files:**
- Modify: `internal/e2e/e2e_test.go` (`fixture.sqlite`, `bootstrapCA`, `startFixture`, `listeningRE`), `slack_test.go`, `trust_test.go`, `workflows_test.go`, `helper_test.go` (`humanFx.seed`), `zz_examples_test.go` (`exTarget.sqlite`), `mcponly_test.go`

**Interfaces:**
- Consumes: `pgtest.Schema() (dsn string, drop func(), err error)` (Task 9), because `TestMain` has no `testing.TB`.
- Produces: each fixture and each trust server has its own schema; the server binary and every `admin` call get the database through the environment variable `AGENTMESH_SERVER_POSTGRES` of the child process, never as an argument. The package's tests, their names and the counts of `m6-exit-checks.sh` (16 steps, 11 cells) and `m10-exit-checks.sh` (`mcponly=9`, `help=6`) do not change.

- [ ] **Step 0: Record the task base:** `git rev-parse HEAD` (it is `<task base>` in this task's gate step).
- [ ] **Step 1: Baseline** (17) and a `-v` log.
- [ ] **Step 2: Replace** `sqlite string` by `dsn string` in the four fixture types and every `"-sqlite", x` pair.
- [ ] **Step 3: Run** `bash scripts/verify-linux.sh --tree --log "$SCRATCH/e2e.log" -- go test -count=1 -v ./internal/e2e/`, then `bash scripts/m6-exit-checks.sh "$SCRATCH/e2e.log"` and `bash scripts/m10-exit-checks.sh "$SCRATCH/e2e.log"`. Expected: both exit 0.
- [ ] **Step 4:** `make check BASE=<task base>`, commit `test(e2e): the fixtures' servers run on Postgres (#84)`, then `--only replaced-exit-code-ignored,spec-examples-fire`.

### Task 27: `internal/e2ekit`, the helpers both end-to-end packages share

**Files:**
- Create: `internal/e2ekit/` (`proc.go`, `proxy.go`, `examples.go`, `workflows.go`, `human.go`, `doc.go`, `e2ekit_test.go`)
- Modify: the files of `internal/e2e` the code moves out of; `scripts/m4-exit-checks.sh` (the test-only list), `scripts/check-gates-selftest.sh` block 12

**Interfaces:**
- Produces (package `e2ekit`, test-only, client-clean: it imports `internal/respcheck`, `internal/arazzotest`, `internal/oidctest`, `internal/testkit`, kin-openapi and the standard library, and no `internal/server`, `internal/gen/spec`, `internal/auth/token` or `internal/server/cmd`):
  - `type Result struct { Code int; Stdout, Stderr string }`; `func RunBin(bin, home, dir string, args ...string) Result`; `func StartProc(t testing.TB, bin, home string, args ...string) *Proc` (today's `runBin`, `startProcBin` and `proc`).
  - `func BuildBinaries(root string, patterns map[string]string) (map[string]string, error)` (name to path; today's four `go build` calls of `runMain`).
  - `func LoadSpec(repoRoot string) (*openapi3.T, error)`: reads `api/openapi.yaml` from the tree and clears `Servers`, as `server.Spec` does for the embedded copy. `TestLoadSpecEqualsEmbedded` in `internal/e2e` (which may import `internal/server`) asserts both give the same document.
  - `func NewProxy(upstream string, check *respcheck.Checker, add func(error)) (url string, close func())`: the validating proxy.
  - `type Target struct { URL, Home string; Admin func(args ...string) Result; Human *HumanFx }`: `Admin` runs the server's `admin` command against the target's database.
  - `func ReplayExamples(t *testing.T, rows []ExampleRow, targets map[string]*Target)` and `func ExampleRows() []ExampleRow` (the table and engine of `zz_examples_test.go`; a row names its target, `image` or `seam`).
  - `func Workflows() []Workflow` (the 15 workflows with their target) and `func RunWorkflows(t *testing.T, ws []Workflow, targets map[string]*Target)`.
- This task moves code and changes no behavior: `internal/e2e` passes with the same test names and counts, all targets still its own two fixtures.

- [ ] **Step 0: Record the task base:** `git rev-parse HEAD` (it is `<task base>` in this task's gate step).
- [ ] **Step 1: Baseline** as Task 26.
- [ ] **Step 2: Move the helpers,** exporting what the list names. Write `e2ekit_test.go`: `TestExampleRowsTotal` (58 rows, each naming `image` or `seam`), `TestWorkflowsTotal` (15), `TestRunBinExitCode`.
- [ ] **Step 3: Run** the two commands of Task 26 Step 3 and `go test -count=1 ./internal/e2ekit/` (native: the package is client-clean; `go run ./tools/pkgsets native | rg e2ekit` lists it).
- [ ] **Step 4: m4 list and block 12 probe** for `internal/e2ekit`.
- [ ] **Step 5:** `make check BASE=<task base>`, commit `test(e2ekit): the end-to-end helpers move to a shared, client-clean package (#84)`. Blocks 24, 38 and 39 name files of `internal/e2e` (block 39 mutates `zz_examples_test.go`, whose table moves): fix each path by the rule of Global Constraints, then `--only deps-rule-fires,replaced-exit-code-ignored,spec-validation-fires,spec-examples-fire,m6-exit-script-fires,m10-deps-rule-fires`.

### Task 28: The black-box tests get their server from the image

Eric's decision 2: this suite is not part of `make verify` and not a pre-push check. The release preflight and a hand run are its only runs.

**Files:**
- Create: `internal/e2eimage/` (`main_test.go`, `fixture_test.go`, and the moved `sequence_test.go`, `exitcodes_test.go`, `mcponly_test.go`, `trust_test.go`, `examples_test.go`, `workflows_test.go`, `noserver_test.go`), every file with `//go:build e2eimage`
- Modify: `internal/e2e/` (the moved tests leave; `TestMain` builds only what the seam tests run), `Makefile` (`e2e-image`; the `vet-tagged` table gains a row), `release/release.sh` (one `preflight_step` line after `docker-smoke`), `release/test-release.sh:565` (`pf_names`), `docs/release.md:71,98` (the two lists of preflight checks), `tools/pkgsets/sets.go`, `main.go`, `sets_test.go` (the tagged-package table), `scripts/m6-exit-checks.sh`, `scripts/m10-exit-checks.sh` (headers: which log), `scripts/check-gates-selftest.sh` blocks 23, 24, 38, 39 and 44

**Interfaces:**
- Consumes: `e2ekit` (Task 27); `agentmesh-deploy up|down|admin|logs` (plan 2).
- Produces: `make e2e-image [RUN=regexp]`: `$(MAKE) docker-image`, `go vet -tags e2eimage ./internal/e2eimage/`, `go test -tags e2eimage -count=1 -timeout 30m -v $(if $(RUN),-run '$(RUN)') ./internal/e2eimage/`. It runs on the host and is not part of `verify`. The `vet-tagged` table gains `./internal/e2eimage/` with `e2eimage` (plan ruling 26), so `make check` and `make verify` compile the package and it cannot stop compiling unseen.
- Produces: the fixture. `TestMain` builds `agentmesh`, `agentmesh-mcponly` and `agentmesh-deploy`; runs `agentmesh-deploy up -name e2e-<pid> -port <free> -image $AGENTMESH_E2E_IMAGE -set maintenance_interval_seconds=3600` (the image defaults to `agentmesh-server:local`) with its own `AGENTMESH_CONFIG_DIR`; puts the validating proxy in front of the published port; `Target.Admin` is `agentmesh-deploy admin -name e2e-<pid> ARGS`. Each trust test starts its own deployment `e2e-<pid>-t<n>`. At exit every deployment gets `down -purge` (an exact `yes` on standard input) and the test fails if `docker compose ls` still lists one of its projects. At start it removes projects named `agentmesh-deploy-e2e-<pid>...` whose pid is not a live process (a killed run's leftovers). A skip is not a pass: with Docker unreachable `TestMain` exits 1.
- Produces: the split (plan ruling 17). In `internal/e2eimage`: `TestSection24Sequence`, `TestExitCodeTable`, `TestMCPOnly`, `TestHelpExamples`, `TestHelpPattern`, `TestClientHasNoServerCommand`, `TestClientHasNoCACommand`, `TestFirstContactEndToEnd`, `TestRotateThenList`, `TestOneShotHistoryAfterRevocation`, `TestRequestExamples` (rows whose target is `image`), `TestArazzoWorkflows` (workflows whose target is `image`). In `internal/e2e`: `TestSlackBridgeFixture`, `TestHumanSignIn`, `TestHelperHarness`, `TestReplayHelpers`, `TestLoadSpecEqualsEmbedded`, and the `seam` rows and workflows. `TestRotateThenList` moves only if its human sign-in can go through the deployment's Dex (`up -human`); otherwise it stays in `internal/e2e` and the commit message says so.
- Produces: `tools/pkgsets check` fails with `platform_violation=<package> [tag <tag>] its tests link <server-only package>` for an entry of `taggedNative = map[string]string{"internal/e2eimage": "e2eimage", "internal/deploy": "deploye2e"}`.

- [ ] **Step 0: Record the task base:** `git rev-parse HEAD` (it is `<task base>` in this task's gate step).
- [ ] **Step 1: Write the pkgsets test** `TestTaggedPackageMustBeClientClean` (a fake graph in which the tagged test binary links a server-only package: one violation; a clean one: none) and the block 44 probe (a file `internal/e2eimage/probe_platform_test.go` with the tag importing `internal/server`). Run `go test ./tools/pkgsets/`. Expected: FAIL.
- [ ] **Step 2: Implement the table** in `tools/pkgsets`.
- [ ] **Step 3: Write the fixture and move `TestClientHasNoServerCommand` first.** Run `make e2e-image RUN='^TestClientHasNoServerCommand$'`. Expected: `ok  	github.com/ericfitz/agentmesh/internal/e2eimage`, and `docker compose ls` lists no `agentmesh-deploy-e2e-` project afterwards.
- [ ] **Step 4: Move the rest** in the order of the list. Set each row's and each workflow's target in `e2ekit`: `image` unless it needs a human bearer, the Slack fake or a host-side provider, or is a selftest detector (`createTask`, `createChannel`: plan ruling 27). The `coverage` subtest of `TestRequestExamples` becomes `TestExampleRowsCoverage` in `internal/e2ekit` (every operation of `LoadSpec` has a row), which runs natively in `make test`.
- [ ] **Step 5: Verify.** `make e2e-image` (record the wall time in the commit message; report it to Eric if it is above ten minutes). The sum of example rows run by the two packages is 58 and of workflows 15 (each package's test logs its count; `TestExampleRowsTotal` pins the table). `bash scripts/m6-exit-checks.sh <e2eimage -v log>`: 16 steps, 11 cells. `bash scripts/m10-exit-checks.sh <same log>`: `mcponly=9 help=6`. `make test-linux CMD='go test -count=1 ./internal/e2e/'`: `ok`. `make platform-check`: exit 0. Kill one run with SIGKILL during `TestMCPOnly` and start another: the leftover project is gone after it.
- [ ] **Step 6: Gates.** `taggedTests` in `tools/pkgsets` (the table `make vet-tagged` reads, Task 2.1) gains `internal/e2eimage` with `e2eimage` (`make vet-tagged` passes; with the entry removed it fails naming a file of `internal/e2eimage`), and `testInputs` gains the rows of `internal/e2eimage` (it builds the client binaries and reads `api/openapi.yaml`) and `internal/e2ekit`. `make e2e-image` gets no row in either tier (Eric's decision 2). `release/release.sh` gains `preflight_step e2e-image make -C "$SRC" e2e-image` after the `docker-smoke` step; `pf_names` in `release/test-release.sh` gains `e2e-image` in the same place, and `docs/release.md` and the preflight sentence of `CLAUDE.md` name it. Run `make release-check` (it is not in `verify`): show its result. No other file under `release/` changes in this task (the lines of Proposals 1 and 2, if Eric approved them, changed in Tasks 2.4 and 7.2).
- [ ] **Step 7: Selftest blocks (plan ruling 27).** For block 24, first apply each of its two remaining mutations by hand (`internal/cli/exit.go`, `internal/procs/harness.go`) and run the four `internal/cli` tests in the Linux container: each mutation must turn its two tests red. If one does not, stop and report: that detector then exists only in the image suite, which is Eric's to weigh. Then repoint the block. Blocks 38 and 39 run `./internal/e2e/` (seam rows) and `./internal/e2ekit/` (coverage). Block 23's synthetic log names the new package. No block builds an image.
- [ ] **Step 8:** `make check BASE=<task base>`, `make e2e-image` once more on the final tree, commit `test(e2eimage): the black-box tests get their server from agentmesh-deploy and the image; the release preflight runs them (#84)`, then `--only replaced-exit-code-ignored,spec-validation-fires,spec-examples-fire,m6-exit-script-fires,platform-selection-fires`.

### Task 29: `docker-smoke` on the deploy tool's Postgres

**Files:**
- Modify: `scripts/docker-smoke.sh` (steps 2b, 4b, 4c, 5, 7, 8 and the comment at 12-13), `docs/ops/deploy.md` only where it quotes the smoke test

**Interfaces:**
- Produces: the smoke test builds the image and `agentmesh-deploy`, runs `agentmesh-deploy up -name smoke-<pid> -port <free> -image agentmesh-server:local` with its own `AGENTMESH_CONFIG_DIR`, and removes it with `down -purge` in its exit trap (also after a failure). Step 4b (the CA) is the deployment's own first start. Steps 5b, 5c and 6 call the deployment. Step 7 uses `agentmesh-deploy admin`. Step 8 reads `agentmesh-deploy logs server` and requires `(postgres, registration open`. Steps 4c (the four key backends) and 5 (`--read-only`) start their own container on the deployment's network with `--env-file <state dir>/server.env` and the `trust` volume (plan ruling 21). Step 2 still requires the exit-2 message of a server started with no database setting (the text changes in Task 30, in the same commit as the code).

- [ ] **Step 0: Record the task base:** `git rev-parse HEAD` (it is `<task base>` in this task's gate step).
- [ ] **Step 1: Rewrite the steps.** Nothing echoes the env file; `set -x` is never on.
- [ ] **Step 2: State.** At its start the script removes compose projects named `agentmesh-deploy-smoke-<pid>` whose pid is not a live process (a killed run's leftovers), as `internal/e2eimage` does for its own; two overlapping runs have different pids and ports and do not touch each other.
- [ ] **Step 3: Run** `make docker-smoke` in the background. Expected: exit 0 and the script's final OK line. Run it a second time at once (PASS). Kill a third run with SIGKILL while its server is up, then run a fourth: it passes, and `docker compose ls` lists no `agentmesh-deploy-smoke-` project afterwards.
- [ ] **Step 4:** `shellcheck scripts/docker-smoke.sh`, `make check BASE=<task base>`, commit `test(docker): the smoke test gets its database from agentmesh-deploy (#84)`.

### Task 30: SQLite leaves the server

**Files:**
- Delete: `internal/store/sqlite/`
- Modify: `internal/server/cmd/config.go:15-60,120-130` (the flag, `openStore`), `cmd.go:238-242,300-310` (`engine`, `storeNotifier`), `serve.go:139`; `internal/server/config/config.go:64,104,187,245,263-264`; `internal/core/config.go:72-77,132,180`, `budget.go:14-15`; `internal/store/store.go:9` (`EngineSQLite`), `lock.go`, `space.go`, `meta.go` (comments); `internal/bus/remote/convert.go:174`, `internal/bus/admin.go:41`; `internal/deploy/options.go:67`; `api/openapi.yaml` (2258, 3279, 3955, 4860, 4897, 4950, 4958, 4962, 4990, 5170, 5178, 5179); `Dockerfile` (`/out/data`, the `/data` copy, `VOLUME`); `deploy/config.example.json:3`; `scripts/docker-smoke.sh:63`; `scripts/check-gates-selftest.sh` blocks 23 and 33 (the `store/sqlite` probes), `scripts/m6-exit-checks.sh:27,38,82-86`, `scripts/m10-exit-checks.sh:23,114`; `go.mod`, `go.sum`
- Modify (tests): the tests Task 24 left on SQLite; `internal/e2e` and `internal/e2eimage` `listeningRE`; `tools/pkgsets/sets_test.go:403`

**Interfaces:**
- Produces: `agentmesh-server` has no `-sqlite` flag and no `sqlite` or `sqlite_budget_mib` setting (an unknown flag or setting, exit 2). A start with no `postgres` setting exits 2: `postgres is required`. The listening line says `(postgres, registration ...)`.
- Produces: `HealthStore.engine` is `enum: [postgres]`; `remote` refuses any other value; the capacity notice names `postgres_budget_mib`.
- Produces: the image holds `/agentmesh-server` and `/trust` and no `/data`.
- Produces: the m6 and m10 rules name `internal/store/(postgres|sqlstore)`; the probes import `internal/store/postgres`.

- [ ] **Step 0: Record the task base:** `git rev-parse HEAD` (it is `<task base>` in this task's gate step).
- [ ] **Step 1: Write the failing tests.** `TestSQLiteFlagIsUnknown` and `TestSQLiteSettingIsUnknown` (`internal/server/cmd`: exit 2, stderr names the flag or setting), `TestStartRequiresPostgres`, `TestEngineEnumIsPostgres` (`internal/bus/remote`: `sqlite` is refused), `TestBudgetSettingIsPostgres` (`internal/core`). Run them: FAIL.
- [ ] **Step 2: Remove** the engine package, the flag, the settings, the constant and their uses. Delete the tests that tested them, by name. `core.Budget` has one case.
- [ ] **Step 3: The spec.** Change the 12 lines; the examples use the Postgres default of `postgres_budget_mib` and a Postgres error text at 3279. `make generate`, `make spec-lint`. `git diff --stat internal/gen`: `gen.go` and `spec` only.
- [ ] **Step 4: `go mod tidy`,** then `make tidy-check` and `bash scripts/m10-exit-checks.sh --deps-only` (`modules=14`). `rg -n 'modernc' go.mod go.sum` prints nothing.
- [ ] **Step 5: The image and the recordings.** If `make cats-selftest` fails because the server's lines changed (the listening line, the refusal texts), re-record and review as in Task 5 Step 0. Edit the `Dockerfile`, then `make docker-image`, `make docker-smoke`, `make deploy-e2e`, `make e2e-image`.
- [ ] **Step 6: Verify.** `rg -n -i 'sqlite' --glob '*.go' internal cmd tools . | rg -v 'sqlstore|internal/deploy/render'` prints nothing but `api/arazzo.yaml`-derived test data. `make test-server`.
- [ ] **Step 7:** `make check BASE=<task base>`, then commit. The pre-commit hook fuzzes the changed paths with CATS (it needs `cats`, Java and Docker; several minutes): a finding is fixed or, if a rule explains it, added to `api/cats-false-positives.yaml` with its reason; never `--no-verify`. Message: `feat(server)!: remove SQLite: one engine, Postgres (#84)`. Then `--only m6-exit-script-fires,m10-deps-rule-fires,spec-examples-fire,error-responses-fire`.

### Task 31: `sqlstore` folds into `internal/store/postgres`

**Files:**
- Move: every file of `internal/store/sqlstore/` into `internal/store/postgres/` with `git mv` (package clause `postgres`); `dialect.go` is deleted, not moved
- Modify: `internal/store/postgres/postgres.go`, `lock.go`, `notify.go`, `space.go`, `migrations.go`; every importer of `sqlstore` (`internal/conformance/store` 36 files, `/bus` 1, `/access` 1, `internal/server/cmd` 1, `internal/pgtest`); `internal/core/access/sites_test.go:40-45,158-170,372,393`; `scripts/m7-exit-checks.sh` (the header's package list), `scripts/m6-exit-checks.sh`, `scripts/m10-exit-checks.sh` (the regexes lose `sqlstore`), `scripts/check-gates-selftest.sh` blocks 22 (line 586), 29 (1205-1212) and 41 (1998)

**Interfaces:**
- Produces: `postgres.Options` is flat: `Migrations []Migration`, `TxAttempts int`, `Now func() int64`, `Logger *slog.Logger`. `postgres.Migration`, `postgres.MeasuredTables`, `postgres.CreatedTables`, `postgres.CreatedColumns` are the former `sqlstore` names. `postgres.Open(ctx, dsn, opts)` and `postgres.WithSearchPath` keep their signatures.
- Produces: no `Dialect`, `Locker` or `Backoffer` type. The former dialect methods are unexported functions of the package; the lock is the advisory lock alone (the `leases`-row path and its SQL go; the table stays in `schema/0001_initial.sql`, plan ruling 22). The SQL text and its `?` placeholders do not change.
- Produces: `TestAccessRuleSites` scans `internal/store/postgres/`; the keys of `sqlAllowed` are `internal/store/postgres/<file> <function>`; a count that changes because the engine's own SQL is now in the scanned directory is set to the measured value and named in the commit message.

- [ ] **Step 0: Record the task base:** `git rev-parse HEAD` (it is `<task base>` in this task's gate step).
- [ ] **Step 1: Baselines:** `^func Test` of `internal/store/sqlstore` (10) and `internal/store/postgres` (13); `wc -l internal/store/postgres/schema/0001_initial.sql` and its `shasum -a 256`.
- [ ] **Step 2: Move and rename.** Fix the importers (`sqlstore.Options{...}` inside `postgres.Options{Store: ...}` becomes the flat literal).
- [ ] **Step 3: Remove the seam** and the SQLite-only branches. `go vet ./internal/store/...` for Linux: `GOOS=linux go vet ./internal/store/...`.
- [ ] **Step 4: The gates:** `sites_test.go`, the three blocks, the regexes.
- [ ] **Step 5: Verify.** The schema file's checksum is unchanged. The package has 23 tests minus those named as deleted with the seam. `make test-server` in the background (the Store suite is the arbiter). `bash scripts/m7-exit-checks.sh --deps-only`: `deps_ok=1`. `make anchors-check`: `check-gates-selftest: anchors OK (<n> checked)`. `rg -n 'sqlstore' --glob '!docs/**' .` prints nothing. `make e2e-image` (the server changed; it is in no gate): show its result.
- [ ] **Step 6: File the follow-up issue** for the unused `leases` table (`gh issue create`, one paragraph, no private detail).
- [ ] **Step 7:** `make check BASE=<task base>`, commit `refactor(store)!: sqlstore folds into internal/store/postgres; the dialect seam goes (#84)`, then `--only m7-deps-rule-fires,access-rule-sites-fires,trust-gates-fire,notify-append-removed,advisory-lock-ignored`.

### Task 32: The documents for one engine

**Files:**
- Modify: `CLAUDE.md` (Commands: build, tests, the done gate, run the server, host commands, the exit scripts' counts, CATS, `check-gates`; Design: the Store paragraph, schema version 1, `Store.Locks`, the m6, m7 and m10 rules, `internal/client`, the e2e paragraph), `README.md:13,76`, `docs/ops/README.md`, `docs/ops/deploy.md` (sections 1, 2, 4 and 6), `docs/ops/configuration.md` (Precedence, The JSON file, Settings, Retention and the budget backstop), `docs/ops/backup.md` (the SQLite section and the restore step), `docs/ops/admin-bootstrap.md` and `docs/ops/signing-keys.md` (every `-sqlite` example), `docs/ops/health.md`, `docs/ops/upgrade.md`, `docs/ops/slack-bridge.md:92`, `docs/cats.md:30,151`, `docs/security/threat-model-server.md:61,380`, `docs/adr/0030-network-only-server-and-separate-engines.md` (status line: plan 3 built), `docs/adr/README.md` (the rows of ADRs 0004, 0010, 0015, 0018, 0019, 0020 and 0029 gain "amended by 0030"), `docs/adr/0020-local-ci.md` (its addendum bullets: what moved to Linux)

- [ ] **Step 0: Record the task base:** `git rev-parse HEAD` (it is `<task base>` in this task's gate step).
- [ ] **Step 1: Correct each file** against the code of this commit. An `admin` example that named `-sqlite` uses `agentmesh-deploy admin` for a local deployment and `-postgres` (or the environment variable) for a production one; no example holds a real DSN, host or password. Threat 24 of the threat model (the SQLite file mode) is marked removed with the ADR's number, in plain words.
- [ ] **Step 2: Check.** `git ls-files -z -- ':!docs/adr' ':!docs/superpowers' ':!release' ':!install.sh' ':!install.ps1' | xargs -0 rg -l -i 'sqlite'` lists only `api/arazzo.yaml`, `docs/cats.md` (the CATS plugin's own results database), `docs/tui.md` and `internal/deploy/render.go` with its test (Dex's storage), and this plan's own gate text if any. The same command for `local mode|local profile|Docker-free|no-Docker` lists nothing.
- [ ] **Step 3: Private-detail check** of the changed documents.
- [ ] **Step 4:** `make check BASE=<task base>`, commit `docs: one engine and no local mode (ADR 0030 plan 3) (#84)`.

### Task 33: Part 3's done gate and push

- [ ] **Step 1:** `make verify` on the final commit, in the background: it selects from Part 3's diff against `origin/main`. Expected last line: `verify: OK`. Part 3 changes the engine, `go.mod` and the `Dockerfile`, so every step must run: a line `skipped: not applicable` here is a table bug, and a run in which the Postgres suites or `deploy-e2e` skipped is not a pass.
- [ ] **Step 2:** `make pre-push-checks` in the background: `windows-test` (the Windows VM), `verify-linux` and `gates-selftest` (Docker). Show the three results.
- [ ] **Step 3:** `make e2e-image`, `make docker-smoke` and `make release-check` once more on the final commit (none is in `verify`; Part 3 changed what each tests), and `make cats-selftest` if `git diff --name-only origin/main HEAD` lists a CATS path (`scripts/cats-*`, `scripts/testdata/cats-*`, `tools/catscheck`, `api/cats-false-positives.yaml`). Show the results.
- [ ] **Step 4: Report** to Eric: the commits, the measured times of `make verify`, `make e2e-image` and the gate selftest, the state of Proposals 1 and 2 (without Proposal 1 the release preflight's `verify` step does not run everything), the tests deleted (from the commit messages), and that issue #98 is unblocked (the selftest, the CATS target and `test-race` no longer build server code natively on a Mac). Do not close #84: plan 4 remains.
- [ ] **Step 5: Push** (Touch ID).

## Left for the later plans

- Plan 4: `agentmesh-deploy` in `release/build-archive.sh`, `BIN_NAMES`, the installers and `publish-image.yml`; the default image constant must equal `IMAGE_REPOSITORY`; the local deployment guide and the rewrite of `docs/install.md`'s flow; `release/notes-v2.0.0.md` lines 3, 9, 11 and 40, the three `release/*.tmpl` descriptions and the comments of `install.sh` and `install.ps1` that say "no local mode" or name SQLite; whether a small black-box suite runs the client binaries in the Windows VM against the image on the Mac.
- Whatever Eric did not approve of "Proposals for Eric". Proposal 1 is release-blocking: until the preflight calls `make verify FULL=1`, its `verify` step refuses (the tag is on `origin/main`) or runs a selection (the tag is ahead of it). Proposal 5 (selection inside `windows-test`) belongs with plan 4's windows-test work in any case.
- Issue #98 (the `_windows.go` and `_darwin.go` code of the server packages) is unblocked by Tasks 5, 6 and 7.1 for the packages that are server-only today, and for the 25 more after Task 17.
- Plan 4 or #98: the `tagged-tests` step of `release.sh`'s preflight runs `./internal/server/cmd/` natively on the release Mac; after Task 24 that package's tests need Postgres there (testcontainers or the variable), and decision 13 says a server package is not tested natively on a Mac.
- Whether the black-box suite should also run somewhere routine (plan ruling 27 and the report of this revision): after Task 28 only the release preflight and a hand run drive the three client binaries against the image.
- The unused `leases` table of the Postgres schema (the issue Task 31 files).
- Issue #86 (the Oracle engine) gets its own ADR; `dbtest.Engines()` and the `postgres` subtest level are where its second engine plugs in.
- The machine-local Docker stack under `.local/docker` (not tracked) predates all of this: replace it with `agentmesh-deploy up`.
