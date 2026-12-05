#!/usr/bin/env bash
# gate-selftest.sh [--record] [CASE...]: test scripts/gate.sh (check, verify and tests modes) and scripts/vet-tagged.sh (make gate-selftest).
# Each case builds a throwaway git repository with a fake origin/main, puts a fake make, go, golangci-lint
# and docker first on PATH (each records its arguments in a calls file; the fake `go run ./tools/pkgsets
# plan` answers from the case's recorded plan and records the paths it was given on standard input), runs
# scripts/gate.sh there (the fake scripts/verify-linux.sh runs the inner `gate.sh tests` of the push tier for
# real, under the same fakes) and compares the exit code, the output, the calls and, for a case with a
# post_<case> function, that function's extra lines with scripts/testdata/gate/<case>.txt. Nothing real is called: no Docker, no build; the one real call is a `go run ./tools/pkgsets plan` at the start that lists the step names.
# Prints `cases: N passed: N failed: N`; exit 1 on a failure, 2 on a usage error.
# --record writes the expected files from the run instead of comparing (read the diff before committing).
# State (Definition of Done D): everything lives in one temporary directory that an exit trap removes; a
# second run is a first run; a killed run leaves that directory (gate-selftest.XXXXXX under TMPDIR).
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)
EXPECT="$ROOT/scripts/testdata/gate"
RECORD=0
if [ "${1:-}" = --record ]; then
	RECORD=1
	shift
fi

W=$(mktemp -d "${TMPDIR:-/tmp}/gate-selftest.XXXXXX")
W=$(cd "$W" && pwd -P)
trap 'rm -rf "$W"' EXIT
FAKEBIN="$W/bin"
mkdir -p "$FAKEBIN" "$EXPECT"

PKG=github.com/ericfitz/agentmesh

# ---- the fakes

cat >"$FAKEBIN/go" <<'EOF'
#!/usr/bin/env bash
set -u
rec() { printf '%s\n' "$*" >>"$CALLS"; }
case "${1:-}" in
run)
	if [ "${3:-}" = tagged ]; then
		rec "go $*"
		cat "$FAKE_TAGGED"
		exit 0
	fi
	out=()
	prev=
	mk=
	for a in "$@"; do
		if [ "$prev" = -old-makefile ]; then
			mk=$a
			out+=("<old-makefile>")
		else
			out+=("$a")
		fi
		prev=$a
	done
	rec "go ${out[*]}"
	rec "  stdin: $(tr '\n' ' ' | sed 's/ $//')"
	[ -z "$mk" ] || rec "  old Makefile: $(tr '\n' '|' <"$mk")"
	[ -z "${FAKE_PLAN_ERR:-}" ] || echo "$FAKE_PLAN_ERR" >&2
	cat "$FAKE_PLAN"
	exit "${FAKE_PLAN_EXIT:-0}"
	;;
env) echo "${FAKE_GOHOSTOS:-darwin}" ;;
list)
	[ -z "${FAKE_GOLIST_FAIL:-}" ] || { echo "go list: boom" >&2; exit 1; }
	for a in "$@"; do
		case "$a" in
		github.com/*) if grep -Fxq "$a" "$FAKE_TESTPKGS"; then echo "$a"; fi ;;
		esac
	done
	;;
test)
	rec "${AGENTMESH_BUS_TRANSPORT:+AGENTMESH_BUS_TRANSPORT=$AGENTMESH_BUS_TRANSPORT }${GOOS:+GOOS=$GOOS }go $*"
	for a in "$@"; do
		case "$a" in
		github.com/*)
			if [ "${FAKE_GOTEST_MODE:-}" = notests ]; then printf '?   \t%s\t[no test files]\n' "$a"; else printf 'ok  \t%s\t0.01s\n' "$a"; fi
			;;
		esac
	done
	exit "${FAKE_GOTEST_EXIT:-0}"
	;;
*)
	rec "${GOOS:+GOOS=$GOOS }go $*"
	exit 0
	;;
esac
EOF
cat >"$FAKEBIN/golangci-lint" <<'EOF'
#!/usr/bin/env bash
printf '%s\n' "${GOOS:+GOOS=$GOOS }golangci-lint $*" >>"$CALLS"
if [ -n "${FAKE_LINT_LINES:-}" ]; then
	i=1
	while [ "$i" -le "$FAKE_LINT_LINES" ]; do echo "lint finding $i"; i=$((i + 1)); done
fi
exit "${FAKE_LINT_EXIT:-0}"
EOF
cat >"$FAKEBIN/make" <<'EOF'
#!/usr/bin/env bash
printf 'make %s\n' "$*" >>"$CALLS"
if [ "${1:-}" = deploy-e2e ] && [ -n "${FAKE_DEPLOY_OUT:-}" ]; then echo "$FAKE_DEPLOY_OUT"; fi
exit 0
EOF
cat >"$FAKEBIN/docker" <<'EOF'
#!/usr/bin/env bash
printf 'docker %s\n' "$*" >>"$CALLS"
exit 0
EOF
chmod +x "$FAKEBIN"/*

# ---- the plan the fake `go run ./tools/pkgsets plan` answers

# The commit-tier step names, in table order: the real plan of a documents-only change skips every one.
STEPNAMES=$(printf 'docs/x.md\n' | (cd "$ROOT" && go run ./tools/pkgsets plan -gate check) | awk -F'\t' '/^skip /{ sub(/^skip /, "", $1); print $1 }')
[ -n "$STEPNAMES" ] || { echo "gate-selftest: could not list the commit steps (go run ./tools/pkgsets plan)" >&2; exit 2; }
# The push gate's step names: the commit rows and the push rows, in table order.
VSTEPNAMES=$(printf 'docs/x.md\n' | (cd "$ROOT" && go run ./tools/pkgsets plan -gate verify) | awk -F'\t' '/^(run|skip) /{ sub(/^(run|skip) /, "", $1); print $1 }')
[ -n "$VSTEPNAMES" ] || { echo "gate-selftest: could not list the push steps (go run ./tools/pkgsets plan -gate verify)" >&2; exit 2; }

runof() {
	case "$1" in
	tests) echo tests ;;
	suites) echo suites ;;
	vet) echo "go vet" ;;
	lint) echo "golangci-lint run" ;;
	vet-tagged) echo "bash scripts/vet-tagged.sh" ;;
	m4 | m5 | m6 | m7 | m8 | m10 | m11) echo "bash scripts/$1-exit-checks.sh --deps-only" ;;
	*) echo "make $1" ;;
	esac
}

# mkplan FILE SELECTED...: a run line for each selected step, a skip line for every other (the steps of
# $PLAN_NAMES when set, else the commit gate's); vplan is the push gate's.
mkplan() {
	local f=$1 s x sel
	shift
	: >"$f"
	for s in ${PLAN_NAMES:-$STEPNAMES}; do
		sel=0
		for x in "$@"; do [ "$x" = "$s" ] && sel=1; done
		if [ "$sel" = 1 ]; then
			printf 'run %s\t%s\n' "$s" "$(runof "$s")" >>"$f"
		else
			printf 'skip %s\tnot applicable\n' "$s" >>"$f"
		fi
	done
}

vplan() { PLAN_NAMES="$VSTEPNAMES" mkplan "$@"; }

# ---- the throwaway repository

mkrepo() { # DIR
	local d=$1
	mkdir -p "$d"
	(
		cd "$d"
		git init -q -b main
		git config user.email t@example.com
		git config user.name t
		git config commit.gpgsign false
		mkdir -p scripts/lib docs internal/client internal/core/access
		cp "$ROOT/scripts/gate.sh" "$ROOT/scripts/vet-tagged.sh" scripts/
		cp "$ROOT/scripts/lib/devstate.sh" scripts/lib/
		cat >scripts/verify-linux.sh <<'EOS'
#!/usr/bin/env bash
printf 'container: %s\n' "$*" >>"$CALLS"
inner=()
seen=0
for a in "$@"; do
	if [ "$seen" = 1 ]; then inner+=("$a"); elif [ "$a" = -- ]; then seen=1; fi
done
if [ "${inner[0]:-}" = bash ] && [ "${inner[1]:-}" = scripts/gate.sh ] && [ "${inner[2]:-}" = tests ]; then
	"${inner[@]}"
	exit $?
fi
for a in "$@"; do
	case "$a" in
	github.com/*) [ "$a" = "${FAKE_CONTAINER_OMIT:-}" ] || printf 'ok  \t%s\t0.01s\n' "$a" ;;
	esac
done
exit "${FAKE_CONTAINER_EXIT:-0}"
EOS
		cat >scripts/m4-exit-checks.sh <<'EOS'
#!/usr/bin/env bash
n=$(basename "$0" -exit-checks.sh)
printf 'script %s %s\n' "$n" "$*" >>"$CALLS"
EOS
		for m in m5 m6 m7 m8 m10 m11; do cp scripts/m4-exit-checks.sh "scripts/$m-exit-checks.sh"; done
		printf 'base makefile\n' >Makefile
		echo 'package client' >internal/client/client.go
		echo 'package access' >internal/core/access/decide.go
		echo base >docs/a.md
		git add -A
		git commit -q -m base
		git update-ref refs/remotes/origin/main HEAD
	)
}

# ---- the cases (each is a function that changes the repository, writes $PLAN and sets the environment)

NATIVE_A="$PKG/internal/client"
NATIVE_B="$PKG"
LINUX_A="$PKG/internal/core/access"
LINUX_B="$PKG/internal/server"

case_nothing-changed() { :; }

case_docs-only() {
	echo more >>docs/a.md
	mkplan "$PLAN"
}

case_docs-ops-only() {
	mkdir -p docs/ops
	echo x >docs/ops/configuration.md
	mkplan "$PLAN" tests
	echo "linux $PKG/internal/server/config inputs" >>"$PLAN"
	echo "$PKG/internal/server/config" >"$TESTPKGS"
}

case_client-change() {
	echo '// x' >>internal/client/client.go
	mkplan "$PLAN" build fmt-check vet lint tidy-check m4 tests
	printf 'native %s code\nnative %s code\n' "$NATIVE_A" "$NATIVE_B" >>"$PLAN"
	printf '%s\n%s\n' "$NATIVE_A" "$NATIVE_B" >"$TESTPKGS"
}

case_server-change() {
	echo '// x' >>internal/core/access/decide.go
	mkplan "$PLAN" vet lint tests
	printf 'linux %s code\nlinux %s code\n' "$LINUX_A" "$LINUX_B" >>"$PLAN"
	printf '%s\n%s\n' "$LINUX_A" "$LINUX_B" >"$TESTPKGS"
}

case_both-lists() {
	echo '// x' >>internal/core/access/decide.go
	echo '// x' >>internal/client/client.go
	mkplan "$PLAN" vet lint tests
	printf 'native %s code\nnative %s code\nlinux %s code\nlinux %s code\n' "$NATIVE_A" "$NATIVE_B" "$LINUX_A" "$LINUX_B" >>"$PLAN"
	printf '%s\n%s\n%s\n%s\n' "$NATIVE_A" "$NATIVE_B" "$LINUX_A" "$LINUX_B" >"$TESTPKGS"
}

# On Linux a server-only package is in both lists: the gate runs the union once and starts no container.
case_linux-host-union() {
	export FAKE_GOHOSTOS=linux
	echo '// x' >>internal/core/access/decide.go
	mkplan "$PLAN" vet lint tests
	printf 'native %s code\nnative %s code\nlinux %s code\nlinux %s code\n' "$NATIVE_A" "$LINUX_A" "$LINUX_A" "$LINUX_B" >>"$PLAN"
	printf '%s\n%s\n%s\n' "$NATIVE_A" "$LINUX_A" "$LINUX_B" >"$TESTPKGS"
}

case_untracked-go-file() {
	mkdir -p internal/newpkg
	echo 'package newpkg' >internal/newpkg/new.go
	mkplan "$PLAN" vet tests
	printf 'native %s/internal/newpkg code\n' "$PKG" >>"$PLAN"
	echo "$PKG/internal/newpkg" >"$TESTPKGS"
}

# A staged edit and a staged rename (the old path is in the selection too).
case_staged-only() {
	echo '// x' >>internal/core/access/decide.go
	git mv internal/client/client.go internal/client/renamed.go
	git add -A
	mkplan "$PLAN" vet tests
	printf 'native %s code\n' "$NATIVE_A" >>"$PLAN"
	echo "$NATIVE_A" >"$TESTPKGS"
}

case_base-override() {
	echo more >>docs/a.md
	git commit -q -am docs
	echo '// x' >>internal/client/client.go
	git commit -q -am client
	ARGS=(--base HEAD~1)
	mkplan "$PLAN" vet tests
	printf 'native %s code\n' "$NATIVE_A" >>"$PLAN"
	echo "$NATIVE_A" >"$TESTPKGS"
}

case_base-not-a-commit() {
	echo more >>docs/a.md
	ARGS=(--base no-such-rev)
}

case_no-merge-base() {
	echo more >>docs/a.md
	git update-ref -d refs/remotes/origin/main
}

case_uncovered-path() {
	mkdir -p weird
	echo x >weird/x.txt
	echo "uncovered weird/x.txt" >"$PLAN"
	export FAKE_PLAN_EXIT=1
}

case_plan-fails() {
	echo more >>docs/a.md
	: >"$PLAN"
	export FAKE_PLAN_EXIT=2 FAKE_PLAN_ERR="pkgsets: go list: boom"
}

case_tests-selected-but-empty() {
	echo more >>docs/a.md
	mkplan "$PLAN" tests
}

case_tests-ran-nothing() {
	echo '// x' >>internal/client/client.go
	export FAKE_GOTEST_MODE=notests
	mkplan "$PLAN" tests
	printf 'native %s code\n' "$NATIVE_A" >>"$PLAN"
	echo "$NATIVE_A" >"$TESTPKGS"
}

case_tests-fail-native() {
	echo '// x' >>internal/client/client.go
	echo '// x' >>internal/core/access/decide.go
	export FAKE_GOTEST_EXIT=1
	mkplan "$PLAN" tests
	printf 'native %s code\nlinux %s code\n' "$NATIVE_A" "$LINUX_A" >>"$PLAN"
	printf '%s\n%s\n' "$NATIVE_A" "$LINUX_A" >"$TESTPKGS"
}

case_tests-fail-container() {
	echo '// x' >>internal/core/access/decide.go
	export FAKE_CONTAINER_EXIT=1
	mkplan "$PLAN" tests
	printf 'linux %s code\n' "$LINUX_A" >>"$PLAN"
	echo "$LINUX_A" >"$TESTPKGS"
}

case_tests-missing-ok-container() {
	echo '// x' >>internal/core/access/decide.go
	export FAKE_CONTAINER_OMIT="$LINUX_B"
	mkplan "$PLAN" tests
	printf 'linux %s code\nlinux %s code\n' "$LINUX_A" "$LINUX_B" >>"$PLAN"
	printf '%s\n%s\n' "$LINUX_A" "$LINUX_B" >"$TESTPKGS"
}

case_tests-go-list-fails() {
	echo '// x' >>internal/client/client.go
	export FAKE_GOLIST_FAIL=1
	mkplan "$PLAN" tests
	printf 'native %s code\n' "$NATIVE_A" >>"$PLAN"
	echo "$NATIVE_A" >"$TESTPKGS"
}

case_plan-empty() {
	echo more >>docs/a.md
	: >"$PLAN"
}

# A tagged line (a package whose every file builds only with a tag) is accepted and needs no plain step.
case_tagged-line() {
	echo '// x' >>internal/client/client.go
	mkplan "$PLAN" fmt-check
	printf 'tagged %s code\n' "$PKG/internal/e2eimage" >>"$PLAN"
}

case_plan-unknown-kind() {
	echo more >>docs/a.md
	mkplan "$PLAN"
	printf 'bogus %s\n' "$NATIVE_A" >>"$PLAN"
}

case_base-starts-with-dash() {
	echo more >>docs/a.md
	ARGS=(--base --all)
}

case_docker-missing-for-linux-list() {
	echo '// x' >>internal/core/access/decide.go
	export AGENTMESH_DOCKER=docker-is-not-installed
	mkplan "$PLAN" tests
	printf 'linux %s code\n' "$LINUX_A" >>"$PLAN"
	echo "$LINUX_A" >"$TESTPKGS"
}

case_step-fails-fast() {
	echo '// x' >>internal/client/client.go
	export FAKE_LINT_EXIT=1 FAKE_LINT_LINES=25
	mkplan "$PLAN" fmt-check vet lint tidy-check tests
	printf 'native %s code\n' "$NATIVE_A" >>"$PLAN"
	echo "$NATIVE_A" >"$TESTPKGS"
}

case_skipped-step-format() {
	mkdir -p api
	echo 'openapi: 3.1.0' >api/openapi.yaml
	mkplan "$PLAN" generate-check spec-lint
}

case_old-makefile-reaches-plan() {
	echo 'new makefile' >Makefile
	mkplan "$PLAN" build
}

case_list-runs-nothing() {
	echo '// x' >>internal/client/client.go
	ARGS=(--list)
	mkplan "$PLAN" vet tests
	printf 'native %s code\n' "$NATIVE_A" >>"$PLAN"
	echo "$NATIVE_A" >"$TESTPKGS"
}

case_stream-copies-output() {
	echo '// x' >>internal/client/client.go
	ARGS=(--stream)
	mkplan "$PLAN" tests
	printf 'native %s code\n' "$NATIVE_A" >>"$PLAN"
	echo "$NATIVE_A" >"$TESTPKGS"
}

# tag-not-in-table runs scripts/vet-tagged.sh itself (see run_case).
case_tag-not-in-table() {
	mkdir -p internal/deploy internal/foo
	printf '//go:build deploye2e && !windows\n\npackage deploy\n' >internal/deploy/e2e_test.go
	printf '//go:build !windows\n\npackage deploy\n' >internal/deploy/unix_test.go
	printf '// Copyright\n//go:build foo_unknown\n\npackage foo\n' >internal/foo/odd_test.go
	printf '//go:build linux && foo_other\n\npackage foo\n' >internal/foo/other_test.go
	printf 'internal/deploy deploye2e darwin\n' >"$W/tagged"
}

# ---- the push gate (make verify)

SUITE_A="$PKG/internal/conformance/store"
SUITE_B="$PKG/internal/conformance/bus"

case_verify-docs-only() {
	GMODE=verify
	echo more >>docs/a.md
	vplan "$PLAN" hooks-check
}

# A client package: the host and the container both test it; deploy-e2e runs because the root binary links it.
case_verify-client-change() {
	GMODE=verify
	echo '// x' >>internal/client/client.go
	vplan "$PLAN" hooks-check build fmt-check vet lint tidy-check m4 tests deploy-e2e vet-cross
	printf 'native %s code\nnative %s code\n' "$NATIVE_A" "$NATIVE_B" >>"$PLAN"
	printf '%s\n%s\n' "$NATIVE_A" "$NATIVE_B" >"$TESTPKGS"
}

case_verify-server-change() {
	GMODE=verify
	echo '// x' >>internal/core/access/decide.go
	vplan "$PLAN" hooks-check vet lint tests suites check-gates deploy-e2e vet-cross
	printf 'linux %s code\nlinux %s code\nsuite %s code\nsuite %s code\n' "$LINUX_A" "$LINUX_B" "$SUITE_A" "$SUITE_B" >>"$PLAN"
	printf '%s\n%s\n%s\n%s\n' "$LINUX_A" "$LINUX_B" "$SUITE_A" "$SUITE_B" >"$TESTPKGS"
}

case_verify-dockerfile() {
	GMODE=verify
	echo 'FROM scratch' >Dockerfile
	vplan "$PLAN" hooks-check deploy-e2e
}

case_verify-one-harness() {
	GMODE=verify
	echo '# x' >>scripts/verify-linux.sh
	vplan "$PLAN" hooks-check anchors-check check-gates verify-linux-selftest
}

case_verify-full() {
	GMODE=verify
	ARGS=(--full)
	printf 'internal/deploy deploye2e darwin\n' >"$W/tagged"
	# shellcheck disable=SC2086 # one argument per step name
	vplan "$PLAN" $VSTEPNAMES
	printf 'native %s code\nnative %s code\nlinux %s code\nlinux %s code\nsuite %s code\nsuite %s code\n' \
		"$NATIVE_A" "$NATIVE_B" "$LINUX_A" "$LINUX_B" "$SUITE_A" "$SUITE_B" >>"$PLAN"
	printf '%s\n%s\n%s\n%s\n%s\n%s\n' "$NATIVE_A" "$NATIVE_B" "$LINUX_A" "$LINUX_B" "$SUITE_A" "$SUITE_B" >"$TESTPKGS"
}

case_verify-full-no-origin() {
	GMODE=verify
	ARGS=(--full)
	git update-ref -d refs/remotes/origin/main
	vplan "$PLAN" hooks-check
}

case_verify-nothing-changed() { GMODE=verify; }

case_verify-no-merge-base() {
	GMODE=verify
	echo more >>docs/a.md
	git update-ref -d refs/remotes/origin/main
}

# A suite package whose run prints no ok line: the container passes `suites` only on its own ok line.
case_suites-ran-nothing() {
	GMODE=verify
	echo '// x' >>internal/core/access/decide.go
	export FAKE_GOTEST_MODE=notests
	vplan "$PLAN" suites
	printf 'suite %s code\n' "$SUITE_B" >>"$PLAN"
	echo "$SUITE_B" >"$TESTPKGS"
}

case_verify-ok-last-line() {
	GMODE=verify
	echo more >>docs/a.md
	vplan "$PLAN" hooks-check
}
post_verify-ok-last-line() { printf 'last line: %s\n' "$(tail -n 1 "$W/out-verify-ok-last-line")"; }

case_tests-mode-in-container() {
	GMODE=verify
	echo '// x' >>internal/core/access/decide.go
	vplan "$PLAN" tests
	printf 'linux %s code\n' "$LINUX_A" >>"$PLAN"
	echo "$LINUX_A" >"$TESTPKGS"
}
post_tests-mode-in-container() { printf 'container calls that run gate.sh tests: %s\n' "$(grep -c '^container: .*bash scripts/gate.sh tests ' "$CALLS")"; }

# `tests --paths FILE` (scripts/verify-linux.sh with a base): the paths come from a file outside the repository and the
# plan is computed in the inner call, on the tree's own graph.
case_tests-mode-from-paths() {
	GMODE=tests
	printf 'internal/core/access/decide.go\ninternal/client/client.go\n' >"$W/paths-file"
	ARGS=(--paths "$W/paths-file")
	vplan "$PLAN" tests suites
	printf 'native %s code\nlinux %s code\nlinux %s code\nsuite %s code\n' "$NATIVE_A" "$LINUX_A" "$NATIVE_A" "$SUITE_A" >>"$PLAN"
	printf '%s\n%s\n%s\n' "$NATIVE_A" "$LINUX_A" "$SUITE_A" >"$TESTPKGS"
}

case_push-tier-runs-client-package-on-linux() {
	GMODE=verify
	echo '// x' >>internal/client/client.go
	vplan "$PLAN" tests
	printf 'native %s code\n' "$NATIVE_A" >>"$PLAN"
	echo "$NATIVE_A" >"$TESTPKGS"
}
post_push-tier-runs-client-package-on-linux() {
	printf 'push tier, host go test names the package: %s\n' "$(grep -qx "go test $NATIVE_A" "$CALLS" && echo yes || echo no)"
	printf 'push tier, container list names the package: %s\n' "$(grep -q "^container: .*test=$NATIVE_A" "$CALLS" && echo yes || echo no)"
	# the same change under check: the host runs it and no container starts
	mkplan "$W/plan2-$name" tests
	printf 'native %s code\n' "$NATIVE_A" >>"$W/plan2-$name"
	: >"$W/calls2-$name"
	CALLS="$W/calls2-$name" FAKE_PLAN="$W/plan2-$name" PATH="$FAKEBIN:$PATH" bash scripts/gate.sh check >/dev/null 2>&1 || true
	printf 'commit gate, container calls: %s\n' "$(grep -c '^container:' "$W/calls2-$name")"
}

case_full-streams-step-output() {
	GMODE=verify
	echo '// x' >>internal/client/client.go
	ARGS=(--full)
	export FAKE_LINT_EXIT=1 FAKE_LINT_LINES=25
	vplan "$PLAN" vet lint tests
	printf 'native %s code\n' "$NATIVE_A" >>"$PLAN"
	echo "$NATIVE_A" >"$TESTPKGS"
}
post_full-streams-step-output() {
	local out2="$W/out2-$name"
	PATH="$FAKEBIN:$PATH" bash scripts/gate.sh verify >"$out2" 2>&1 || true
	printf 'FULL=1: first lint line on standard output: %s\n' "$(grep -qx 'lint finding 1' "$W/out-$name" && echo yes || echo no)"
	printf 'FULL=1: last lint line on standard output: %s\n' "$(grep -qx 'lint finding 25' "$W/out-$name" && echo yes || echo no)"
	printf 'without FULL: first lint line on standard output: %s\n' "$(grep -qx 'lint finding 1' "$out2" && echo yes || echo no)"
	printf 'without FULL: last lint line on standard output: %s\n' "$(grep -qx 'lint finding 25' "$out2" && echo yes || echo no)"
}

# On Linux the push tier runs everything here: the union once, the suites and the inproc run; no container.
case_verify-linux-host() {
	GMODE=verify
	export FAKE_GOHOSTOS=linux
	echo '// x' >>internal/core/access/decide.go
	vplan "$PLAN" vet lint tests suites
	printf 'native %s code\nlinux %s code\nlinux %s code\nsuite %s code\nsuite %s code\n' "$NATIVE_A" "$LINUX_A" "$LINUX_B" "$SUITE_A" "$SUITE_B" >>"$PLAN"
	printf '%s\n%s\n%s\n%s\n%s\n' "$NATIVE_A" "$LINUX_A" "$LINUX_B" "$SUITE_A" "$SUITE_B" >"$TESTPKGS"
}

# Under --stream the container's own "verify: tests ok" and "verify: suites ok" lines stay in its log: each step's line is printed once.
case_stream-container-lines-once() {
	GMODE=verify
	ARGS=(--stream)
	echo '// x' >>internal/core/access/decide.go
	vplan "$PLAN" tests suites
	printf 'linux %s code\nsuite %s code\n' "$LINUX_A" "$SUITE_B" >>"$PLAN"
	printf '%s\n%s\n' "$LINUX_A" "$SUITE_B" >"$TESTPKGS"
}
post_stream-container-lines-once() {
	printf 'lines "verify: tests ok": %s\n' "$(grep -c '^verify: tests ok' "$W/out-$name")"
	printf 'lines "verify: suites ok": %s\n' "$(grep -c '^verify: suites ok' "$W/out-$name")"
}

# deploy-e2e must run its test: a skip or "no tests to run" fails the step.
case_deploy-e2e-skipped() {
	GMODE=verify
	echo 'FROM scratch' >Dockerfile
	export FAKE_DEPLOY_OUT='--- SKIP: TestDeployEndToEnd (0.00s)'
	vplan "$PLAN" deploy-e2e
}

case_deploy-e2e-no-tests() {
	GMODE=verify
	echo 'FROM scratch' >Dockerfile
	export FAKE_DEPLOY_OUT='testing: warning: no tests to run
ok  	github.com/ericfitz/agentmesh/internal/deploy	0.01s [no tests to run]'
	vplan "$PLAN" deploy-e2e
}

case_verify-full-with-base() {
	GMODE=verify
	ARGS=(--full --base HEAD)
	echo more >>docs/a.md
}

case_verify-docker-missing() {
	GMODE=verify
	echo '// x' >>internal/core/access/decide.go
	export AGENTMESH_DOCKER=docker-is-not-installed
	vplan "$PLAN" tests
	printf 'linux %s code\n' "$LINUX_A" >>"$PLAN"
	echo "$LINUX_A" >"$TESTPKGS"
}

# The container's tests phase fails (no native package: the host runs nothing, the inner go test fails).
case_verify-container-tests-fail() {
	GMODE=verify
	echo '// x' >>internal/core/access/decide.go
	export FAKE_GOTEST_EXIT=1
	vplan "$PLAN" tests
	printf 'linux %s code\n' "$LINUX_A" >>"$PLAN"
	echo "$LINUX_A" >"$TESTPKGS"
}

CASES="nothing-changed docs-only docs-ops-only client-change server-change both-lists linux-host-union untracked-go-file staged-only base-override base-not-a-commit no-merge-base uncovered-path plan-fails tests-selected-but-empty tests-ran-nothing tests-fail-native tests-fail-container tests-missing-ok-container tests-go-list-fails plan-empty plan-unknown-kind tagged-line base-starts-with-dash docker-missing-for-linux-list step-fails-fast skipped-step-format old-makefile-reaches-plan list-runs-nothing stream-copies-output tag-not-in-table verify-docs-only verify-client-change verify-server-change verify-dockerfile verify-one-harness verify-full verify-full-no-origin verify-nothing-changed verify-no-merge-base suites-ran-nothing verify-ok-last-line tests-mode-in-container tests-mode-from-paths push-tier-runs-client-package-on-linux full-streams-step-output verify-linux-host stream-container-lines-once deploy-e2e-skipped deploy-e2e-no-tests verify-full-with-base verify-docker-missing verify-container-tests-fail"

# ---- the runner

normalize() { # base short sha on stdin -> normalized
	sed -E -e "s/\\([0-9]+ s\\)/(N s)/g" -e "s|$W/state/logs/gate/[0-9]+|<log>|g" -e "s|$W|<w>|g" -e "s/$1/<base>/g"
}

run_case() {
	local name=$1 repo="$W/repo-$1" rc=0 out base state want
	mkrepo "$repo"
	export CALLS="$W/calls-$name" PLAN="$W/plan-$name" TESTPKGS="$W/testpkgs-$name" FAKE_PLAN="$W/plan-$name" FAKE_TESTPKGS="$W/testpkgs-$name"
	export FAKE_TAGGED="$W/tagged" AGENTMESH_DEV_STATE="$W/state" AGENTMESH_DOCKER=docker
	: >"$CALLS"
	: >"$PLAN"
	: >"$TESTPKGS"
	rm -rf "$W/state"
	ARGS=()
	GMODE=check
	: >"$W/tagged"
	cd "$repo"
	"case_$name"
	base=$(git rev-parse --short HEAD)
	[ "${ARGS[*]-}" = "--base HEAD~1" ] && base=$(git rev-parse --short HEAD~1)
	out="$W/out-$name"
	if [ "$name" = tag-not-in-table ]; then
		PATH="$FAKEBIN:$PATH" bash scripts/vet-tagged.sh >"$out" 2>&1 || rc=$?
	else
		PATH="$FAKEBIN:$PATH" bash scripts/gate.sh "$GMODE" ${ARGS[@]+"${ARGS[@]}"} >"$out" 2>&1 || rc=$?
	fi
	state=absent
	[ -d "$W/state/logs/gate" ] && [ -n "$(ls -A "$W/state/logs/gate")" ] && state=present
	{
		echo "exit $rc"
		echo "--- output"
		normalize "$base" <"$out"
		echo "--- calls"
		normalize "$base" <"$CALLS"
		echo "--- log directory: $state"
	} >"$W/got-$name"
	if declare -F "post_$name" >/dev/null; then
		{
			echo "--- post"
			"post_$name"
		} >>"$W/got-$name"
	fi
	cd "$ROOT"
	want="$EXPECT/$name.txt"
	if [ "$RECORD" = 1 ]; then
		cp "$W/got-$name" "$want"
		return 0
	fi
	if [ ! -f "$want" ]; then
		echo "FAIL $name: no recorded case $want"
		return 1
	fi
	if ! diff -u "$want" "$W/got-$name" >"$W/diff-$name"; then
		echo "FAIL $name"
		head -n 40 "$W/diff-$name"
		return 1
	fi
	return 0
}

# ---- go

SELECT=("$@")
[ "${#SELECT[@]}" -gt 0 ] || read -r -a SELECT <<<"$CASES"
n=0
pass=0
fail=0
for c in "${SELECT[@]}"; do
	if ! declare -F "case_$c" >/dev/null; then
		echo "gate-selftest: unknown case $c" >&2
		exit 2
	fi
	n=$((n + 1))
	if (run_case "$c"); then pass=$((pass + 1)); else fail=$((fail + 1)); fi
done
echo "cases: $n passed: $pass failed: $fail"
[ "$fail" -eq 0 ]
