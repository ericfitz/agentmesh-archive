#!/usr/bin/env bash
# check-gates-signal-selftest.sh: proves scripts/check-gates-selftest.sh stops on SIGTERM, SIGINT, SIGHUP and
# SIGALRM (the 5400 s bound of scripts/pre-push.sh is a perl alarm; issue #72, review finding 1): the
# foreground child is terminated, the script exits 143, 130, 129 or 142 within a few seconds, and its temporary
# directory (`check-gates-selftest.*` under TMPDIR) is removed. Two paths, eight cases:
#   in-place   the server group runs on the host (CHECK_GATES_SELFTEST_IN_PLACE=1, the seam for this test) through
#              the snapshot path; the child is a sleep under a fake `make check-gates` in the throwaway repository;
#   container  the launcher takes the container path (CHECK_GATES_SELFTEST_OS=Darwin); scripts/verify-linux.sh of
#              the fake repository records its pid, sleeps and, on TERM, records that its cleanup ran: the
#              supervisor's TERM must reach it and it must be gone when the script exits.
# The real script runs in a throwaway repository. A fake `docker` first on PATH records its calls; the real daemon
# is never contacted. A background job ignores SIGINT, so perl restores it before exec (a terminal's ^C reaches the
# script with the default action); the ALRM case runs under the same `alarm; exec` wrapper as pre-push.sh.
# Prints `cases: N passed: N failed: N`; exit 1 on a failure.
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)
SRC=${CHECK_GATES_SIGNAL_SELFTEST_SCRIPT:-$ROOT/scripts/check-gates-selftest.sh} # the seam lets the regression run against an older script
[ -f "$SRC" ] || { echo "check-gates-signal-selftest: $SRC does not exist" >&2; exit 2; }
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@example.com GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@example.com

TMP=$(mktemp -d "${TMPDIR:-/tmp}/check-gates-signal-selftest.XXXXXX")
trap 'rm -rf "$TMP"' EXIT
FAKE=$TMP/root
mkdir -p "$FAKE/scripts/lib" "$FAKE/internal/dbtest" "$TMP/bin"
cp "$SRC" "$FAKE/scripts/check-gates-selftest.sh"
cp "$ROOT/scripts/lib/snapshot.sh" "$FAKE/scripts/lib/snapshot.sh"
# the planner the script builds at start (it selects blocks and checks their rows; the module is the standard library only)
mkdir -p "$FAKE/tools/pkgsets"
for f in "$ROOT"/tools/pkgsets/*.go; do
  case "$f" in *_test.go) ;; *) cp "$f" "$FAKE/tools/pkgsets/" ;; esac
done
printf 'module github.com/ericfitz/agentmesh\n\ngo 1.27\n' >"$FAKE/go.mod"
# the fake container runner: records its pid, sleeps, and on TERM records that its cleanup ran
cat >"$FAKE/scripts/verify-linux.sh" <<'FAKEVL'
#!/usr/bin/env bash
echo "$$" >"$FAKE_PID"
# like verify-linux.sh's cleanup: ignore further signals, then run a child of its own (here a perl sleep that
# resets TERM to its default, so a TERM sent to it would kill it) and record that the child finished
trap 'trap "" TERM; if perl -e '"'"'$SIG{TERM} = "DEFAULT"; sleep 2'"'"'; then echo finished >"$FAKE_VL_CHILD"; fi; echo cleaned >"$FAKE_VL_CLEANED"; exit 143' TERM
sleep 300 &
wait
FAKEVL
printf '%s\n' 'package dbtest' 'func f() { t.Fatalf("%v", err) }' >"$FAKE/internal/dbtest/dbtest.go"
# shellcheck disable=SC2016 # the dollars are for make and sh
printf 'VACUUM_MIN_VERSION := 0.0.0\ncheck-gates:\n\techo $$$$ >"$$FAKE_PID"; exec sleep 300\n' >"$FAKE/Makefile"
# shellcheck disable=SC2016 # the dollars are for the fake's own sh
printf '%s\n' '#!/bin/sh' 'echo "$*" >>"$FAKE_DOCKER_LOG"' 'exit 0' >"$TMP/bin/docker"
chmod +x "$TMP/bin/docker"
git -C "$FAKE" init -q -b main
git -C "$FAKE" add -A
git -C "$FAKE" commit -q -m base

PASSED=0 FAILED=0 NAMES=""
for mode in in-place container; do
for sig in TERM INT HUP ALRM; do
  case $sig in
    TERM) want=143 ;;
    INT) want=130 ;;
    HUP) want=129 ;;
    ALRM) want=142 ;;
  esac
  name=$mode-$sig
  problems=""
  pidfile=$TMP/pid-$name
  cleaned=$TMP/cleaned-$name
  finished=$TMP/finished-$name
  dlog=$TMP/docker-$name.log
  tdir=$TMP/tmpdir-$name
  rm -f "$pidfile" "$cleaned" "$finished"
  mkdir -p "$tdir"
  : >"$dlog"
  alarm=0
  [ "$sig" = ALRM ] && alarm=6
  if [ "$mode" = in-place ]; then
    modeenv=(CHECK_GATES_SELFTEST_IN_PLACE=1)
  else
    modeenv=(CHECK_GATES_SELFTEST_OS=Darwin)
  fi
  RC=0
  # shellcheck disable=SC2016 # perl code
  (cd "$FAKE" && exec env FAKE_PID="$pidfile" FAKE_VL_CLEANED="$cleaned" FAKE_VL_CHILD="$finished" FAKE_DOCKER_LOG="$dlog" PATH="$TMP/bin:$PATH" TMPDIR="$tdir" "${modeenv[@]}" perl -e '$SIG{INT} = "DEFAULT"; my $a = shift; alarm $a if $a; exec @ARGV' "$alarm" bash scripts/check-gates-selftest.sh HEAD --full) >"$TMP/out-$name" 2>&1 &
  runpid=$!
  n=0
  until [ -s "$pidfile" ]; do
    n=$((n + 1))
    if [ "$n" -gt 100 ]; then problems="$problems; the fake child never started"; break; fi
    sleep 0.1
  done
  child=$(cat "$pidfile" 2>/dev/null || true)
  [ "$sig" = ALRM ] || kill -"$sig" "$runpid" 2>/dev/null || true
  n=0
  while kill -0 "$runpid" 2>/dev/null; do
    n=$((n + 1))
    if [ "$n" -gt 150 ]; then problems="$problems; still running 15 s after SIG$sig"; kill -KILL "$runpid" 2>/dev/null || true; break; fi
    sleep 0.1
  done
  wait "$runpid" 2>/dev/null || RC=$?
  [ "$RC" = "$want" ] || problems="$problems; exit $RC, want $want"
  if [ -n "$child" ] && kill -0 "$child" 2>/dev/null; then
    problems="$problems; the foreground child $child was left running"
    kill -KILL "$child" 2>/dev/null || true
  fi
  [ -z "$(find "$tdir" -mindepth 1 -maxdepth 1 -name 'check-gates-selftest.*')" ] || problems="$problems; the temporary directory was left behind: $(find "$tdir" -mindepth 1 -maxdepth 1 | head -n 1)"
  if [ "$mode" = container ]; then
    [ -e "$cleaned" ] || problems="$problems; the container runner's cleanup did not run (it got no TERM)"
    [ -e "$finished" ] || problems="$problems; a command of the runner's cleanup was killed before it finished (the supervisor signalled it)"
  fi
  if [ -z "$problems" ]; then
    PASSED=$((PASSED + 1))
  else
    FAILED=$((FAILED + 1))
    NAMES="$NAMES
  $name$problems"
  fi
done
done
echo "cases: $((PASSED + FAILED)) passed: $PASSED failed: $FAILED"
if [ "$FAILED" -ne 0 ]; then
  echo "failed:$NAMES"
  exit 1
fi
