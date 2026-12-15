#!/usr/bin/env python3
"""Print the before/after table for two TestRefactorEval result files.

  compare_refactor.py before.json after.json

A pure refactor passes when every row but the "local_only" rows is identical.
"""
import json, sys


def main(before_path, after_path):
    before, after = (json.load(open(p)) for p in (before_path, after_path))
    print("| Measure | Before | After | Same |")
    print("| --- | --- | --- | --- |")
    for key in ("mistral_formats", "detected", "coverage"):
        b, a = before[key], after[key]
        print("| %s | %d entries | %d entries | %s |" % (key, len(b), len(a), "yes" if a == b else "NO"))
    b, a = before["catalog_local_only"], after["catalog_local_only"]
    print("| catalog_local_only | %s | %s | %s |" % (", ".join(b), ", ".join(a), "yes" if a == b else "changed"))
    changed = [k for k in sorted(after["budget"]) if after["budget"][k] != before["budget"].get(k)]
    errors = sum(1 for v in after["budget"].values() if v.get("error"))
    print("| budget cases | %d (%d rejected) | %d (%d rejected) | %s |" % (
        len(before["budget"]), sum(1 for v in before["budget"].values() if v.get("error")),
        len(after["budget"]), errors, "yes" if not changed else "NO: %d differ" % len(changed)))
    for key in changed:
        print("\n- `%s`: %s -> %s" % (key, before["budget"].get(key), after["budget"][key]))
    sys.exit(1 if changed or before["detected"] != after["detected"] or before["coverage"] != after["coverage"] or before["mistral_formats"] != after["mistral_formats"] else 0)


if __name__ == "__main__":
    main(*sys.argv[1:3])
