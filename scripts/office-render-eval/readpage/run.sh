#!/bin/sh
# Run the read-page eval against the current checkout and write JSON.
#
#   scripts/office-render-eval/readpage/run.sh out.json
#
# For "before", check out the PR base commit, then run this script from the
# PR branch's copy (the eval needs only symbols present at both commits):
#   git worktree add /tmp/base <base-sha>
#   (cd /tmp/base && sh "$OLDPWD/scripts/office-render-eval/readpage/run.sh" /tmp/before.json)
set -eu
out=$(realpath -m "$1")
here=$(cd "$(dirname "$0")" && pwd)
root=$(git rev-parse --show-toplevel)
target="$root/document/renderpdf/zz_readpage_eval_test.go"
trap 'rm -f "$target"' EXIT
# Drop the ignore tag so the copy compiles inside the package under test.
sed '1,/^$/d' "$here/readpage_eval_test.go" > "$target"
cd "$root"
READPAGE_EVAL_OUT="$out" go test -tags fts5 -count=1 -run '^TestReadPageEval$' ./document/renderpdf
