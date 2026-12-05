#!/usr/bin/env bash
# gate.sh check [--base REV] [--list] [--stream]: the commit gate (make check; ADR 0030, Eric's decisions
# 8, 10 and 11 of 2026-12-04). One driver over the applicability table of tools/pkgsets/gates.go: it asks
# `go run ./tools/pkgsets plan -gate check` which steps the change selects, runs those in table order and
# prints `skipped: not applicable` for the rest.
# gate.sh verify [--base REV] [--full] [--list] [--stream]: the push gate (make verify [BASE=rev] [FULL=1];
# Eric's decision 13, plan rulings 31 and 36): the same driver over `plan -gate verify` (the commit rows,
# then the push rows), with `verify:` lines and `verify: OK` as the last line of a pass. --full takes every
# tracked path (`git ls-files`) as the change, so every row applies and every package is tested; it needs no
# origin/main and no base, takes no --base (exit 2) and implies --stream (a failing step's whole output stays
# on standard output: scripts/ci-gate-negative.sh and the release preflight read it).
# gate.sh tests test=PKG... suite=PKG...: the container side of the push tier (not for hand use): runs the
# `go test` of the test= packages, then the suites of the suite= packages (`go test -count=1 -p 1 -timeout
# 30m`, then the `inproc` run of internal/conformance/bus when it is among them), and prints
# `verify: tests ok (N s)` and `verify: suites ok (N s)`; a failure prints `verify: FAILED tests|suites`, exit 1.
#
# The change: `git diff --no-renames --name-only BASE` (BASE against the working tree: committed, staged,
# unstaged and deleted paths; a renamed file's old path too) plus `git ls-files -o --exclude-standard`
# (untracked, not ignored). BASE defaults to `git merge-base HEAD origin/main`. No changed path: exit 1.
#
# Steps: a `make X` or `bash scripts/X` step runs as the table says. `go vet` and `golangci-lint run` take
# the packages of the plan: on Linux the union of the `native` and `linux` lists once; elsewhere the
# native list on the host and the linux list with GOOS=linux. `tests`: on Linux one `go test` of the
# union; elsewhere `go test` of the native list on the host, then one
# `bash scripts/verify-linux.sh --tree -- go test <linux list>` (Docker; no call for an empty list).
# A selected `tests` step fails when both lists are empty, when Docker is missing for a list that is not
# empty, and when the output has no `ok` line for a named package that has test files.
# Push tier (verify): `suites` runs the `suite` packages of the plan (a Linux host: here; elsewhere in the
# container). On a host that is not Linux `tests` runs the native list on the host and then one container call,
# `bash scripts/verify-linux.sh --tree -- bash scripts/gate.sh tests ...`, that runs every affected package that
# is not a suite (the native and the linux list: a client package's tests run on both systems) and, when the
# `suites` row is selected too, the suites: both steps share that one container, and each passes only on its own
# `verify: <step> ok` line of the container's output (a missing line is a failure, not a pass). The package
# and suite names go as arguments (a file in the snapshot would be an untracked path of the tree). A selected
# `suites` step with no suite package, or with no `ok` line for a named suite, fails.
# gate.sh tests --paths FILE: the same container side, with the changed paths read from FILE (one per line)
# and the plan (`go run ./tools/pkgsets plan -gate tests`: every package the paths affect and every affected
# suite) computed on this tree's own import graph (scripts/verify-linux.sh with AGENTMESH_GATE_BASE, Task 7.3).
#
# A step's output goes to <state dir>/logs/gate/<pid>/<step>.log only; --stream (VERBOSE=1 in make) also
# copies it to standard output as it comes (tee). A failed step prints that path and the last 20 lines of the
# log and ends the run. A pass removes the log directory; a failed
# run's directory is kept (nothing prunes it: delete old <pid> directories by hand), and a reused process id's
# stale logs are cleared when the first step starts.
#
# Exit codes: 0 every selected step passed (or --list); 1 a step failed, a path is covered by no row, the
# plan could not be computed, or nothing changed; 2 usage, BASE is not a commit, or there is no merge-base.
# In the walk a step line is `<mode>: <step> ok (N s)`, `<mode>: <step> skipped: not applicable` or (--list)
# `<mode>: <step> would run: <command>`.
#
# State (Definition of Done D): nothing is recorded; a second run is a first run; overlapping runs have
# their own log directory (the process id) and container names (verify-linux.sh --tree names them by its
# own pid); a killed run leaves the log directory and what verify-linux.sh --tree's header names.
#
# Seams: AGENTMESH_DEV_STATE (state directory), AGENTMESH_DOCKER (the docker binary the Docker check looks
# for, default docker; verify-linux.sh reads the same variable).
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)
# shellcheck source=/dev/null
. "$ROOT/scripts/lib/devstate.sh"
cd "$ROOT"

MODULE=github.com/ericfitz/agentmesh
BUS=$MODULE/internal/conformance/bus
export CGO_ENABLED=0

usage() {
	echo "usage: gate.sh check [--base REV] [--list] [--stream] | verify [--base REV] [--full] [--list] [--stream] | tests test=PKG... suite=PKG... | tests --paths FILE" >&2
	exit 2
}

[ $# -ge 1 ] || usage
MODE=$1
case "$MODE" in check | verify | tests) ;; *) usage ;; esac
shift

WORK=$(mktemp -d "${TMPDIR:-/tmp}/gate.XXXXXX")
LOGDIR=
cleanup() { rm -rf "$WORK"; }
trap cleanup EXIT

# ---- helpers shared by the three modes

union() { printf '%s\n' "$@" | sort -u; }

# need_ok OUTFILE GOOS PKG...: every package that has test files must have an `ok` line in OUTFILE.
need_ok() {
	local out=$1 goos=$2 p missing=0 have
	shift 2
	have=$(GOOS=$goos go list -f '{{if or .TestGoFiles .XTestGoFiles}}{{.ImportPath}}{{end}}' "$@") || {
		echo "tests: go list failed"
		return 1
	}
	while IFS= read -r p; do
		[ -n "$p" ] || continue
		if ! awk -v p="$p" '$1 == "ok" && $2 == p { f = 1 } END { exit !f }' "$out"; then
			echo "tests: no ok line for $p, which has test files (the run tested nothing there)"
			missing=1
		fi
	done <<<"$have"
	return $missing
}

# run_capture OUTFILE CMD...: run a command, show its output, keep it in OUTFILE.
run_capture() {
	local out=$1 rc=0
	shift
	"$@" 2>&1 | tee "$out"
	rc=${PIPESTATUS[0]}
	return "$rc"
}

# direct_tests PKG...: go test of the packages on this (Linux) system; each package that has test files needs an ok line.
direct_tests() {
	local out="$WORK/tests.out"
	run_capture "$out" go test "$@" || return $?
	need_ok "$out" linux "$@" || return 1
}

# direct_suites PKG...: the conformance suites of the packages, then the inproc run of the bus suite when it is one of them.
direct_suites() {
	local out="$WORK/suites.out" p
	run_capture "$out" go test -count=1 -p 1 -timeout 30m "$@" || return $?
	need_ok "$out" linux "$@" || return 1
	for p in "$@"; do
		[ "$p" = "$BUS" ] || continue
		out="$WORK/suites-inproc.out"
		run_capture "$out" env AGENTMESH_BUS_TRANSPORT=inproc go test -count=1 -p 1 -timeout 30m "$BUS" || return $?
		need_ok "$out" linux "$BUS" || return 1
	done
	return 0
}

# ---- tests mode: the container side of the push tier

if [ "$MODE" = tests ]; then
	CT=()
	CS=()
	PATHS_FILE=
	while [ $# -gt 0 ]; do
		case "$1" in
		test=?*) CT+=("${1#test=}") ;;
		suite=?*) CS+=("${1#suite=}") ;;
		--paths)
			[ $# -ge 2 ] && [ -z "$PATHS_FILE" ] || usage
			PATHS_FILE=$2
			shift
			;;
		*) usage ;;
		esac
		shift
	done
	if [ -n "$PATHS_FILE" ]; then
		# the changed paths come from a file; the plan is computed here, on this tree's own import graph
		[ "${#CT[@]}" -eq 0 ] && [ "${#CS[@]}" -eq 0 ] || usage
		[ -f "$PATHS_FILE" ] || {
			echo "verify: tests --paths: $PATHS_FILE is not a file"
			echo "verify: FAILED tests"
			exit 1
		}
		if ! go run ./tools/pkgsets plan -gate tests <"$PATHS_FILE" >"$WORK/paths.plan" 2>"$WORK/paths.plan.err"; then
			cat "$WORK/paths.plan.err"
			echo "verify: tests --paths: the plan failed"
			echo "verify: FAILED tests"
			exit 1
		fi
		SEL_T=0
		SEL_S=0
		while IFS= read -r l; do
			case "$l" in
			"run tests"$'\t'*) SEL_T=1 ;;
			"run suites"$'\t'*) SEL_S=1 ;;
			native\ * | linux\ *)
				read -r _ pkg _ <<<"$l"
				CT+=("$pkg")
				;;
			suite\ *)
				read -r _ pkg _ <<<"$l"
				CS+=("$pkg")
				;;
			esac
		done <"$WORK/paths.plan"
		[ "$SEL_S" = 1 ] || CS=()
		[ "$SEL_T" = 1 ] || CT=()
		if [ "${#CT[@]}" -gt 0 ]; then
			u=("${CT[@]}")
			CT=()
			while IFS= read -r p; do CT+=("$p"); done < <(union "${u[@]}")
		fi
	fi
	if [ $((${#CT[@]} + ${#CS[@]})) -eq 0 ]; then
		echo "verify: tests mode was given no package (an empty selection is a failure, not a pass)"
		echo "verify: FAILED tests"
		exit 1
	fi
	if [ "${#CT[@]}" -gt 0 ]; then
		start=$SECONDS
		if direct_tests "${CT[@]}"; then
			echo "verify: tests ok ($((SECONDS - start)) s)"
		else
			echo "verify: tests FAILED"
			echo "verify: FAILED tests"
			exit 1
		fi
	fi
	if [ "${#CS[@]}" -gt 0 ]; then
		start=$SECONDS
		if direct_suites "${CS[@]}"; then
			echo "verify: suites ok ($((SECONDS - start)) s)"
		else
			echo "verify: suites FAILED"
			echo "verify: FAILED suites"
			exit 1
		fi
	fi
	exit 0
fi

# ---- flags of check and verify

BASE_ARG=
LIST=0
STREAM=0
FULL=0
[ "${VERBOSE:-}" = 1 ] && STREAM=1
while [ $# -gt 0 ]; do
	case "$1" in
	--base)
		[ $# -ge 2 ] || usage
		BASE_ARG=$2
		shift 2
		;;
	--list)
		LIST=1
		shift
		;;
	--stream)
		STREAM=1
		shift
		;;
	--full)
		[ "$MODE" = verify ] || usage
		FULL=1
		STREAM=1
		shift
		;;
	*) usage ;;
	esac
done
if [ "$FULL" = 1 ] && [ -n "$BASE_ARG" ]; then
	echo "$MODE: --full (FULL=1) takes every tracked path as the change and no base (BASE=$BASE_ARG)" >&2
	exit 2
fi

# ---- the base and the change

HINT="name a base: make $MODE BASE=<rev>"
[ "$MODE" = check ] || HINT="name a base: make verify BASE=<rev>, or FULL=1 for every step"
case "$BASE_ARG" in
-*)
	echo "$MODE: BASE=$BASE_ARG is not a commit (a revision cannot start with -)" >&2
	exit 2
	;;
esac

PLAN_ARGS=(run ./tools/pkgsets plan -gate "$MODE")
if [ "$FULL" = 1 ]; then
	SHORT=full
	git -c core.quotepath=off ls-files >"$WORK/paths.raw" || {
		echo "$MODE: git ls-files failed" >&2
		exit 2
	}
	sed '/^$/d' "$WORK/paths.raw" | sort -u >"$WORK/paths"
	PLAN_ARGS+=(-full)
	NPATHS=$(wc -l <"$WORK/paths" | tr -d ' ')
	if [ "$NPATHS" -eq 0 ]; then
		echo "$MODE: FULL=1 found no tracked path"
		exit 1
	fi
else
	if [ -n "$BASE_ARG" ]; then
		BASE=$(git rev-parse --verify --quiet "$BASE_ARG^{commit}") || {
			echo "$MODE: BASE=$BASE_ARG is not a commit" >&2
			exit 2
		}
	else
		BASE=$(git merge-base HEAD origin/main 2>/dev/null) || {
			echo "$MODE: no merge-base of HEAD and origin/main ($HINT)" >&2
			exit 2
		}
	fi
	SHORT=$(git rev-parse --short "$BASE")

	git -c core.quotepath=off diff --no-renames --name-only "$BASE" >"$WORK/diff.paths" || {
		echo "$MODE: git diff against $SHORT failed" >&2
		exit 2
	}
	git -c core.quotepath=off ls-files -o --exclude-standard >"$WORK/untracked.paths" || {
		echo "$MODE: git ls-files -o failed" >&2
		exit 2
	}
	sort -u "$WORK/diff.paths" "$WORK/untracked.paths" | sed '/^$/d' >"$WORK/paths"
	NPATHS=$(wc -l <"$WORK/paths" | tr -d ' ')
	if [ "$NPATHS" -eq 0 ]; then
		if [ "$MODE" = check ]; then
			echo "check: nothing changed between $SHORT and the working tree ($HINT)"
		else
			echo "verify: nothing changed between $SHORT and the working tree (name a base, or FULL=1 for every step)"
		fi
		exit 1
	fi
	if git cat-file -e "$BASE:Makefile" 2>/dev/null; then
		git show "$BASE:Makefile" >"$WORK/Makefile.base"
		PLAN_ARGS+=(-old-makefile "$WORK/Makefile.base")
	fi
fi

# ---- the plan

plan_rc=0
go "${PLAN_ARGS[@]}" <"$WORK/paths" >"$WORK/plan" 2>"$WORK/plan.err" || plan_rc=$?
if [ "$plan_rc" -ne 0 ]; then
	if grep -qE '^(uncovered|stale) ' "$WORK/plan"; then
		while IFS= read -r l; do
			case "$l" in
			uncovered\ *) echo "$MODE: FAILED: no gate covers ${l#uncovered } (add it to a row of tools/pkgsets/gates.go, or ignore it)" ;;
			stale\ *) echo "$MODE: FAILED: ${l#stale } (fix the row of tools/pkgsets/gates.go)" ;;
			esac
		done <"$WORK/plan"
		exit 1
	fi
	cat "$WORK/plan.err"
	echo "$MODE: plan failed (go run ./tools/pkgsets plan exited $plan_rc)"
	echo "$MODE: FAILED plan"
	exit 1
fi

TAB=$(printf '\t')
NATIVE=()
LINUX=()
SUITES=()
STEPS=()
SEL_TESTS=0
SEL_SUITES=0
while IFS= read -r l; do
	case "$l" in
	"") ;;
	run\ * | skip\ *)
		STEPS+=("$l")
		case "$l" in
		"run tests$TAB"*) SEL_TESTS=1 ;;
		"run suites$TAB"*) SEL_SUITES=1 ;;
		esac
		;;
	suite\ *)
		read -r _ pkg _ <<<"$l"
		SUITES+=("$pkg")
		;;
	tagged\ *) ;; # every file builds only with a tag: make vet-tagged compiles it, no plain step can name it
	native\ *)
		read -r _ pkg _ <<<"$l"
		NATIVE+=("$pkg")
		;;
	linux\ *)
		read -r _ pkg _ <<<"$l"
		LINUX+=("$pkg")
		;;
	*)
		echo "$MODE: the plan has a line of an unknown kind: $l"
		echo "$MODE: FAILED plan"
		exit 1
		;;
	esac
done <"$WORK/plan"
if [ "${#STEPS[@]}" -eq 0 ]; then
	echo "$MODE: the plan holds no step (an empty plan is a failure, not a pass)"
	echo "$MODE: FAILED plan"
	exit 1
fi

SUMMARY_TESTS="tests: ${#NATIVE[@]} native, ${#LINUX[@]} linux packages"
[ "$MODE" = check ] || SUMMARY_TESTS="$SUMMARY_TESTS, ${#SUITES[@]} suite packages"

# ---- helpers of the walk

HOSTOS=
host_os() {
	[ -n "$HOSTOS" ] || HOSTOS=$(go env GOHOSTOS)
	printf '%s\n' "$HOSTOS"
}

to_dirs() { # import paths -> ./dir arguments (one per line)
	local p rest
	for p in "$@"; do
		rest=${p#"$MODULE"}
		if [ -z "$rest" ]; then echo .; else echo ".$rest"; fi
	done
}

# The lists are built with read loops, not mapfile (bash 3.2 has none).

step_vet() {
	local u=() p
	if [ "$(host_os)" = linux ]; then
		while IFS= read -r p; do u+=("$p"); done < <(union ${NATIVE[@]+"${NATIVE[@]}"} ${LINUX[@]+"${LINUX[@]}"})
		[ "${#u[@]}" -gt 0 ] || { echo "vet: selected, but the plan names no package"; return 1; }
		go vet "${u[@]}" || return $?
		return 0
	fi
	[ $((${#NATIVE[@]} + ${#LINUX[@]})) -gt 0 ] || { echo "vet: selected, but the plan names no package"; return 1; }
	if [ "${#NATIVE[@]}" -gt 0 ]; then go vet "${NATIVE[@]}" || return $?; fi
	if [ "${#LINUX[@]}" -gt 0 ]; then GOOS=linux go vet "${LINUX[@]}" || return $?; fi
	return 0
}

step_lint() {
	local u=() d=() p
	if [ "$(host_os)" = linux ]; then
		while IFS= read -r p; do u+=("$p"); done < <(union ${NATIVE[@]+"${NATIVE[@]}"} ${LINUX[@]+"${LINUX[@]}"})
		[ "${#u[@]}" -gt 0 ] || { echo "lint: selected, but the plan names no package"; return 1; }
		while IFS= read -r p; do d+=("$p"); done < <(to_dirs "${u[@]}")
		golangci-lint run "${d[@]}" || return $?
		return 0
	fi
	[ $((${#NATIVE[@]} + ${#LINUX[@]})) -gt 0 ] || { echo "lint: selected, but the plan names no package"; return 1; }
	if [ "${#NATIVE[@]}" -gt 0 ]; then
		while IFS= read -r p; do d+=("$p"); done < <(to_dirs "${NATIVE[@]}")
		golangci-lint run "${d[@]}" || return $?
	fi
	if [ "${#LINUX[@]}" -gt 0 ]; then
		d=()
		while IFS= read -r p; do d+=("$p"); done < <(to_dirs "${LINUX[@]}")
		GOOS=linux golangci-lint run "${d[@]}" || return $?
	fi
	return 0
}

# drop_step_lines: the container's own step lines are in its log only; the walk prints each step's line once.
drop_step_lines() { awk '!/^verify: (tests|suites) (ok|FAILED)/ && !/^verify: FAILED (tests|suites)$/ { print; fflush() }'; }

# ensure_container: the push tier's one container call on a host that is not Linux, for `tests` and `suites`
# together (made once: the answer is the file $WORK/container.rc and the log $LOGDIR/container.log, because a
# --stream step runs in a subshell and keeps no variable).
ensure_container() {
	local cargs=() p rc=0 clog="$LOGDIR/container.log"
	[ ! -f "$WORK/container.rc" ] || return 0
	: >"$clog"
	if [ "$SEL_TESTS" = 1 ]; then
		while IFS= read -r p; do cargs+=("test=$p"); done < <(union ${NATIVE[@]+"${NATIVE[@]}"} ${LINUX[@]+"${LINUX[@]}"})
	fi
	if [ "$SEL_SUITES" = 1 ]; then
		for p in ${SUITES[@]+"${SUITES[@]}"}; do cargs+=("suite=$p"); done
	fi
	if ! command -v "${AGENTMESH_DOCKER:-docker}" >/dev/null 2>&1; then
		echo "tests: Docker (${AGENTMESH_DOCKER:-docker}) is not installed or not on PATH, and the push tier runs the tests of the affected packages in the Linux container" >>"$clog"
		echo 1 >"$WORK/container.rc"
		return 0
	fi
	if [ "$STREAM" = 1 ]; then
		# the container's own step lines stay in the log only: the walk prints each step's line once
		bash scripts/verify-linux.sh --tree -- bash scripts/gate.sh tests "${cargs[@]}" 2>&1 | tee -a "$clog" | drop_step_lines
		rc=${PIPESTATUS[0]}
	else
		bash scripts/verify-linux.sh --tree -- bash scripts/gate.sh tests "${cargs[@]}" >>"$clog" 2>&1 || rc=$?
	fi
	echo "$rc" >"$WORK/container.rc"
}

# container_result STEP: the container passed STEP when its output holds `verify: STEP ok`.
container_result() {
	local clog="$LOGDIR/container.log"
	ensure_container
	if grep -q "^verify: $1 ok" "$clog"; then return 0; fi
	echo "$1: the container did not pass $1 (exit $(cat "$WORK/container.rc"); log: $clog; last 20 lines follow)"
	tail -n 20 "$clog" | drop_step_lines
	return 1
}

step_tests() {
	local u=() p out
	if [ $((${#NATIVE[@]} + ${#LINUX[@]})) -eq 0 ]; then
		echo "tests: selected, but the plan names no package (an empty selection is a failure, not a pass)"
		return 1
	fi
	if [ "$(host_os)" = linux ]; then
		while IFS= read -r p; do u+=("$p"); done < <(union ${NATIVE[@]+"${NATIVE[@]}"} ${LINUX[@]+"${LINUX[@]}"})
		direct_tests "${u[@]}" || return $?
		return 0
	fi
	if [ "${#NATIVE[@]}" -gt 0 ]; then
		out="$WORK/tests.out"
		run_capture "$out" go test "${NATIVE[@]}" || return $?
		need_ok "$out" "$(host_os)" "${NATIVE[@]}" || return 1
	fi
	if [ "$MODE" = verify ]; then
		container_result tests || return 1
		return 0
	fi
	if [ "${#LINUX[@]}" -gt 0 ]; then
		if ! command -v "${AGENTMESH_DOCKER:-docker}" >/dev/null 2>&1; then
			echo "tests: Docker (${AGENTMESH_DOCKER:-docker}) is not installed or not on PATH, and ${#LINUX[@]} package(s) run only on Linux: ${LINUX[*]}"
			return 1
		fi
		out="$WORK/tests-linux.out"
		run_capture "$out" bash scripts/verify-linux.sh --tree -- go test "${LINUX[@]}" || return $?
		need_ok "$out" linux "${LINUX[@]}" || return 1
	fi
	return 0
}

step_suites() {
	if [ "${#SUITES[@]}" -eq 0 ]; then
		echo "suites: selected, but the plan names no suite package (an empty selection is a failure, not a pass)"
		return 1
	fi
	if [ "$(host_os)" = linux ]; then
		direct_suites "${SUITES[@]}" || return $?
		return 0
	fi
	container_result suites || return 1
	return 0
}

# step_deploy_e2e: make deploy-e2e, which must run its test (a skip, or a run that selected no test, is not a pass).
step_deploy_e2e() {
	local out="$WORK/deploy-e2e.out"
	run_capture "$out" make deploy-e2e || return $?
	if grep -qE -e '--- SKIP|\[no tests to run\]' "$out"; then
		echo "deploy-e2e: the output holds a skip or \"no tests to run\": the test did not run, which is not a pass"
		return 1
	fi
}

step_words() { # a command string of the plan, split on spaces (no shell syntax in the table's Run strings)
	local w
	read -r -a w <<<"$1"
	"${w[@]}"
}

# run_step NAME FUNC [ARG]: run FUNC with its output in the step's log (and on standard output with --stream).
run_step() {
	local name=$1 rc=0 log
	shift
	if [ -z "$LOGDIR" ]; then
		LOGDIR="$(devstate_dir)/logs/gate/$$"
		rm -rf "$LOGDIR"
		mkdir -p "$LOGDIR"
	fi
	log="$LOGDIR/$name.log"
	: >"$log"
	if [ "$STREAM" = 1 ]; then
		{ "$@"; } 2>&1 | tee -a "$log"
		rc=${PIPESTATUS[0]}
	else
		"$@" >>"$log" 2>&1 || rc=$?
	fi
	return "$rc"
}

# ---- the walk

RAN=0
SKIPPED=0
for l in "${STEPS[@]}"; do
	head=${l%%"$TAB"*}
	kind=${head%% *}
	name=${head#* }
	cmd=${l#*"$TAB"}
	if [ "$kind" = skip ]; then
		SKIPPED=$((SKIPPED + 1))
		echo "$MODE: $name skipped: not applicable"
		continue
	fi
	if [ "$LIST" = 1 ]; then
		RAN=$((RAN + 1))
		echo "$MODE: $name would run: $cmd"
		continue
	fi
	start=$SECONDS
	rc=0
	case "$cmd" in
	tests) run_step "$name" step_tests || rc=$? ;;
	"go vet") run_step "$name" step_vet || rc=$? ;;
	"golangci-lint run") run_step "$name" step_lint || rc=$? ;;
	suites)
		if [ "$MODE" = verify ]; then
			run_step "$name" step_suites || rc=$?
		else
			echo "check: $name is the push tier's step and cannot run in the commit gate" >&2
			rc=1
		fi
		;;
	"make deploy-e2e") run_step "$name" step_deploy_e2e || rc=$? ;;
	*) run_step "$name" step_words "$cmd" || rc=$? ;;
	esac
	if [ "$rc" -ne 0 ]; then
		echo "$MODE: $name FAILED"
		if [ -n "$LOGDIR" ]; then
			if [ "$STREAM" = 1 ]; then
				echo "$MODE: log: $LOGDIR/$name.log (the output is above)"
			else
				echo "$MODE: log: $LOGDIR/$name.log (last 20 lines)"
				if [ -f "$LOGDIR/$name.log" ]; then tail -n 20 "$LOGDIR/$name.log"; fi
			fi
		fi
		echo "$MODE: FAILED $name"
		exit 1
	fi
	RAN=$((RAN + 1))
	echo "$MODE: $name ok ($((SECONDS - start)) s)"
done

WHAT="base $SHORT, $NPATHS changed paths"
[ "$FULL" = 0 ] || WHAT="every tracked path, $NPATHS paths"
if [ "$LIST" = 1 ]; then
	echo "$MODE: $RAN steps selected, $SKIPPED skipped: not applicable ($WHAT; $SUMMARY_TESTS); --list ran nothing"
	exit 0
fi
[ -z "$LOGDIR" ] || rm -rf "$LOGDIR"
echo "$MODE: $RAN steps ran, $SKIPPED skipped: not applicable ($WHAT; $SUMMARY_TESTS)"
echo "$MODE: OK"
