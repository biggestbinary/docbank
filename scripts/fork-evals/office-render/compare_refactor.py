#!/usr/bin/env python3
"""Print the before/after table for two TestRefactorEval result files.

  compare_refactor.py before.json after.json

A pure refactor passes when the startup log lines and every conversion are
identical. Any difference exits 1.
"""
import json
import sys


def main(before_path, after_path):
    with open(before_path) as f:
        before = json.load(f)
    with open(after_path) as f:
        after = json.load(f)
    failed = False

    print("| Measure | Before | After | Same |")
    print("| --- | --- | --- | --- |")
    for key in sorted(set(before["startup_logs"]) | set(after["startup_logs"])):
        b, a = before["startup_logs"].get(key), after["startup_logs"].get(key)
        same = a == b
        failed |= not same
        print("| startup log (%s) | %s | %s | %s |" % (key, "; ".join(b or ["missing"]), "; ".join(a or ["missing"]),
                                                       "yes" if same else "NO"))

    keys = sorted(set(before["conversions"]) | set(after["conversions"]))
    changed = [k for k in keys if before["conversions"].get(k) != after["conversions"].get(k)]
    failed |= bool(changed)
    errors = lambda r: sum(1 for v in r["conversions"].values() if v.get("error"))
    print("| conversions (pages + text digest) | %d (%d errors) | %d (%d errors) | %s |" % (
        len(before["conversions"]), errors(before), len(after["conversions"]), errors(after),
        "yes" if not changed else "NO: %d differ" % len(changed)))
    for key in changed:
        print("\n- `.%s`: %s -> %s" % (key, before["conversions"].get(key, "missing"), after["conversions"].get(key, "missing")))
    sys.exit(1 if failed else 0)


if __name__ == "__main__":
    main(*sys.argv[1:3])
