#!/usr/bin/env python3
"""Print the before/after table for two TestRefactorEval result files.

  compare_refactor.py before.json after.json

A pure refactor passes when everything is identical except that "mhtml" joins
the catalog local_only rows. Any other difference exits 1.
"""
import json, sys

EXPECTED_LOCAL_ONLY_ADDED = {"mhtml"}


def main(before_path, after_path):
    before, after = (json.load(open(p)) for p in (before_path, after_path))
    failed = False

    print("| Measure | Before | After | Same |")
    print("| --- | --- | --- | --- |")
    for key in ("mistral_formats", "catalog", "detected", "coverage"):
        b, a = before[key], after[key]
        same = a == b
        failed |= not same
        print("| %s | %d entries | %d entries | %s |" % (key, len(b), len(a), "yes" if same else "NO"))

    b, a = set(before["catalog_local_only"]), set(after["catalog_local_only"])
    added, removed = a - b, b - a
    ok = added == EXPECTED_LOCAL_ONLY_ADDED and not removed
    failed |= not ok
    print("| catalog_local_only | %s | %s | %s |" % (", ".join(before["catalog_local_only"]),
          ", ".join(after["catalog_local_only"]), "intended change" if ok else "NO: +%s -%s" % (sorted(added), sorted(removed))))

    # Compare over the union so a case present on only one side is a difference.
    keys = sorted(set(before["budget"]) | set(after["budget"]))
    changed = [k for k in keys if before["budget"].get(k) != after["budget"].get(k)]
    failed |= bool(changed)
    rejected = lambda r: sum(1 for v in r["budget"].values() if v.get("error"))
    print("| budget cases | %d (%d rejected) | %d (%d rejected) | %s |" % (
        len(before["budget"]), rejected(before), len(after["budget"]), rejected(after),
        "yes" if not changed else "NO: %d differ" % len(changed)))
    for key in changed:
        print("\n- `%s`: %s -> %s" % (key, before["budget"].get(key, "missing"), after["budget"].get(key, "missing")))

    for key in ("mistral_formats", "catalog"):
        for entry in sorted(set(before[key]) ^ set(after[key])):
            print("\n- %s differs: `%s` only in %s" % (key, entry, "before" if entry in before[key] else "after"))
    sys.exit(1 if failed else 0)


if __name__ == "__main__":
    main(*sys.argv[1:3])
