#!/bin/sh
# Snapshot the extension and Office capability tables of the current checkout.
# The output must be byte-identical before and after the change.
#
#   EVAL_OUT=after.txt scripts/fork-evals/format-tables/run.sh
#
# For "before", check out the PR base commit and run this script from the
# branch's copy:
#   git worktree add "$(mktemp -d)" <base-sha>
#   (cd <that dir> && EVAL_OUT=before.txt sh <branch>/scripts/fork-evals/format-tables/run.sh)
#   diff before.txt after.txt
set -eu
if [ -n "${EVAL_OUT:-}" ]; then
	case $EVAL_OUT in
	/*) ;;
	*) EVAL_OUT=$PWD/$EVAL_OUT ;;
	esac
	export EVAL_OUT
fi
here=$(cd "$(dirname "$0")" && pwd)
root=$(git rev-parse --show-toplevel)
target="$root/internal/processing/zz_format_tables_snapshot_test.go"
trap 'rm -f "$target"' EXIT
# Drop the ignore tag so the copy compiles inside the package under test.
sed '1,/^$/d' "$here/snapshot_test.go" > "$target"
cd "$root"
go test -tags fts5 -count=1 -run '^TestFormatTablesSnapshot$' ./internal/processing
