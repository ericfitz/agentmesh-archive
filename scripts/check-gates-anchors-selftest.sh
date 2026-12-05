#!/usr/bin/env bash
# check-gates-anchors-selftest.sh: proves the anchor-only mode of scripts/check-gates-selftest.sh (issue #87):
# `check-gates-selftest.sh --anchors-only` checks that every mutation anchor occurs exactly once in the
# working tree and runs nothing else. The script under test is the working tree's copy, run inside a
# throwaway clone of the repository (committed there, so a restore keeps it and `git status --porcelain`
# starts empty). Fakes of go, make and docker come first on PATH; they log their arguments and exit 97, so
# any command the mode runs shows as a non-empty log. Each case changes the clone (uncommitted), runs the
# mode and restores the clone. Nothing outside the clone and one mktemp directory is touched.
# The snapshot cases (Task 7.1 of plan 3) run the launcher in the clone with CHECK_GATES_SELFTEST_IN_PLACE=1 and a
# fake `make` first on PATH that records what the directory of `make -C DIR` is (its repository state, its first
# README line, the worktrees of DIR and of the clone), and, for the container path, a fake scripts/verify-linux.sh
# that records its calls.
# Prints `cases: N passed: N failed: N`; exit 1 on a failure.
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)
SRC=${CHECK_GATES_ANCHORS_SELFTEST_SCRIPT:-$ROOT/scripts/check-gates-selftest.sh}
[ -f "$SRC" ] || { echo "check-gates-anchors-selftest: $SRC does not exist" >&2; exit 2; }
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
unset AGENTMESH_GATE_BASE

TMP=$(mktemp -d "${TMPDIR:-/tmp}/check-gates-anchors-selftest.XXXXXX")
trap 'rm -rf "$TMP"' EXIT
CLONE=$TMP/clone
FAKES=$TMP/bin
FAKELOG=$TMP/fakes.log
mkdir -p "$FAKES"
: >"$FAKELOG"
for tool in go make docker; do
  # shellcheck disable=SC2016 # the dollars are for the fake's own sh
  printf '%s\n' '#!/bin/sh' 'echo "'"$tool"' $*" >>"$FAKE_LOG"' 'exit 97' >"$FAKES/$tool"
  chmod +x "$FAKES/$tool"
done
# the go commands the script runs for itself, whatever the mode, are the build of tools/pkgsets (it selects the
# blocks and checks their rows) and the `go env GOMOD` of that tool's own start: the fake hands them to the real go and
# logs everything else
REAL_GO=$(command -v go)
# shellcheck disable=SC2016 # the dollars are for the fake's own sh
printf '%s\n' '#!/bin/sh' 'case "$*" in "build -o "*" ./tools/pkgsets" | "env GOMOD") exec "'"$REAL_GO"'" "$@" ;; esac' 'echo "go $*" >>"$FAKE_LOG"' 'exit 97' >"$FAKES/go"

git clone -q "$ROOT" "$CLONE"
cp "$SRC" "$CLONE/scripts/check-gates-selftest.sh"
# the library the script sources (the clone is of HEAD, which may not hold it yet) and every other script it runs
mkdir -p "$CLONE/scripts/lib"
cp "$ROOT/scripts/lib/snapshot.sh" "$CLONE/scripts/lib/snapshot.sh"
cp "$ROOT/scripts/verify-linux.sh" "$CLONE/scripts/verify-linux.sh"
# the planner the script builds, as it is in the working tree (the clone is of HEAD)
mkdir -p "$CLONE/tools/pkgsets"
for f in "$ROOT"/tools/pkgsets/*.go; do
  case "$f" in *_test.go) ;; *) cp "$f" "$CLONE/tools/pkgsets/" ;; esac
done
if [ -n "$(git -C "$CLONE" status --porcelain)" ]; then
  git -C "$CLONE" add -A
  git -C "$CLONE" -c user.name=selftest -c user.email=selftest@localhost -c commit.gpgsign=false commit -qm script
fi
[ -z "$(git -C "$CLONE" status --porcelain)" ] || { echo "check-gates-anchors-selftest: the clone is dirty after the setup" >&2; exit 2; }

OUT=$TMP/out ERR=$TMP/err
RC=0
# run_mode [ARG...]: run the mode in the clone; sets RC; OUT and ERR hold the streams.
run_mode() {
  RC=0
  (cd "$CLONE" && env FAKE_LOG="$FAKELOG" PATH="$FAKES:$PATH" bash scripts/check-gates-selftest.sh "$@") >"$OUT" 2>"$ERR" || RC=$?
}
restore() { git -C "$CLONE" checkout -q -- . && git -C "$CLONE" clean -fdq; }
all() { cat "$OUT" "$ERR"; }
last() { tail -n 1 "$OUT"; }

# The snapshot cases. SNAPFAKES holds a fake make for `make -C DIR TARGET`: it records the state of DIR in SNAPLOG
# and prints what block gen-stray-file wants to see, so the block passes.
SNAPFAKES=$TMP/bin-snap
SNAPLOG=$TMP/snap.log
SNAPTMP=$TMP/snaptmp
mkdir -p "$SNAPFAKES" "$SNAPTMP"
cat >"$SNAPFAKES/make" <<'FAKE'
#!/bin/sh
dir=
[ "$1" = -C ] && dir=$2
{
  echo "make $*"
  echo "repo=$(git -C "$dir" rev-parse --is-inside-work-tree 2>&1 | head -n 1)"
  echo "hooks=$(git -C "$dir" config core.hooksPath 2>&1)"
  echo "head=$(git -C "$dir" log --format=%s -1 2>&1)"
  echo "worktrees=$(git -C "$dir" worktree list 2>&1 | wc -l | tr -d ' ')"
  echo "mainworktrees=$(git -C "$CLONE" worktree list 2>&1 | wc -l | tr -d ' ')"
  echo "readme=$(head -n 1 "$dir/README.md")"
  echo "leak=$(env | grep -c '^CHECK_GATES_SELFTEST_')"
} >>"$SNAP_LOG"
echo '?? internal/gen/stray.go'
exit 1
FAKE
chmod +x "$SNAPFAKES/make"
# run_snap ARG...: the launcher in the clone, the server group in place, TMPDIR a directory of ours (so a
# leftover temporary directory shows); sets RC.
run_snap() {
  RC=0
  : >"$SNAPLOG"
  (cd "$CLONE" && env FAKE_LOG="$FAKELOG" SNAP_LOG="$SNAPLOG" CLONE="$CLONE" TMPDIR="$SNAPTMP" CHECK_GATES_SELFTEST_IN_PLACE=1 \
    PATH="$SNAPFAKES:$FAKES:$PATH" bash scripts/check-gates-selftest.sh "$@") >"$OUT" 2>"$ERR" || RC=$?
}
want_snap() { grep -qxF -- "$1" "$SNAPLOG" || problems="$problems; the fake make did not record '$1': $(tr '\n' ' ' <"$SNAPLOG" | cut -c 1-300)"; }
no_leftovers() { [ -z "$(find "$SNAPTMP" -mindepth 1 -maxdepth 1 2>/dev/null)" ] || problems="$problems; left in TMPDIR: $(find "$SNAPTMP" -mindepth 1 -maxdepth 1 | head -n 2 | tr '\n' ' ')"; }

PASSED=0 FAILED=0 NAMES=""
problems=""
# case_end NAME: record the case and restore the clone.
case_end() {
  if [ -z "$problems" ]; then
    PASSED=$((PASSED + 1))
  else
    FAILED=$((FAILED + 1))
    NAMES="$NAMES
  $1$problems"
  fi
  problems=""
  restore
}
want_rc() { [ "$RC" = "$1" ] || problems="$problems; exit $RC, want $1"; }
want_text() { all | grep -qF -- "$1" || problems="$problems; output lacks '$1': $(all | tail -n 3 | tr '\n' ' ')"; }
want_failed_line() { last | grep -q '^check-gates-selftest: anchors FAILED' || problems="$problems; last line is '$(last)'"; }

DECIDE=internal/core/access/decide.go

# clean
: >"$FAKELOG"
run_mode --anchors-only
want_rc 0
if [[ "$(last)" =~ ^check-gates-selftest:\ anchors\ OK\ \(([0-9]+)\ checked\)$ ]]; then
  [ "${BASH_REMATCH[1]}" -ge 100 ] || problems="$problems; only ${BASH_REMATCH[1]} anchors checked, want at least 100"
else
  problems="$problems; last line is '$(last)'"
fi
[ ! -s "$FAKELOG" ] || problems="$problems; the mode ran a command: $(head -n 2 "$FAKELOG" | tr '\n' ' ')"
[ -z "$(git -C "$CLONE" status --porcelain)" ] || problems="$problems; the mode changed the clone"
[ "$(git -C "$CLONE" worktree list | wc -l | tr -d ' ')" = 1 ] || problems="$problems; a worktree was left behind"
case_end clean

# edit-survives: a working-tree edit is neither lost nor reverted
printf '// note\n' >>"$CLONE/$DECIDE"
run_mode --anchors-only
want_rc 0
[ "$(tail -n 1 "$CLONE/$DECIDE")" = '// note' ] || problems="$problems; the edit did not survive the run"
case_end edit-survives

# anchor-twice
printf '// if !p.Admin {\n' >>"$CLONE/$DECIDE"
run_mode --anchors-only
want_rc 1
want_text admin-flag-ignored
want_text "occurs 2 times (want 1) in $DECIDE"
want_failed_line
case_end anchor-twice

# anchor-absent
perl -pi -e 's/if !p\.Admin \{/if !p.IsAdmin {/' "$CLONE/$DECIDE"
run_mode --anchors-only
want_rc 1
want_text 'occurs 0 times (want 1)'
want_failed_line
case_end anchor-absent

# multi-line-twice
# shellcheck disable=SC2016 # the lines are literal Arazzo text
printf '%s\n' \
  '          - condition: $response.body#/token_type == "Bearer"' \
  '        outputs:' \
  '          access_token: $response.body#/access_token' \
  '          expires_in: $response.body#/expires_in' >>"$CLONE/api/arazzo.yaml"
run_mode --anchors-only
want_rc 1
want_text arazzo-criteria-fire
want_text 'occurs 2 times'
case_end multi-line-twice

# file-gone
rm "$CLONE/internal/arazzotest/testdata/refuse-operation-path.arazzo.yaml"
run_mode --anchors-only
want_rc 1
want_text arazzo-refusal-fixture-missing
case_end file-gone

# spec-scope-twice
printf '      operationId: listChannels\n' >>"$CLONE/api/openapi.yaml"
run_mode --anchors-only
want_rc 1
want_text summary-missing
case_end spec-scope-twice

# usage
run_mode --anchors-only extra
want_rc 2
grep -qF 'usage:' "$ERR" || problems="$problems; standard error lacks 'usage:'"
case_end usage

# only-unknown-label: exit 2, standard error names the label and lists the real ones
run_mode --only no-such-block
want_rc 2
grep -qF "check-gates-selftest: unknown block 'no-such-block'" "$ERR" || problems="$problems; standard error lacks the unknown-block message"
grep -qF 'gen-stray-file' "$ERR" || problems="$problems; standard error does not list the labels"
[ ! -s "$FAKELOG" ] || problems="$problems; a command ran: $(head -n 1 "$FAKELOG")"
case_end only-unknown-label

# only-with-anchors: exit 2
run_mode --anchors-only --only gen-stray-file
want_rc 2
grep -qF 'usage:' "$ERR" || problems="$problems; standard error lacks 'usage:'"
case_end only-with-anchors

# only-runs-one: only the named block's label is in the log (the fakes make every command fail, so the
# block reports its problems; the point is which blocks ran)
RC=0
(cd "$CLONE" && env FAKE_LOG="$FAKELOG" CHECK_GATES_SELFTEST_IN_PLACE=1 PATH="$FAKES:$PATH" bash scripts/check-gates-selftest.sh --only gen-stray-file) >"$OUT" 2>"$ERR" || RC=$?
want_text 'FAIL gen-stray-file'
others=$(all | grep -E '^selftest: (ok|FAIL) ' | grep -vF 'gen-stray-file' || true)
[ -z "$others" ] || problems="$problems; another block's label is in the log: $(printf '%s' "$others" | tail -n 3 | tr '\n' ' ')"
[ "$(last)" = 'check-gates-selftest: FAILED (1 of '"$(rg -c '^	"[a-z0-9-]+ block_' "$CLONE/scripts/check-gates-selftest.sh")"' blocks)' ] || problems="$problems; last line is '$(last)'"
case_end only-runs-one

# no-tests-is-a-failure: a go whose test run reports no tests fails the block with "no test ran"
# (a fake go for this case: `go test` prints the package line of an empty selection and exits 0)
NT=$TMP/bin-notest
mkdir -p "$NT"
# shellcheck disable=SC2016 # the dollar is for the fake's own sh
printf '%s\n' '#!/bin/sh' 'case "$*" in "build -o "*" ./tools/pkgsets" | "env GOMOD") exec "'"$REAL_GO"'" "$@" ;; esac' 'case "$1" in test) echo "ok  	example.com/pkg	0.01s [no tests to run]"; exit 0;; *) exit 97;; esac' >"$NT/go"
chmod +x "$NT/go"
RC=0
(cd "$CLONE" && env FAKE_LOG="$FAKELOG" CHECK_GATES_SELFTEST_IN_PLACE=1 PATH="$NT:$FAKES:$PATH" bash scripts/check-gates-selftest.sh --only acl-check-removed) >"$OUT" 2>"$ERR" || RC=$?
want_rc 1
want_text 'selftest: FAIL acl-check-removed: no test ran'
case_end no-tests-is-a-failure

# snapshot-is-the-commit: the tree under test is the commit's, not the working tree's
readme=$(head -n 1 "$CLONE/README.md")
echo "uncommitted edit" >"$CLONE/README.md"
run_snap --only gen-stray-file
want_rc 0
want_snap "readme=$readme"
want_snap 'head=snapshot'
want_snap 'repo=true'
[ "$(head -n 1 "$CLONE/README.md")" = "uncommitted edit" ] || problems="$problems; the run touched the working tree"
no_leftovers
case_end snapshot-is-the-commit

# snapshot-runs-the-commits-driver: a marker line in the working tree's copy of the script, not committed, does not
# run (the marker sits where only the snapshot copy gets to: after the launcher has exited); once committed it does
perl -0pi -e 's/\nran=0\n/\necho DRIVER-MARKER\nran=0\n/' "$CLONE/scripts/check-gates-selftest.sh"
grep -qxF 'echo DRIVER-MARKER' "$CLONE/scripts/check-gates-selftest.sh" || problems="$problems; the marker was not inserted"
run_snap --only gen-stray-file
want_rc 0
! grep -qF DRIVER-MARKER "$OUT" "$ERR" || problems="$problems; the working tree's uncommitted driver ran"
git -C "$CLONE" -c user.name=selftest -c user.email=selftest@localhost -c commit.gpgsign=false commit -q --allow-empty -am marker
run_snap --only gen-stray-file
want_rc 0
want_text DRIVER-MARKER
git -C "$CLONE" reset -q --hard HEAD~1
case_end snapshot-runs-the-commits-driver

# snapshot-refuses-old-driver: a commit whose script lacks the snapshot driver is exit 2
sed -i.bak 's/CHECK_GATES_SELFTEST_SNAPSHOT/CHECK_GATES_SELFTEST_OLD/g' "$CLONE/scripts/check-gates-selftest.sh"
rm -f "$CLONE/scripts/check-gates-selftest.sh.bak"
git -C "$CLONE" -c user.name=selftest -c user.email=selftest@localhost -c commit.gpgsign=false commit -q --allow-empty -am old-driver
oldsha=$(git -C "$CLONE" rev-parse HEAD)
cp "$SRC" "$CLONE/scripts/check-gates-selftest.sh"
run_snap --only gen-stray-file
want_rc 2
grep -qF "check-gates-selftest: $oldsha predates the snapshot driver" "$ERR" || problems="$problems; standard error lacks the predates message: $(head -c 300 "$ERR")"
[ ! -s "$SNAPLOG" ] || problems="$problems; a block ran"
no_leftovers
git -C "$CLONE" reset -q --hard HEAD~1
case_end snapshot-refuses-old-driver

# snapshot-anchors-sees-the-edit: the anchors mode snapshots the working tree (an uncommitted edit of a tracked
# file is seen), writes no ref and no worktree and leaves no temporary directory
printf '// if !p.Admin {\n' >>"$CLONE/$DECIDE"
(cd "$CLONE" && env TMPDIR="$SNAPTMP" FAKE_LOG="$FAKELOG" PATH="$FAKES:$PATH" bash scripts/check-gates-selftest.sh --anchors-only) >"$OUT" 2>"$ERR" || RC=$?
want_rc 1
want_text "occurs 2 times (want 1) in $DECIDE"
want_failed_line
[ -z "$(git -C "$CLONE" stash list)" ] || problems="$problems; a stash was written"
[ "$(git -C "$CLONE" worktree list | wc -l | tr -d ' ')" = 1 ] || problems="$problems; a worktree was made"
no_leftovers
case_end snapshot-anchors-sees-the-edit

# snapshot-leaves-no-worktree: one worktree line during (the fake make asks) and after a run, the clone's
# repository never has the snapshot as a worktree
run_snap --only gen-stray-file
want_rc 0
want_snap 'worktrees=1'
want_snap 'mainworktrees=1'
[ "$(git -C "$CLONE" worktree list | wc -l | tr -d ' ')" = 1 ] || problems="$problems; a worktree was left behind"
no_leftovers
case_end snapshot-leaves-no-worktree

# snapshot-refuses-thinned-archive: an export-ignore attribute makes the archive smaller than the commit's tree
printf 'README.md export-ignore\n' >>"$CLONE/.git/info/attributes"
run_snap --only gen-stray-file
want_rc 2
grep -qF 'differs from its tree' "$ERR" || problems="$problems; standard error lacks the difference message: $(head -c 300 "$ERR")"
grep -qF 'README.md' "$ERR" || problems="$problems; standard error does not name the first difference"
[ ! -s "$SNAPLOG" ] || problems="$problems; a block ran"
(cd "$CLONE" && env TMPDIR="$SNAPTMP" FAKE_LOG="$FAKELOG" PATH="$FAKES:$PATH" bash scripts/check-gates-selftest.sh --anchors-only) >"$OUT" 2>"$ERR" && RC=0 || RC=$?
want_rc 2
no_leftovers
rm -f "$CLONE/.git/info/attributes"
case_end snapshot-refuses-thinned-archive

# snapshot-sets-hooks-path
run_snap --only gen-stray-file
want_rc 0
want_snap 'hooks=.githooks'
case_end snapshot-sets-hooks-path

# snapshot-env-does-not-leak: what the launcher sets for the snapshot copy is not in the environment of a block's
# commands (`make verify FULL=1` runs `make anchors-check`, this script again, which would refuse it)
run_snap --only gen-stray-file
want_rc 0
want_snap 'leak=0'
case_end snapshot-env-does-not-leak

# block-in-no-group: a table row with no group, or with two, is exit 2 before anything runs
sed -i.bak 's/^\t"skip-in-wiring block_skip_in_wiring uncovered server"$/\t"skip-in-wiring block_skip_in_wiring uncovered"/' "$CLONE/scripts/check-gates-selftest.sh"
rm -f "$CLONE/scripts/check-gates-selftest.sh.bak"
run_snap --only gen-stray-file
want_rc 2
grep -qF 'check-gates-selftest: block skip-in-wiring is in no group' "$ERR" || problems="$problems; standard error lacks the no-group message: $(head -c 300 "$ERR")"
[ ! -s "$SNAPLOG" ] || problems="$problems; a block ran"
restore
sed -i.bak 's/^\t"skip-in-wiring block_skip_in_wiring uncovered server"$/\t"skip-in-wiring block_skip_in_wiring uncovered server,host"/' "$CLONE/scripts/check-gates-selftest.sh"
rm -f "$CLONE/scripts/check-gates-selftest.sh.bak"
run_snap --only gen-stray-file
want_rc 2
grep -qF 'check-gates-selftest: block skip-in-wiring is in 2 groups' "$ERR" || problems="$problems; standard error lacks the 2-groups message: $(head -c 300 "$ERR")"
restore
sed -i.bak 's/^\t"skip-in-wiring block_skip_in_wiring uncovered server"$/\t"skip-in-wiring block_skip_in_wiring uncovered nowhere"/' "$CLONE/scripts/check-gates-selftest.sh"
rm -f "$CLONE/scripts/check-gates-selftest.sh.bak"
run_snap --only gen-stray-file
want_rc 2
grep -qF 'is in no group' "$ERR" || problems="$problems; an unknown group name was accepted"
case_end block-in-no-group

# host-only-starts-no-container: on a host that is not Linux, a run of host blocks only never calls verify-linux.sh;
# a run with a server block calls it once, with --tree and --commit (a fake script in the working tree records it)
VLLOG=$TMP/vl.log
cat >"$CLONE/scripts/verify-linux.sh" <<'FAKE'
#!/usr/bin/env bash
echo "$*" >>"$VL_LOG"
exit 0
FAKE
: >"$VLLOG"
(cd "$CLONE" && env VL_LOG="$VLLOG" FAKE_LOG="$FAKELOG" TMPDIR="$SNAPTMP" CHECK_GATES_SELFTEST_OS=Darwin PATH="$SNAPFAKES:$FAKES:$PATH" bash scripts/check-gates-selftest.sh --only ci-gate-negative-fires) >"$OUT" 2>"$ERR" && RC=0 || RC=$?
[ ! -s "$VLLOG" ] || problems="$problems; verify-linux.sh was called for host blocks only: $(head -n 1 "$VLLOG")"
want_text 'ci-gate-negative-fires'
(cd "$CLONE" && env VL_LOG="$VLLOG" FAKE_LOG="$FAKELOG" TMPDIR="$SNAPTMP" CHECK_GATES_SELFTEST_OS=Darwin PATH="$SNAPFAKES:$FAKES:$PATH" bash scripts/check-gates-selftest.sh --only gen-stray-file) >"$OUT" 2>"$ERR" && RC=0 || RC=$?
want_rc 0
[ "$(wc -l <"$VLLOG" | tr -d ' ')" = 1 ] || problems="$problems; verify-linux.sh was called $(wc -l <"$VLLOG" | tr -d ' ') times for one server block"
vacuum=$(sed -n 's/^VACUUM_MIN_VERSION := //p' "$CLONE/Makefile")
grep -q -- "^--tree --commit [0-9a-f]\{40\} --log .* -- bash -c go install \"\$0\" && exec \"\$@\" github.com/daveshanley/vacuum@v$vacuum env CHECK_GATES_SELFTEST_INNER=1 CHECK_GATES_SELFTEST_SNAPSHOT=1 CHECK_GATES_SELFTEST_WT=/tmp/selftest/wt bash scripts/check-gates-selftest.sh --server --only gen-stray-file\$" "$VLLOG" || problems="$problems; the verify-linux.sh arguments are: $(head -n 1 "$VLLOG")"
no_leftovers
case_end host-only-starts-no-container

# only-twice: a second --only is exit 2 (the first one is not silently dropped)
run_snap --only gen-stray-file --only gen-hand-edited
want_rc 2
grep -qF -- '--only given twice' "$ERR" || problems="$problems; standard error lacks the --only message"
[ ! -s "$SNAPLOG" ] || problems="$problems; a block ran"
case_end only-twice

# snapshot-in-a-repository: the snapshot copy refuses a directory that has a .git
RC=0
(cd "$CLONE" && env CHECK_GATES_SELFTEST_SNAPSHOT=1 CHECK_GATES_SELFTEST_INNER=1 PATH="$FAKES:$PATH" bash scripts/check-gates-selftest.sh --server) >"$OUT" 2>"$ERR" || RC=$?
want_rc 2
grep -qF 'has a .git' "$ERR" || problems="$problems; standard error lacks the .git message: $(head -c 300 "$ERR")"
case_end snapshot-in-a-repository

# no-block-selected: a run (or a snapshot copy) that selects no block is exit 2 naming the group and the labels,
# never `OK (0 of N blocks)`
run_snap --host --only gen-stray-file
want_rc 2
grep -qF 'no block is selected (group host, labels gen-stray-file)' "$ERR" || problems="$problems; standard error lacks the no-block message: $(head -c 300 "$ERR")"
! grep -q 'OK' "$OUT" || problems="$problems; the run printed OK"
[ ! -s "$SNAPLOG" ] || problems="$problems; a block ran"
ARCH=$TMP/arch
rm -rf "$ARCH"
mkdir "$ARCH"
git -C "$CLONE" archive HEAD | tar -x -C "$ARCH"
RC=0
(cd "$ARCH" && env CHECK_GATES_SELFTEST_SNAPSHOT=1 CHECK_GATES_SELFTEST_INNER=1 TMPDIR="$SNAPTMP" PATH="$FAKES:$PATH" bash scripts/check-gates-selftest.sh --host --only gen-stray-file) >"$OUT" 2>"$ERR" || RC=$?
want_rc 2
grep -qF 'no block is selected (group host, labels gen-stray-file)' "$ERR" || problems="$problems; the snapshot copy: standard error lacks the no-block message: $(head -c 300 "$ERR")"
no_leftovers
case_end no-block-selected

# seam-notices: an active seam prints one notice line each
run_snap --only gen-stray-file
want_text 'notice: CHECK_GATES_SELFTEST_IN_PLACE is set'
case_end seam-notices

# vacuum-pin-missing: the container path needs the Makefile's VACUUM_MIN_VERSION line: exit 2 naming the Makefile
sed -i.bak '/^VACUUM_MIN_VERSION := /d' "$CLONE/Makefile"
rm -f "$CLONE/Makefile.bak"
git -C "$CLONE" -c user.name=selftest -c user.email=selftest@localhost -c commit.gpgsign=false commit -q -am no-vacuum-pin
(cd "$CLONE" && env VL_LOG="$VLLOG" FAKE_LOG="$FAKELOG" TMPDIR="$SNAPTMP" CHECK_GATES_SELFTEST_OS=Darwin PATH="$SNAPFAKES:$FAKES:$PATH" bash scripts/check-gates-selftest.sh --only gen-stray-file) >"$OUT" 2>"$ERR" && RC=0 || RC=$?
want_rc 2
grep -qF 'VACUUM_MIN_VERSION' "$ERR" || problems="$problems; standard error does not name VACUUM_MIN_VERSION: $(head -c 300 "$ERR")"
grep -qF 'Makefile' "$ERR" || problems="$problems; standard error does not name the Makefile"
no_leftovers
git -C "$CLONE" reset -q --hard HEAD~1
case_end vacuum-pin-missing

# group-exit-2-stays-2: a group that exits 2 (here the container runner refuses) is exit 2 of the run, not FAILED
cat >"$CLONE/scripts/verify-linux.sh" <<'FAKE'
#!/usr/bin/env bash
exit 2
FAKE
(cd "$CLONE" && env FAKE_LOG="$FAKELOG" TMPDIR="$SNAPTMP" CHECK_GATES_SELFTEST_OS=Darwin PATH="$SNAPFAKES:$FAKES:$PATH" bash scripts/check-gates-selftest.sh --only gen-stray-file) >"$OUT" 2>"$ERR" && RC=0 || RC=$?
want_rc 2
want_text 'check-gates-selftest: REFUSED'
no_leftovers
case_end group-exit-2-stays-2

# wt-validated: CHECK_GATES_SELFTEST_WT must be absolute and under /tmp or TMPDIR before anything is removed
mkdir -p "$TMP/wt-victim"
echo keep >"$TMP/wt-victim/file"
for bad in relative/dir "$TMP/wt-victim" /tmp/../etc /tmp; do
  RC=0
  (cd "$ARCH" && env CHECK_GATES_SELFTEST_SNAPSHOT=1 CHECK_GATES_SELFTEST_INNER=1 CHECK_GATES_SELFTEST_WT="$bad" TMPDIR="$SNAPTMP" PATH="$FAKES:$PATH" bash scripts/check-gates-selftest.sh --server --only gen-stray-file) >"$OUT" 2>"$ERR" || RC=$?
  [ "$RC" = 2 ] || problems="$problems; WT=$bad: exit $RC, want 2"
  grep -qF 'CHECK_GATES_SELFTEST_WT must' "$ERR" || problems="$problems; WT=$bad: standard error lacks the message"
done
[ -f "$TMP/wt-victim/file" ] || problems="$problems; a directory outside /tmp and TMPDIR was removed"
no_leftovers
case_end wt-validated

# snapshot-tree-names: snapshot_tree handles a name with a space, a symlink and a name with a newline, and a
# find that fails is exit 2
mkdir -p "$CLONE/odd"
echo a >"$CLONE/odd/with space.txt"
ln -s 'with space.txt' "$CLONE/odd/link"
nl_name=$'odd/line\nbreak.txt'
echo b >"$CLONE/$nl_name"
git -C "$CLONE" add -A
git -C "$CLONE" -c user.name=selftest -c user.email=selftest@localhost -c commit.gpgsign=false commit -q -m odd-names
SD=$TMP/snapdir
rm -rf "$SD"
mkdir "$SD"
RC=0
(cd "$CLONE" && . "$CLONE/scripts/lib/snapshot.sh" && snapshot_tree HEAD "$SD") >"$OUT" 2>"$ERR" || RC=$?
want_rc 0
[ -f "$SD/odd/with space.txt" ] && [ -L "$SD/odd/link" ] && [ -f "$SD/$nl_name" ] || problems="$problems; the odd names are not all in the snapshot: $(head -c 200 "$ERR")"
# a file removed from the extracted tree before the check cannot be simulated; a find that fails can
mkdir -p "$TMP/bin-badfind"
printf '#!/bin/sh\nexit 1\n' >"$TMP/bin-badfind/find"
chmod +x "$TMP/bin-badfind/find"
rm -rf "$SD"
mkdir "$SD"
RC=0
(cd "$CLONE" && PATH="$TMP/bin-badfind:$PATH" && . "$CLONE/scripts/lib/snapshot.sh" && snapshot_tree HEAD "$SD") >"$OUT" 2>"$ERR" || RC=$?
want_rc 2
grep -qF 'find in' "$ERR" || problems="$problems; standard error lacks the find message: $(head -c 200 "$ERR")"
git -C "$CLONE" reset -q --hard HEAD~1
case_end snapshot-tree-names

# ---- the selection of blocks (Task 7.2 of plan 3)
NBLOCKS=$(rg -c '^	"[a-z0-9-]+ block_' "$CLONE/scripts/check-gates-selftest.sh")
commit_all() { git -C "$CLONE" add -A && git -C "$CLONE" -c user.name=selftest -c user.email=selftest@localhost -c commit.gpgsign=false commit -q -m "$1"; }

# select-by-base: a change under internal/gen selects gen-stray-file alone; every other block is reported skipped
# (a path only gen-stray-file declares: the clone's row gets one, in a commit before the probe's, so the diff is the probe alone)
sed -i.bak 's|{Name: "gen-stray-file", Tier: "block", Paths: \[\]string{"internal/gen/\*\*",|{Name: "gen-stray-file", Tier: "block", Paths: []string{"probe-only/**", "internal/gen/**",|' "$CLONE/tools/pkgsets/gates.go"
rm -f "$CLONE/tools/pkgsets/gates.go.bak"
grep -q 'probe-only' "$CLONE/tools/pkgsets/gates.go" || problems="$problems; the clone's row was not edited"
commit_all probe-only-row
mkdir -p "$CLONE/probe-only"
echo probe >"$CLONE/probe-only/x.txt"
commit_all gen-probe
run_snap --base HEAD~1
want_rc 0
want_text 'selftest: ok gen-stray-file'
want_text 'selftest: skipped acl-check-removed: not applicable'
[ "$(last)" = "check-gates-selftest: OK (1 of $NBLOCKS blocks; $((NBLOCKS - 1)) skipped: not applicable)" ] || problems="$problems; last line is '$(last)'"
[ "$(grep -c '^selftest: skipped ' "$OUT")" = "$((NBLOCKS - 1))" ] || problems="$problems; $(grep -c '^selftest: skipped ' "$OUT") skipped lines, want $((NBLOCKS - 1))"
no_leftovers
# AGENTMESH_GATE_BASE is the base when --base is not given
RC=0
: >"$SNAPLOG"
(cd "$CLONE" && env FAKE_LOG="$FAKELOG" SNAP_LOG="$SNAPLOG" CLONE="$CLONE" TMPDIR="$SNAPTMP" CHECK_GATES_SELFTEST_IN_PLACE=1 AGENTMESH_GATE_BASE=HEAD~1 \
  PATH="$SNAPFAKES:$FAKES:$PATH" bash scripts/check-gates-selftest.sh) >"$OUT" 2>"$ERR" || RC=$?
want_rc 0
[ "$(last)" = "check-gates-selftest: OK (1 of $NBLOCKS blocks; $((NBLOCKS - 1)) skipped: not applicable)" ] || problems="$problems; with AGENTMESH_GATE_BASE the last line is '$(last)'"
# the last line counts the blocks of the group that ran: --server on the launcher leaves the three host blocks out
run_snap --server --base HEAD~1
want_rc 0
NHOST=$(rg -c '^	"[a-z0-9-]+ block_[a-z_0-9]+ (un)?covered host"' "$CLONE/scripts/check-gates-selftest.sh")
[ "$(last)" = "check-gates-selftest: OK (1 of $((NBLOCKS - NHOST)) blocks; $((NBLOCKS - NHOST - 1)) skipped: not applicable)" ] || problems="$problems; with --server the last line is '$(last)'"
git -C "$CLONE" reset -q --hard HEAD~2
case_end select-by-base

# select-full: --full hands the container run no --only, and the last line has no counts
cat >"$CLONE/scripts/verify-linux.sh" <<'FAKE'
#!/usr/bin/env bash
echo "$*" >>"$VL_LOG"
exit 0
FAKE
: >"$VLLOG"
(cd "$CLONE" && env VL_LOG="$VLLOG" FAKE_LOG="$FAKELOG" TMPDIR="$SNAPTMP" CHECK_GATES_SELFTEST_OS=Darwin PATH="$SNAPFAKES:$FAKES:$PATH" bash scripts/check-gates-selftest.sh --full --server) >"$OUT" 2>"$ERR" && RC=0 || RC=$?
want_rc 0
grep -q -- ' bash scripts/check-gates-selftest.sh --server$' "$VLLOG" || problems="$problems; the container run was not handed every block: $(cat "$VLLOG" | cut -c 1-300)"
[ "$(last)" = 'check-gates-selftest: OK' ] || problems="$problems; last line is '$(last)'"
! grep -q 'selftest: skipped' "$OUT" || problems="$problems; --full skipped a block"
no_leftovers
case_end select-full

# select-no-merge-base: no origin/main and no base named is exit 2, naming --base and --full
git -C "$CLONE" update-ref -d refs/remotes/origin/main
run_snap
want_rc 2
want_text '--base'
want_text '--full'
[ ! -s "$SNAPLOG" ] || problems="$problems; a block ran"
no_leftovers
git -C "$CLONE" update-ref refs/remotes/origin/main "$(git -C "$CLONE" rev-parse HEAD)"
case_end select-no-merge-base

# selection flags exclude one another
run_snap --base HEAD --full
want_rc 2
want_text 'exclude one another'
run_snap --only gen-stray-file --base HEAD
want_rc 2
case_end selection-flags-exclusive

# labels-differ-from-table: a label in the BLOCKS table without a block row, and a row without a table line, are exit 2 naming it
sed -i.bak 's/^\t"gen-stray-file block_gen_stray /\t"gen-stray-file-renamed block_gen_stray /' "$CLONE/scripts/check-gates-selftest.sh"
rm -f "$CLONE/scripts/check-gates-selftest.sh.bak"
run_snap --full
want_rc 2
want_text 'gen-stray-file-renamed'
want_text 'no block row'
run_mode --anchors-only
want_rc 2
want_text 'gen-stray-file-renamed'
restore
sed -i.bak '/^\t"gen-stray-file block_gen_stray /d' "$CLONE/scripts/check-gates-selftest.sh"
rm -f "$CLONE/scripts/check-gates-selftest.sh.bak"
run_snap --full
want_rc 2
want_text 'block row gen-stray-file'
case_end labels-differ-from-table

# anchor-file-not-in-row: a block that mutates a file its row does not declare fails the anchors mode, naming both
sed -i.bak 's|"internal/core/delivery/receive.go", confBus|"internal/core/delivery/receive-gone.go", confBus|' "$CLONE/tools/pkgsets/gates.go"
rm -f "$CLONE/tools/pkgsets/gates.go.bak"
run_mode --anchors-only
want_rc 1
want_text "selftest: FAIL acl-check-removed: internal/core/delivery/receive.go is not in the block's row (tools/pkgsets/gates.go)"
want_failed_line
case_end anchor-file-not-in-row

# only-overrides-selection: --only runs exactly the named block, with no plan and no skipped lines, whatever the change touches
echo probe >"$CLONE/internal/gen/probe.txt"
echo '// note' >>"$CLONE/internal/core/delivery/receive.go"
commit_all gen-and-receive-probe
run_snap --only gen-stray-file
want_rc 0
[ "$(last)" = "check-gates-selftest: OK (1 of $NBLOCKS blocks)" ] || problems="$problems; last line is '$(last)'"
! grep -q 'selftest: skipped' "$OUT" || problems="$problems; --only reported a skipped block"
git -C "$CLONE" reset -q --hard HEAD~1
case_end only-overrides-selection

echo "cases: $((PASSED + FAILED)) passed: $PASSED failed: $FAILED"
if [ "$FAILED" -ne 0 ]; then
  echo "failed:$NAMES"
  exit 1
fi
