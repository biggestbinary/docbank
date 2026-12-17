#!/usr/bin/env python3
"""Print the before/after table for two scripts/fork-evals/local-text result files.

  compare.py before.json after.json
"""
import json, sys
from collections import OrderedDict


def load(path):
    return json.load(open(path))


def by_format(result):
    groups = OrderedDict()
    for s in result["samples"]:
        groups.setdefault(s["format"], []).append(s)
    return groups


def main(before_path, after_path):
    before, after = load(before_path), load(after_path)
    b_groups, a_groups = by_format(before), by_format(after)
    print("### Formats the local-text profile admits, and whether rendered text is searchable\n")
    print("| Format | Files | Before admitted | After admitted | Before searchable | After searchable | After warnings correct |")
    print("| --- | --- | --- | --- | --- | --- | --- |")
    totals = {"files": 0, "b_adm": 0, "a_adm": 0, "b_srch": 0, "a_srch": 0, "a_warn": 0, "rendered": 0}
    for fmt, a in a_groups.items():
        b = b_groups[fmt]
        n = len(a)
        render = a[0]["render_path"]
        cell = lambda rows, key: "%d/%d" % (sum(1 for r in rows if r[key]), n)
        srch = (lambda rows: cell(rows, "searchable")) if render else (lambda rows: "n/a")
        warn = cell(a, "warnings_ok") if render else "n/a"
        print("| .%s | %d | %s | %s | %s | %s | %s |" % (fmt, n, cell(b, "admitted"), cell(a, "admitted"), srch(b), srch(a), warn))
        totals["files"] += n
        totals["b_adm"] += sum(1 for r in b if r["admitted"])
        totals["a_adm"] += sum(1 for r in a if r["admitted"])
        if render:
            totals["rendered"] += n
            totals["b_srch"] += sum(1 for r in b if r["searchable"])
            totals["a_srch"] += sum(1 for r in a if r["searchable"])
            totals["a_warn"] += sum(1 for r in a if r["warnings_ok"])
    t = totals
    print("\n### Totals\n")
    print("| Measure | Before | After | Delta |")
    print("| --- | --- | --- | --- |")
    print("| Documents admitted (of %d) | %d | %d | %+d |" % (t["files"], t["b_adm"], t["a_adm"], t["a_adm"] - t["b_adm"]))
    print("| Searchable renditions, recall@1 per query (of %d rendered) | %d | %d | %+d |" % (t["rendered"], t["b_srch"], t["a_srch"], t["a_srch"] - t["b_srch"]))
    b_warn = sum(1 for g in b_groups.values() for r in g if r["warnings_ok"])
    print("| Rendered documents with correct warnings (of %d) | %d | %d | %+d |" % (t["rendered"], b_warn, t["a_warn"], t["a_warn"] - b_warn))


if __name__ == "__main__":
    main(*sys.argv[1:3])
