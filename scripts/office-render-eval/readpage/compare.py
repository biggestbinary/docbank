#!/usr/bin/env python3
"""Print the before/after table for two read-page eval result files.

  compare.py before.json after.json
"""
import json, sys


def describe(row):
    if row["outcome"] != "ok":
        return row["outcome"]
    parts = [row["completeness"], "%d units" % row.get("units", 0)]
    if row.get("omissions"):
        parts.append("omits " + ",".join(row["omissions"]))
    return "ok: " + ", ".join(parts)


def main(before_path, after_path):
    before = {r["case"]: r for r in json.load(open(before_path))}
    after = {r["case"]: r for r in json.load(open(after_path))}
    print("| Case | Before | After | Same |")
    print("| --- | --- | --- | --- |")
    changed = []
    for name, row in after.items():
        old = before.get(name)
        same = old == row
        if not same:
            changed.append(name)
        print("| %s | %s | %s | %s |" % (name, describe(old) if old else "-", describe(row), "yes" if same else "**changed**"))
    print("\nChanged rows: %s" % (", ".join(changed) or "none"))


if __name__ == "__main__":
    main(*sys.argv[1:3])
