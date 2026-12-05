#!/usr/bin/env bash
# Counts the Milestone 3 exit evidence in a `go test -v` log of
# ./internal/conformance/bus/ and exits 1 unless every count is as required.
#   usage: m3-exit-counts.sh <log>
# Prints fail=, matrix_postgres=, search_agree= and concurrent_send= lines.
# Required: fail=0, matrix_postgres=52 (26 sub-cases x refusal and success),
# search_agree=1, concurrent_send=1. Postgres is the only engine: a log with a
# `/sqlite` subtest is refused (exit 1, `unexpected engine sqlite`), so a stale
# log cannot pass.
set -euo pipefail

if [ "$#" -ne 1 ]; then
	echo "usage: $0 <go test -v log>" >&2
	exit 2
fi
log="$1"
if [ ! -s "$log" ]; then
	echo "m3-exit-counts: log '$log' is missing or empty" >&2
	exit 2
fi
if ! grep -Eq '^(ok|FAIL)[[:space:]]' "$log"; then
	echo "m3-exit-counts: log '$log' has no 'ok' or 'FAIL' package line" >&2
	exit 2
fi

# count REGEX: matching lines, 0 when none (grep -c exits 1 on zero).
count() { grep -Ec -- "$1" "$log" || true; }

fail=$(count '^[[:space:]]+--- FAIL')
sqlite=$(count '^[[:space:]]*--- (PASS|FAIL|SKIP): [^ ]*/sqlite(/| \()')
matrix_postgres=$(count '^[[:space:]]+--- PASS: TestACLMatrix/postgres/.*/(refusal|success) \([0-9.]+s\)$')
search_agree=$(count '^[[:space:]]+--- PASS: TestSearchMatchesAgreeAcrossEngines/postgres \([0-9.]+s\)$')
concurrent_send=$(count '^[[:space:]]+--- PASS: TestSendConcurrentSeqOrder/postgres \([0-9.]+s\)$')

echo "fail=$fail"
echo "matrix_postgres=$matrix_postgres"
echo "search_agree=$search_agree"
echo "concurrent_send=$concurrent_send"

if [ "$sqlite" -ne 0 ]; then
	echo "m3-exit-counts: unexpected engine sqlite ($sqlite subtest lines): the suites run on Postgres only" >&2
	exit 1
fi
[ "$fail" -eq 0 ] && [ "$matrix_postgres" -eq 52 ] &&
	[ "$search_agree" -eq 1 ] && [ "$concurrent_send" -eq 1 ]
