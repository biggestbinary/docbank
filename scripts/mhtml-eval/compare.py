#!/usr/bin/env python3
"""Print the before/after table for two scripts/mhtml-eval result files.

  compare.py before.json after.json
"""
import json, sys


def pct(num, den):
    return "n/a" if not den else "%d%% (%d/%d)" % (round(100 * num / den), num, den)


def total(result, key):
    return sum(g[key] for g in result["groups"].values())


def val(result, key):
    if key == "warned_ok":
        return total(result, "warned") - total(result, "false_warn")
    return total(result, key)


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
    for label, key, expect in (
        ("Archives needing the warning that got it", "warned_ok", "expect_warn"),
        ("Archives needing the warning that missed it", "missed_warn", "expect_warn"),
    ):
        print("| %s | %s | %s |" % (label, pct(val(before, key), total(before, expect)), pct(val(after, key), total(after, expect))))
    print("| False warnings (no fetchable reference) | %d | %d |" % (total(before, "false_warn"), total(after, "false_warn")))
    print("| External URLs leaked into text | %d | %d |" % (total(before, "external_leaked"), total(after, "external_leaked")))
    print("| Inline-only archives rendered without the warning | %s | %s |" % (
        pct(total(before, "inline_clean"), total(before, "inline_only")), pct(total(after, "inline_clean"), total(after, "inline_only"))))
    print("\n### Cases whose warning changed\n")
    old = {s["name"]: s["warned"] for s in before["samples"]}
    for s in after["samples"]:
        if old.get(s["name"]) != s["warned"]:
            print("- %s: warned %s -> %s" % (s["name"], old.get(s["name"]), s["warned"]))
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
