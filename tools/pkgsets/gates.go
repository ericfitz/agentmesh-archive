package main

import (
	"slices"
	"sort"
)

// gate is one row of the applicability table: what a gate step, or a set of paths that no step tests, covers.
// gates is the only place that says so (ADR 0030, Eric's decisions of 2026-12-04 for plan 3; plan rulings 31 to 33).
type gate struct {
	Name   string   // the step (make check, make verify) or the none row's label
	Tier   string   // "commit", "push", "block" (a block of check-gates-selftest.sh) or "none"
	Run    string   // the command of a step; "tests" and "suites" are the driver's own, "go vet" and "golangci-lint run" get their package lists from it
	Paths  []string // globs over repository paths; "**" crosses directories
	Pkgs   []string // import path patterns matched against the affected set ("..." as in go list); the prefix "code:" matches only a package affected by its code
	AnyGo  bool     // applies when any package is affected by code (the tests row: by code or inputs, and no suite)
	Always string   // the reason a precondition runs on every change (hooks-check only)
	Why    string   // Tier "none": what tests these paths instead
	Make   []string // Makefile targets (or `target|text`: the recipe lines of target containing text) the row also depends on, besides the target of a `make X` Run
}

// gates is in run order: a verify run prints the rows of both tiers in this order, a check run the commit rows.
// Each row was written from the Makefile target or script it names; where the code reads more or less than the
// plan's table, the code won (the Task 2.2 commit message lists those rows).
//
// Three conventions: a Run of `make X` is also selected when the Makefile rule of X (or a rule it needs through a
// prerequisite or `$(MAKE) Y`) differs; the build rows name the main package of their binary, which is affected
// exactly when something the binary links changed; and Paths of a row never name a file that does not exist yet
// (TestRowsCoverTrackedPaths), so a task that adds a script adds it to its row in the same commit.
var gates = []gate{
	{Name: "hooks-check", Tier: "push", Run: "make hooks-check",
		Always: "it is what makes the push gate enforceable: it tests the clone's core.hooksPath, not code"},
	{Name: "build", Tier: "commit", Run: "make build", Pkgs: []string{module}},
	{Name: "build-mcponly", Tier: "commit", Run: "make build-mcponly", Pkgs: []string{module + "/cmd/agentmesh-mcponly"}},
	{Name: "build-deploy", Tier: "commit", Run: "make build-deploy", Pkgs: []string{module + "/cmd/agentmesh-deploy"}},
	{Name: "build-server", Tier: "commit", Run: "make build-server", Pkgs: []string{module + "/cmd/agentmesh-server"}},
	{Name: "build-all", Tier: "commit", Run: "make build-all", AnyGo: true},
	{Name: "vet-tagged", Tier: "commit", Run: "bash scripts/vet-tagged.sh", Make: []string{"vet-tagged"}, Paths: []string{"scripts/vet-tagged.sh"},
		Pkgs: []string{"code:" + module + "/internal/deploy", "code:" + module + "/internal/e2eimage", "code:" + module + "/internal/server/cmd"}},
	{Name: "fmt-check", Tier: "commit", Run: "make fmt-check", Paths: []string{"**/*.go"}},
	{Name: "vet", Tier: "commit", Run: "go vet", Make: []string{"vet"}, AnyGo: true},
	{Name: "lint", Tier: "commit", Run: "golangci-lint run", Make: []string{"lint"}, AnyGo: true},
	{Name: "tidy-check", Tier: "commit", Run: "make tidy-check", Paths: []string{"go.mod", "go.sum", "**/*.go"}},
	{Name: "generate-check", Tier: "commit", Run: "make generate-check",
		Paths: []string{"api/**", "internal/gen/**", "go.mod", "go.sum"}},
	{Name: "m10", Tier: "commit", Run: "bash scripts/m10-exit-checks.sh --deps-only", Make: []string{"verify|m10-exit-checks.sh"}, AnyGo: true, Paths: []string{"scripts/m10-exit-checks.sh"}},
	{Name: "m11", Tier: "commit", Run: "bash scripts/m11-exit-checks.sh --deps-only", Make: []string{"verify|m11-exit-checks.sh"}, AnyGo: true, Paths: []string{"scripts/m11-exit-checks.sh"}},
	{Name: "m5", Tier: "commit", Run: "bash scripts/m5-exit-checks.sh --deps-only", Make: []string{"verify|m5-exit-checks.sh"}, AnyGo: true, Paths: []string{"scripts/m5-exit-checks.sh"}},
	{Name: "m6", Tier: "commit", Run: "bash scripts/m6-exit-checks.sh --deps-only", Make: []string{"verify|m6-exit-checks.sh"}, AnyGo: true, Paths: []string{"scripts/m6-exit-checks.sh"}},
	{Name: "m4", Tier: "commit", Run: "bash scripts/m4-exit-checks.sh --deps-only", Make: []string{"verify|m4-exit-checks.sh"}, AnyGo: true, Paths: []string{"scripts/m4-exit-checks.sh"}},
	{Name: "m7", Tier: "commit", Run: "bash scripts/m7-exit-checks.sh --deps-only", Make: []string{"verify|m7-exit-checks.sh"}, AnyGo: true, Paths: []string{"scripts/m7-exit-checks.sh"}},
	{Name: "m8", Tier: "commit", Run: "bash scripts/m8-exit-checks.sh --deps-only", Make: []string{"verify|m8-exit-checks.sh"}, AnyGo: true, Paths: []string{"scripts/m8-exit-checks.sh"}},
	// Pkgs gains a `code:` entry per taggedNative package (init below): such a package builds only with its tag, so no
	// plain Go change selects the row, and the row is the guard of its tagged test binary. m4, m6 and m11 are not
	// extended: they walk `go list -deps` of the binaries (without tests), which a package of test files never joins.
	{Name: "platform-check", Tier: "commit", Run: "make platform-check", AnyGo: true,
		Paths: []string{"tools/pkgsets/**", "scripts/pre-push.sh"}},
	// The selftest script, and (added by init below) every path a block row declares: a block mutates those files, and
	// anchors-check proves each anchor text is still there exactly once. Makefile is not added: Make names its recipe.
	{Name: "anchors-check", Tier: "commit", Run: "make anchors-check", Make: []string{"test"}, Paths: []string{"scripts/check-gates-selftest.sh"}},
	{Name: "spec-lint", Tier: "commit", Run: "make spec-lint", Paths: []string{"api/openapi.yaml", "api/vacuum-ruleset.yaml"}},
	{Name: "gate-selftest", Tier: "commit", Run: "make gate-selftest", Paths: []string{
		"tools/pkgsets/**", "scripts/gate.sh", "scripts/gate-selftest.sh", "scripts/testdata/gate/**", "scripts/vet-tagged.sh", "scripts/lib/devstate.sh"}},
	{Name: "tests", Tier: "commit", Run: "tests", Make: []string{"test", "test-server", "test-linux"}, AnyGo: true},
	{Name: "suites", Tier: "push", Run: "suites", Make: []string{"test-conformance", "test-server"}, Pkgs: []string{suitePkgs}},
	{Name: "check-gates", Tier: "push", Run: "make check-gates", Pkgs: []string{suitePkgs}, Paths: []string{
		"scripts/check-gates.sh", "internal/dbtest/**", "internal/gen/**", "api/openapi.yaml", "api/oapi-codegen.yaml",
		"api/oapi-codegen-spec.yaml", "go.mod", "go.sum", "scripts/verify-linux.sh", "scripts/lib/devstate.sh"}},
	// The main package of a binary is affected exactly when a package the binary links is, so these entries say "a
	// package `.`, ./cmd/agentmesh-deploy or ./cmd/agentmesh-server links": the test builds and runs the root binary
	// (e2e_real_test.go) and the image holds the server. Only code counts, not internal/deploy's Binaries input.
	{Name: "deploy-e2e", Tier: "push", Run: "make deploy-e2e",
		Pkgs:  []string{"code:" + module, "code:" + module + "/internal/deploy", "code:" + module + "/cmd/agentmesh-deploy", "code:" + module + "/cmd/agentmesh-server"},
		Paths: []string{"Dockerfile", ".dockerignore", "deploy/**"}},
	{Name: "pen-check", Tier: "push", Run: "make pen-check", Paths: []string{"internal/pki/eku.go", "scripts/pen-gate.sh"}},
	{Name: "vet-cross", Tier: "push", Run: "make vet-cross", AnyGo: true, Paths: []string{"scripts/vet-tags.sh"}},
	{Name: "pre-push-selftest", Tier: "push", Run: "make pre-push-selftest", Paths: []string{
		"scripts/pre-push.sh", "scripts/pre-push-selftest.sh", "scripts/testdata/pre-push/**", "scripts/lib/devstate.sh", ".githooks/pre-push"}},
	// scripts/lib/snapshot.sh is sourced by check-gates-selftest.sh, so it joins the rows of both selftests of that script
	// (and the anchors-check row above).
	{Name: "check-gates-signal-selftest", Tier: "push", Run: "make check-gates-signal-selftest",
		Paths: []string{"scripts/check-gates-selftest.sh", "scripts/check-gates-signal-selftest.sh", "scripts/lib/snapshot.sh"}},
	{Name: "check-gates-anchors-selftest", Tier: "push", Run: "make check-gates-anchors-selftest", Paths: []string{
		"scripts/check-gates-selftest.sh", "scripts/check-gates-anchors-selftest.sh", "scripts/lib/snapshot.sh", "internal/core/access/decide.go", "api/arazzo.yaml",
		"api/openapi.yaml", "internal/arazzotest/testdata/refuse-operation-path.arazzo.yaml"}},
	{Name: "verify-linux-selftest", Tier: "push", Run: "make verify-linux-selftest", Paths: []string{
		"scripts/verify-linux.sh", "scripts/verify-linux-selftest.sh", "scripts/testdata/verify-linux/**", "scripts/lib/devstate.sh"}},
	{Name: "windows-test-selftest", Tier: "push", Run: "make windows-test-selftest", Paths: []string{
		"scripts/windows-test.sh", "scripts/windows-test/**", "scripts/windows-test-selftest.sh", "scripts/testdata/windows-test/**", "scripts/lib/devstate.sh"}},
	// The CATS harness and hook selftests (Eric's Proposal 4 of plan 3: they run only when a CATS path changed). They need Docker,
	// not Java; block 40 of check-gates-selftest runs them again under mutation.
	{Name: "cats-selftest", Tier: "push", Run: "make cats-selftest", Paths: []string{
		".githooks/pre-commit", "scripts/cats-harness.sh", "scripts/cats-harness-selftest.sh", "scripts/cats-precommit.sh",
		"scripts/cats-precommit-selftest.sh", "scripts/testdata/cats-fake/**", "scripts/testdata/cats-harness/**",
		"tools/catscheck/**", "api/cats-false-positives.yaml", "scripts/lib/devstate.sh",
		"Dockerfile", "internal/dbtest/dbtest.go"}}, // the last two are what the images-pinned case reads

	// The blocks of scripts/check-gates-selftest.sh, in dispatch order (Task 7.2; Eric's decisions 12 and 13, plan ruling 34).
	// Paths of a block row hold (a) every existing file the block mutates, deletes or appends a probe line to, (b) the gate
	// or exit script it runs, and (c) the directory of the test that must detect the mutation (a package's own files as
	// `dir/*.go`, a suite as `dir/**`). A probe file the block creates is not a path: it does not exist. Rows are matched by
	// path only; scripts/check-gates-selftest.sh itself selects blocks by comparing block functions (plan.go).
	{Name: "skip-in-wiring", Tier: "block", Paths: []string{"internal/dbtest/**", "scripts/check-gates.sh", "Makefile"}},
	{Name: "gen-hand-edited", Tier: "block", Paths: []string{"internal/gen/gen.go", "scripts/check-gates.sh", "Makefile", "api/openapi.yaml", "api/oapi-codegen.yaml", "api/oapi-codegen-spec.yaml"}},
	{Name: "gen-stray-file", Tier: "block", Paths: []string{"internal/gen/**", "Makefile", "api/openapi.yaml", "api/oapi-codegen.yaml", "api/oapi-codegen-spec.yaml"}},
	{Name: "gen-spec-hand-edited", Tier: "block", Paths: []string{"internal/gen/spec/spec.go", "scripts/check-gates.sh", "Makefile", "api/openapi.yaml", "api/oapi-codegen.yaml", "api/oapi-codegen-spec.yaml"}},
	{Name: "ci-gate-negative-fires", Tier: "block", Paths: []string{"scripts/ci-gate-negative.sh", "internal/dbtest/**", "Makefile", "scripts/gate.sh", "tools/pkgsets/**"}},
	{Name: "ci-sim-fails-and-cleans-up", Tier: "block", Paths: []string{"scripts/ci-sim.sh", "Makefile", "scripts/gate.sh", "tools/pkgsets/**"}},
	{Name: "search-postgres-phrase", Tier: "block", Paths: []string{"internal/store/postgres/postgres.go", confStore}},
	{Name: "acl-check-removed", Tier: "block", Paths: []string{"internal/core/delivery/receive.go", confBus}},
	{Name: "pending-batch-wakes", Tier: "block", Paths: []string{"internal/core/delivery/peek.go", confBus}},
	{Name: "inproc-crosses-the-wire", Tier: "block", Paths: []string{"internal/bus/remote/messages.go", confBus}},
	{Name: "deps-rule-fires", Tier: "block", Paths: []string{"scripts/m4-exit-checks.sh"}},
	{Name: "transport-check-fires", Tier: "block", Paths: []string{"scripts/check-gates.sh", "Makefile", confBus}},
	{Name: "bearer-signature-ignored", Tier: "block", Paths: []string{"internal/auth/token/issuer.go", confBus}},
	{Name: "admin-flag-ignored", Tier: "block", Paths: []string{"internal/core/access/decide.go", confBus}},
	{Name: "m5-deps-rule-fires", Tier: "block", Paths: []string{"scripts/m5-exit-checks.sh", "scripts/m3-exit-counts.sh"}},
	{Name: "m7-deps-rule-fires", Tier: "block", Paths: []string{"scripts/m7-exit-checks.sh"}},
	{Name: "notify-append-removed", Tier: "block", Paths: []string{"internal/store/postgres/notify.go", confBus}},
	{Name: "advisory-lock-ignored", Tier: "block", Paths: []string{"internal/store/postgres/lock.go", confBus}},
	{Name: "assertion-replay-ignored", Tier: "block", Paths: []string{"internal/server/auth_handlers.go", confBus}},
	{Name: "m6-exit-script-fires", Tier: "block", Paths: []string{"scripts/m6-exit-checks.sh", "internal/cli/skills/using-agentmesh/SKILL.md"}},
	{Name: "replaced-exit-code-ignored", Tier: "block", Paths: []string{"internal/cli/exit.go",
		"internal/procs/harness.go", "internal/cli/wait_linux_test.go", "internal/cli/watch_linux_test.go"}},
	{Name: "m8-exit-script-fires", Tier: "block", Paths: []string{"scripts/m8-exit-checks.sh", "internal/tui/**", "internal/cli/tui.go", "internal/cli/tui*_test.go"}},
	{Name: "tui-hint-mutation", Tier: "block", Paths: []string{"internal/tui/**"}},
	{Name: "slackbridge-overlap-row", Tier: "block", Paths: []string{"internal/slackbridge/outbound.go", confBus}},
	{Name: "slackbridge-catchup-before-drain", Tier: "block", Paths: []string{"internal/slackbridge/runner.go", confBus}},
	{Name: "access-rule-sites-fires", Tier: "block", Paths: []string{"internal/cli/stophook.go", "internal/core/channels/channels.go",
		"internal/store/postgres/acl.go", "internal/store/postgres/identities.go", "internal/core/access/*.go"}},
	{Name: "postgres-budget-physical-measure", Tier: "block", Paths: []string{"internal/store/postgres/space.go", confBus}},
	{Name: "eviction-message-floor-removed", Tier: "block", Paths: []string{"internal/core/budget.go", confBus}},
	{Name: "agent-status-rules-fire", Tier: "block", Paths: []string{"internal/core/statuses/statuses.go", "internal/core/access/*.go", confBus}},
	{Name: "m10-deps-rule-fires", Tier: "block", Paths: []string{"scripts/m10-exit-checks.sh"}},
	{Name: "wire-roundtrip-fires", Tier: "block", Paths: []string{"internal/bus/sessions.go", "internal/gen/gen.go", "internal/server/convert.go",
		"internal/server/*.go", "internal/mcpserver/coverage_test.go"}},
	{Name: "tool-coverage-fires", Tier: "block", Paths: []string{"internal/bus/sessions.go", "internal/mcpserver/*.go"}},
	{Name: "error-responses-fire", Tier: "block", Paths: []string{"api/openapi.yaml", "api/oapi-codegen.yaml", "api/oapi-codegen-spec.yaml",
		"internal/core/messaging/send.go", "internal/core/*.go", "internal/server/*.go", confBus}},
	{Name: "spec-bounds-fire", Tier: "block", Paths: []string{"api/openapi.yaml", "api/oapi-codegen.yaml", "api/oapi-codegen-spec.yaml",
		"internal/core/config.go", "internal/core/rules/status.go", "internal/core/rules/tags.go", "internal/server/*.go", confBus}},
	{Name: "spec-validation-fires", Tier: "block", Paths: []string{"api/openapi.yaml", "api/arazzo.yaml", "api/vacuum-ruleset.yaml",
		"api/oapi-codegen.yaml", "api/oapi-codegen-spec.yaml", "internal/arazzotest/**", "internal/server/server.go", "internal/server/cmd/serve.go",
		"internal/gen/*.go", "internal/server/*.go", "internal/e2e/*.go", "internal/e2ekit/*.go", "scripts/m4-exit-checks.sh", "Makefile"}},
	{Name: "spec-examples-fire", Tier: "block", Paths: []string{"api/openapi.yaml", "api/oapi-codegen.yaml", "api/oapi-codegen-spec.yaml",
		"api/vacuum-ruleset.yaml", "internal/gen/**", "internal/e2e/*.go", "internal/e2ekit/*.go", "Makefile"}},
	{Name: "cats-gates-fire", Tier: "block", Paths: []string{"tools/catscheck/**", "internal/respcheck/**", ".githooks/pre-commit",
		"scripts/cats-harness.sh", "scripts/cats-harness-selftest.sh", "scripts/cats-precommit.sh", "scripts/cats-precommit-selftest.sh",
		"scripts/testdata/cats-fake/**", "scripts/testdata/cats-harness/**", "api/cats-false-positives.yaml", "scripts/lib/devstate.sh",
		"Dockerfile", "internal/dbtest/dbtest.go"}},
	{Name: "trust-gates-fire", Tier: "block", Paths: []string{"scripts/m4-exit-checks.sh", "scripts/m7-exit-checks.sh", "scripts/pen-gate.sh",
		"scripts/pen-gate-selftest.sh", "internal/pki/**", "internal/core/signingkeys/*.go", "internal/core/trust.go", "internal/store/postgres/trust.go",
		"internal/trust/*.go", "internal/profile/*.go", confBus, confStore}},
	{Name: "provenance-gates-fire", Tier: "block", Paths: []string{"scripts/m7-exit-checks.sh", "internal/provenance/**", "internal/client/*.go",
		"internal/core/access/*.go", "internal/core/append.go", "internal/core/*.go"}},
	{Name: "m11-deps-rule-fires", Tier: "block", Paths: []string{"scripts/m11-exit-checks.sh"}},
	{Name: "platform-selection-fires", Tier: "block", Paths: []string{"tools/pkgsets/*.go", "Makefile", "scripts/check-gates.sh",
		"scripts/verify-linux.sh", "scripts/verify-linux-selftest.sh", "scripts/testdata/verify-linux/**"}},

	// Paths no step of either tier tests (plan ruling 32): what tests them instead is in Why.
	{Name: "none-docs", Tier: "none", Paths: []string{"docs/**", "*.md"},
		Why: "documents; docs/ops/** and deploy/** are also test inputs of internal/server/config, which selects that package"},
	{Name: "none-repository-files", Tier: "none", Paths: []string{"LICENSE", ".gitignore", ".gitattributes"},
		Why: "no code reads them"},
	{Name: "none-release", Tier: "none", Paths: []string{"release/**", "install.sh", "install.ps1", ".github/**"},
		Why: "the release preflight's release-check, release-lint and release-install-check"},
	{Name: "none-docker-smoke", Tier: "none", Paths: []string{"scripts/docker-smoke.sh"}, Why: "the release preflight"},
	{Name: "none-m9-exit-checks", Tier: "none", Paths: []string{"scripts/m9-exit-checks.sh"}, Why: "the release preflight"},
	{Name: "none-ci-scripts", Tier: "none", Paths: []string{"scripts/ci-sim.sh", "scripts/ci-gate-negative.sh"},
		Why: "selftest blocks 5 and 6, or a hand run"},
	{Name: "none-pen-selftest", Tier: "none", Paths: []string{"scripts/pen-gate-selftest.sh"},
		Why: "selftest block 41, or make pen-selftest by hand"},
}

// suitePkgs is the pattern of the conformance suites.
const suitePkgs = module + "/internal/conformance/..."

// The suite directories a block row names as its detector.
const (
	confBus   = "internal/conformance/bus/**"
	confStore = "internal/conformance/store/**"
)

// init adds every path a block row declares to the anchors-check row (Makefile excepted: its Make entry is narrower).
func init() {
	for i := range gates {
		if gates[i].Name == "platform-check" {
			for dir := range taggedNative {
				gates[i].Pkgs = append(gates[i].Pkgs, "code:"+module+"/"+dir)
			}
			sort.Strings(gates[i].Pkgs)
		}
		if gates[i].Name != "anchors-check" {
			continue
		}
		for _, g := range gates {
			if g.Tier != "block" {
				continue
			}
			for _, p := range g.Paths {
				if p != "Makefile" && !slices.Contains(gates[i].Paths, p) {
					gates[i].Paths = append(gates[i].Paths, p)
				}
			}
		}
	}
}
