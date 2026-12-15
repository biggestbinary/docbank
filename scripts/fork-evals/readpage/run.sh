#!/bin/sh
# Run the read-page eval against the current checkout. It logs the result, and
# writes evalkit JSON to $EVAL_OUT when that is set.
#
#   EVAL_LABEL=after EVAL_OUT=after.json scripts/fork-evals/readpage/run.sh
#
# For "before", check out the PR base commit, then run this script from the
# PR branch's copy (the eval needs only symbols present at both commits):
#   git worktree add /tmp/base <base-sha>
#   (cd /tmp/base && EVAL_LABEL=before EVAL_OUT=/tmp/before.json sh "$OLDPWD/scripts/fork-evals/readpage/run.sh")
set -eu
# Make EVAL_OUT absolute before changing directory. Only a set value is used.
if [ -n "${EVAL_OUT:-}" ]; then
	case $EVAL_OUT in
	/*) ;;
	*) EVAL_OUT=$PWD/$EVAL_OUT ;;
	esac
	export EVAL_OUT
fi
here=$(cd "$(dirname "$0")" && pwd)
root=$(git rev-parse --show-toplevel)
target="$root/document/renderpdf/zz_readpage_eval_test.go"
trap 'rm -f "$target"' EXIT
# Drop the ignore tag so the copy compiles inside the package under test.
sed '1,/^$/d' "$here/readpage_eval_test.go" > "$target"
cd "$root"
READPAGE_EVAL=1 go test -tags fts5 -count=1 -run '^TestReadPageEval$' ./document/renderpdf
