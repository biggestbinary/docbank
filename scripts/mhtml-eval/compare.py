#!/usr/bin/env python3
"""Print the before/after table for two scripts/mhtml-eval result files.

  compare.py before.json after.json
"""
import json, sys


def pct(num, den):
    return "n/a" if not den else "%d%% (%d/%d)" % (round(100 * num / den), num, den)


def total(result, key):
    return sum(g[key] for g in result["groups"].values())


def count(result, name):
    return sum(g["detected_as"].get(name, 0) for g in result["groups"].values())


def main(before_path, after_path):
    before, after = (json.load(open(p)) for p in (before_path, after_path))
    print("### Admission by extension (files admitted / files)\n")
    print("| Extension | Files | Magic: OLE2 / MIME / other | Before admitted | After admitted | Delta |")
    print("| --- | --- | --- | --- | --- | --- |")
    for ext in sorted(after["groups"]):
        a, b = after["groups"][ext], before["groups"][ext]
        kinds = " / ".join(str(a["by_kind"].get(k, 0)) for k in ("ole2", "mime", "other"))
        print("| %s | %d | %s | %d | %d | %+d |" % (ext, a["files"], kinds, b["admitted"], a["admitted"], a["admitted"] - b["admitted"]))
    print("\n### Detection (all files)\n")
    print("| Measure | Before | After | Delta |")
    print("| --- | --- | --- | --- |")
    rows = [
        ("Detected as mhtml", count(before, "mhtml"), count(after, "mhtml")),
        ("Detected as doc (OLE2)", count(before, "doc"), count(after, "doc")),
        ("Misdetections against magic bytes", total(before, "misdetected"), total(after, "misdetected")),
        ("Files admitted", total(before, "admitted"), total(after, "admitted")),
        ("Files refused", total(before, "refused"), total(after, "refused")),
    ]
    for name, b, a in rows:
        print("| %s | %d | %d | %+d |" % (name, b, a, a - b))
    arch_b, arch_a = total(before, "archives"), total(after, "archives")
    print("\n### Extraction and blocking (well-formed archives)\n")
    print("| Measure | Before | After |")
    print("| --- | --- | --- |")
    print("| Rendition with non-empty text | %s | %s |" % (pct(total(before, "extracted"), arch_b), pct(total(after, "extracted"), arch_a)))
    print("| External resource references blocked | %s | %s |" % (
        pct(total(before, "external_seen"), total(before, "external_refs")), pct(total(after, "external_seen"), total(after, "external_refs"))))
    print("| External URLs leaked into text | %d | %d |" % (total(before, "external_leaked"), total(after, "external_leaked")))
    print("| Inline cid: parts resolved | %s | %s |" % (
        pct(total(before, "inline_resolved"), total(before, "inline_refs")), pct(total(after, "inline_resolved"), total(after, "inline_refs"))))
    print("\n### Refusal reasons (after)\n")
    reasons = {}
    for g in after["groups"].values():
        for k, v in g["detected_as"].items():
            if k.startswith("refused:"):
                reasons[k] = reasons.get(k, 0) + v
    for k in sorted(reasons):
        print("- %s: %d" % (k, reasons[k]))


if __name__ == "__main__":
    if len(sys.argv) != 3:
        sys.exit(__doc__)
    main(*sys.argv[1:])
