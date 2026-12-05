#!/usr/bin/env bash
# gate.sh check [--base REV] [--list] [--stream]: the commit gate (make check; ADR 0030, Eric's decisions
# 8, 10 and 11 of 2026-12-04). One driver over the applicability table of tools/pkgsets/gates.go: it asks
# `go run ./tools/pkgsets plan -gate check` which steps the change selects, runs those in table order and
# prints `skipped: not applicable` for the rest.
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
# `suite` lines of the plan are the push tier's and never run here. A selected `tests` step fails when
# both lists are empty, when Docker is missing for a list that is not empty, and when the output has no
# `ok` line for a named package that has test files.
#
# A step's output goes to <state dir>/logs/gate/<pid>/<step>.log only; --stream (VERBOSE=1 in make) also
# copies it to standard output as it comes (tee). A failed step prints that path and the last 20 lines of the
# log and ends the run. A pass removes the log directory; a failed
# run's directory is kept (nothing prunes it: delete old <pid> directories by hand), and a reused process id's
# stale logs are cleared when the first step starts.
#
# Exit codes: 0 every selected step passed (or --list); 1 a step failed, a path is covered by no row, the
# plan could not be computed, or nothing changed; 2 usage, BASE is not a commit, or there is no merge-base.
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
export CGO_ENABLED=0

usage() {
	echo "usage: gate.sh check [--base REV] [--list] [--stream]" >&2
	exit 2
}

[ $# -ge 1 ] && [ "$1" = check ] || usage
shift
BASE_ARG=
LIST=0
STREAM=0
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
	*) usage ;;
	esac
done

# ---- the base and the change

case "$BASE_ARG" in
-*)
	echo "check: BASE=$BASE_ARG is not a commit (a revision cannot start with -)" >&2
	exit 2
	;;
esac
if [ -n "$BASE_ARG" ]; then
	BASE=$(git rev-parse --verify --quiet "$BASE_ARG^{commit}") || {
		echo "check: BASE=$BASE_ARG is not a commit" >&2
		exit 2
	}
else
	BASE=$(git merge-base HEAD origin/main 2>/dev/null) || {
		echo "check: no merge-base of HEAD and origin/main (name a base: make check BASE=<rev>)" >&2
		exit 2
	}
fi
SHORT=$(git rev-parse --short "$BASE")

WORK=$(mktemp -d "${TMPDIR:-/tmp}/gate.XXXXXX")
LOGDIR=
cleanup() { rm -rf "$WORK"; }
trap cleanup EXIT

git -c core.quotepath=off diff --no-renames --name-only "$BASE" >"$WORK/diff.paths" || {
	echo "check: git diff against $SHORT failed" >&2
	exit 2
}
git -c core.quotepath=off ls-files -o --exclude-standard >"$WORK/untracked.paths" || {
	echo "check: git ls-files -o failed" >&2
	exit 2
}
sort -u "$WORK/diff.paths" "$WORK/untracked.paths" | sed '/^$/d' >"$WORK/paths"
NPATHS=$(wc -l <"$WORK/paths" | tr -d ' ')
if [ "$NPATHS" -eq 0 ]; then
	echo "check: nothing changed between $SHORT and the working tree (name a base: make check BASE=<rev>)"
	exit 1
fi

# ---- the plan

PLAN_ARGS=(run ./tools/pkgsets plan -gate check)
if git cat-file -e "$BASE:Makefile" 2>/dev/null; then
	git show "$BASE:Makefile" >"$WORK/Makefile.base"
	PLAN_ARGS+=(-old-makefile "$WORK/Makefile.base")
fi
plan_rc=0
go "${PLAN_ARGS[@]}" <"$WORK/paths" >"$WORK/plan" 2>"$WORK/plan.err" || plan_rc=$?
if [ "$plan_rc" -ne 0 ]; then
	if grep -q '^uncovered ' "$WORK/plan"; then
		while IFS= read -r l; do
			case "$l" in
			uncovered\ *) echo "check: FAILED: no gate covers ${l#uncovered } (add it to a row of tools/pkgsets/gates.go, or ignore it)" ;;
			esac
		done <"$WORK/plan"
		exit 1
	fi
	cat "$WORK/plan.err"
	echo "check: plan failed (go run ./tools/pkgsets plan exited $plan_rc)"
	echo "check: FAILED plan"
	exit 1
fi

TAB=$(printf '\t')
NATIVE=()
LINUX=()
STEPS=()
while IFS= read -r l; do
	case "$l" in
	"") ;;
	run\ * | skip\ *) STEPS+=("$l") ;;
	suite\ *) ;;
	native\ *)
		read -r _ pkg _ <<<"$l"
		NATIVE+=("$pkg")
		;;
	linux\ *)
		read -r _ pkg _ <<<"$l"
		LINUX+=("$pkg")
		;;
	*)
		echo "check: the plan has a line of an unknown kind: $l"
		echo "check: FAILED plan"
		exit 1
		;;
	esac
done <"$WORK/plan"
if [ "${#STEPS[@]}" -eq 0 ]; then
	echo "check: the plan holds no step (an empty plan is a failure, not a pass)"
	echo "check: FAILED plan"
	exit 1
fi

SUMMARY_TESTS="tests: ${#NATIVE[@]} native, ${#LINUX[@]} linux packages"

# ---- helpers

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

union() { printf '%s\n' "$@" | sort -u; }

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

step_tests() {
	local u=() p out
	if [ $((${#NATIVE[@]} + ${#LINUX[@]})) -eq 0 ]; then
		echo "tests: selected, but the plan names no package (an empty selection is a failure, not a pass)"
		return 1
	fi
	out="$WORK/tests.out"
	if [ "$(host_os)" = linux ]; then
		while IFS= read -r p; do u+=("$p"); done < <(union ${NATIVE[@]+"${NATIVE[@]}"} ${LINUX[@]+"${LINUX[@]}"})
		run_capture "$out" go test "${u[@]}" || return $?
		need_ok "$out" linux "${u[@]}" || return 1
		return 0
	fi
	if [ "${#NATIVE[@]}" -gt 0 ]; then
		run_capture "$out" go test "${NATIVE[@]}" || return $?
		need_ok "$out" "$(host_os)" "${NATIVE[@]}" || return 1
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
		echo "check: $name skipped: not applicable"
		continue
	fi
	if [ "$LIST" = 1 ]; then
		RAN=$((RAN + 1))
		echo "check: $name would run: $cmd"
		continue
	fi
	start=$SECONDS
	rc=0
	case "$cmd" in
	tests) run_step "$name" step_tests || rc=$? ;;
	"go vet") run_step "$name" step_vet || rc=$? ;;
	"golangci-lint run") run_step "$name" step_lint || rc=$? ;;
	suites)
		echo "check: $name is the push tier's step and cannot run in the commit gate" >&2
		rc=1
		;;
	*) run_step "$name" step_words "$cmd" || rc=$? ;;
	esac
	if [ "$rc" -ne 0 ]; then
		echo "check: $name FAILED"
		if [ -n "$LOGDIR" ]; then
			echo "check: log: $LOGDIR/$name.log (last 20 lines)"
			if [ -f "$LOGDIR/$name.log" ]; then tail -n 20 "$LOGDIR/$name.log"; fi
		fi
		echo "check: FAILED $name"
		exit 1
	fi
	RAN=$((RAN + 1))
	echo "check: $name ok ($((SECONDS - start)) s)"
done

if [ "$LIST" = 1 ]; then
	echo "check: $RAN steps selected, $SKIPPED skipped: not applicable (base $SHORT, $NPATHS changed paths; $SUMMARY_TESTS); --list ran nothing"
	exit 0
fi
[ -z "$LOGDIR" ] || rm -rf "$LOGDIR"
echo "check: $RAN steps ran, $SKIPPED skipped: not applicable (base $SHORT, $NPATHS changed paths; $SUMMARY_TESTS)"
echo "check: OK"
