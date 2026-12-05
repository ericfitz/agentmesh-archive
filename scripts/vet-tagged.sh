#!/usr/bin/env bash
# vet-tagged.sh (make vet-tagged; plan 3 ruling 26): `go vet -tags <tags>` of each package that
# `go run ./tools/pkgsets tagged` lists (`<dir> <tags> <goos>`: the table taggedTests and taggedGOOS of
# tools/pkgsets), so a file that builds only under a tag is vetted by the commit gate. It first scans the
# tree: a `_test.go` file whose //go:build line names a tag that is not a system, an architecture, `unix`,
# `cgo`, a release tag or one of its package's tags in that table fails the run, naming the file (a new
# tagged test file must reach the table, or no gate would vet or select it).
# Exit 0 done; 1 a vet failed or a file's tag is not in the table; 2 the table could not be read.
# State: nothing is written; a second run is a first run.
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)
cd "$ROOT"

export CGO_ENABLED=0
table=$(go run ./tools/pkgsets tagged) || {
	echo "vet-tagged: go run ./tools/pkgsets tagged failed" >&2
	exit 2
}
[ -n "$table" ] || {
	echo "vet-tagged: go run ./tools/pkgsets tagged printed no package" >&2
	exit 2
}

# builtin: the tags a //go:build line may use without a table entry.
builtin() {
	case "$1" in
	aix | android | darwin | dragonfly | freebsd | hurd | illumos | ios | js | linux | nacl | netbsd | openbsd | plan9 | solaris | wasip1 | windows | zos) return 0 ;;
	386 | amd64 | arm | arm64 | loong64 | mips | mipsle | mips64 | mips64le | ppc64 | ppc64le | riscv64 | s390x | sparc64 | wasm) return 0 ;;
	unix | cgo | gc | gccgo | race | msan | asan | go1.*) return 0 ;;
	esac
	return 1
}

bad=0
while IFS= read -r f; do
	[ -f "$f" ] || continue
	# The constraint is the first //go:build line before the package clause.
	line=$(awk '/^\/\/go:build / { print; exit } /^package / { exit }' "$f")
	[ -n "$line" ] || continue
	dir=$(dirname "$f")
	[ "$dir" != . ] || dir=
	own=$(printf '%s\n' "$table" | awk -v d="$dir" '$1 == d { print $2 }' | tr ',' ' ')
	for tag in $(printf '%s\n' "${line#//go:build }" | tr -c 'A-Za-z0-9_.\n' ' '); do
		builtin "$tag" && continue
		case " $own " in *" $tag "*) continue ;; esac
		echo "vet-tagged: $f needs the build tag $tag, which the table of tools/pkgsets (taggedTests) does not list for ${dir:-the module root}; add it there"
		bad=1
	done
done < <(git ls-files -co --exclude-standard '*_test.go')
[ "$bad" -eq 0 ] || exit 1

while read -r dir tags goos; do
	echo "vet-tagged: GOOS=$goos go vet -tags $tags ./$dir/"
	GOOS=$goos go vet -tags "$tags" "./$dir/"
done <<<"$table"
echo "vet-tagged: ok"
