#!/usr/bin/env python3
"""Print the before/after table for two scripts/fork-evals/office-text result files.

  compare.py before.json after.json
"""
import json, statistics, sys
from collections import OrderedDict


def load(path):
    return json.load(open(path))


def groups(result, refusal):
    out = OrderedDict()
    for s in result["samples"]:
        if s["refusal"] == refusal:
            out.setdefault(s["format"], []).append(s)
    return out


def count(rows, key):
    return sum(1 for r in rows if r[key])


def main(before_path, after_path):
    before, after = load(before_path), load(after_path)
    print("### Readable documents on a default install (no LibreOffice)\n")
    print("| Format | Files | Admitted before | Admitted after | Searchable before | Searchable after | Sheet names or slide numbers kept |")
    print("| --- | --- | --- | --- | --- | --- | --- |")
    b, a = groups(before, False), groups(after, False)
    totals = [0] * 5
    for fmt, rows in a.items():
        n = len(rows)
        located = "n/a" if fmt == "docx" else "%d/%d" % (count(rows, "locators_ok"), n)
        print("| .%s | %d | %d/%d | %d/%d | %d/%d | %d/%d | %s |" % (
            fmt, n, count(b[fmt], "admitted"), n, count(rows, "admitted"), n,
            count(b[fmt], "searchable"), n, count(rows, "searchable"), n, located))
        totals = [totals[0] + n, totals[1] + count(b[fmt], "searchable"), totals[2] + count(rows, "searchable"),
                  totals[3] + count(b[fmt], "admitted"), totals[4] + count(rows, "admitted")]
    print("\nSearchable by one query term: %d of %d before, %d of %d after (admitted %d before, %d after).\n" % (
        totals[1], totals[0], totals[2], totals[0], totals[3], totals[4]))
    print("### Inputs that must be refused\n")
    print("| Case | Before | After |")
    print("| --- | --- | --- |")
    for fmt, rows in groups(after, True).items():
        for row in rows:
            earlier = next(r for r in groups(before, True)[fmt] if r["name"] == row["name"])
            state = lambda r: "no reader" if not r["admitted"] else ("text produced" if r["rendered"] else "refused")
            print("| %s | %s | %s |" % (row["name"], state(earlier), state(row)))
    times = [s["ms"] for s in after["samples"] if s["rendered"]]
    if times:
        times.sort()
        p95 = times[min(len(times) - 1, int(len(times) * 0.95))]
        print("\nRender time after, %d documents: median %.1f ms, p95 %.1f ms (host-dependent).\n" % (
            len(times), statistics.median(times), p95))


if __name__ == "__main__":
    main(*sys.argv[1:3])
