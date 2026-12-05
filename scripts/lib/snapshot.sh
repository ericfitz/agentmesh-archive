#!/usr/bin/env bash
# snapshot.sh: the snapshot functions of scripts/check-gates-selftest.sh (ADR 0030 decision 12, Task 7.1 of
# plan 3). Sourced, never run; it sets no shell option and defines only functions. Both return 2 on a
# precondition failure and say why on standard error; the caller exits.

# snapshot_tree TREEISH DIR: `git archive` of TREEISH (in the current directory's repository) extracted into the
# existing directory DIR, then a check that the files and symbolic links in DIR are exactly the paths of
# `git ls-tree -r TREEISH`. An `export-ignore` attribute (or anything else that thins the archive) is therefore
# an error naming the first difference, never a silently smaller tree.
snapshot_tree() {
	local treeish=$1 dir=$2 want got diff
	[ -d "$dir" ] || { echo "snapshot_tree: $dir is not a directory" >&2; return 2; }
	git archive --format=tar "$treeish" | tar -x -C "$dir" || { echo "snapshot_tree: git archive of $treeish failed" >&2; return 2; }
	want=$(git ls-tree -r --name-only -z "$treeish" | tr '\0' '\n' | LC_ALL=C sort) || { echo "snapshot_tree: git ls-tree of $treeish failed" >&2; return 2; }
	got=$(cd "$dir" && find . \( -type f -o -type l \) -print0 | tr '\0' '\n' | sed 's|^\./||' | LC_ALL=C sort)
	if [ "$want" != "$got" ]; then
		diff=$(LC_ALL=C comm -3 <(printf '%s\n' "$want") <(printf '%s\n' "$got") | head -n 1 | sed 's/^[[:space:]]*//')
		echo "snapshot_tree: the archive of $treeish differs from its tree (an export-ignore attribute?); first difference: $diff" >&2
		return 2
	fi
}

# snapshot_repo DIR: make DIR (a tree with no .git) a throwaway repository: one commit of everything (identity
# selftest <selftest@localhost>), core.hooksPath .githooks. The bytes are kept as they are (`* -text` in
# .git/info/attributes, which beats the tree's .gitattributes), so the commit holds what the archive held and a
# later `git checkout -- .` rewrites nothing it did not change. The hook path is set after the commit, so the
# commit runs no hook. The user's and the system's Git configuration are not read.
snapshot_repo() {
	local dir=$1
	[ ! -e "$dir/.git" ] || { echo "snapshot_repo: $dir already has a .git" >&2; return 2; }
	(
		export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
		cd "$dir"
		git init -q -b main
		mkdir -p .git/info
		printf '* -text\n' >.git/info/attributes
		git add -A -f
		git -c user.name=selftest -c user.email=selftest@localhost -c commit.gpgsign=false commit -q -m snapshot
		git config core.hooksPath .githooks
		git config user.name selftest
		git config user.email selftest@localhost
	) || { echo "snapshot_repo: making a repository of $dir failed" >&2; return 2; }
}
