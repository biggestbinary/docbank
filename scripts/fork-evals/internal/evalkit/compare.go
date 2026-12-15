//go:build docbank_eval

package evalkit

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// Compare writes the before/after delta of two results as Markdown: one table
// per group, then the samples whose outcome changed.
func Compare(out io.Writer, before, after *Result) {
	var text strings.Builder
	write(&text, before, after)
	_, _ = io.WriteString(out, text.String())
}

func write(out *strings.Builder, before, after *Result) {
	fmt.Fprintf(out, "Before = %s, After = %s.\n", before.Label, after.Label)
	names := slices.Sorted(maps.Keys(mergeKeys(before.Groups, after.Groups)))
	for _, name := range names {
		b, bGroup := before.Groups[name]
		a, aGroup := after.Groups[name]
		fmt.Fprintf(out, "\n### %s\n\n| Measure | Before | After | Delta |\n| --- | --- | --- | --- |\n", name)
		for _, key := range slices.Sorted(maps.Keys(mergeKeys(b, a))) {
			// A counter a run never incremented reads as 0 when its group exists.
			bv, av := b[key], a[key]
			fmt.Fprintf(out, "| %s | %s | %s | %s |\n", key, cell(bv, bGroup), cell(av, aGroup), delta(bv, bGroup, av, aGroup))
		}
	}
	changed := changedSamples(before, after)
	if len(changed) == 0 {
		return
	}
	fmt.Fprint(out, "\n### Changed samples\n\n| Sample | Attribute | Before | After |\n| --- | --- | --- | --- |\n")
	for _, row := range changed {
		fmt.Fprintf(out, "| %s | %s | %s | %s |\n", row[0], row[1], row[2], row[3])
	}
}

func mergeKeys[V any](a, b map[string]V) map[string]struct{} {
	keys := map[string]struct{}{}
	for key := range a {
		keys[key] = struct{}{}
	}
	for key := range b {
		keys[key] = struct{}{}
	}
	return keys
}

func cell(value float64, ok bool) string {
	if !ok {
		return "-"
	}
	return number(value)
}

func number(value float64) string { return strconv.FormatFloat(value, 'f', -1, 64) }

func delta(before float64, bok bool, after float64, aok bool) string {
	if !bok || !aok {
		return "n/a"
	}
	diff := after - before
	if diff == 0 {
		return "0"
	}
	return fmt.Sprintf("%+.4g", diff)
}

// changedSamples lists [sample, attribute, before, after] for every attribute
// that differs, with "-" for a missing sample or attribute.
func changedSamples(before, after *Result) [][4]string {
	index := func(r *Result) map[string]map[string]string {
		out := map[string]map[string]string{}
		for _, sample := range r.Samples {
			out[sample.Name] = sample.Attrs
		}
		return out
	}
	b, a := index(before), index(after)
	var rows [][4]string
	for _, name := range slices.Sorted(maps.Keys(mergeKeys(b, a))) {
		for _, attr := range slices.Sorted(maps.Keys(mergeKeys(b[name], a[name]))) {
			bv, aok := b[name][attr]
			av, bok := a[name][attr]
			if bv == av && aok == bok {
				continue
			}
			rows = append(rows, [4]string{name, attr, orDash(bv, aok), orDash(av, bok)})
		}
	}
	return rows
}

func orDash(value string, ok bool) string {
	if !ok {
		return "-"
	}
	if value == "" {
		return `""`
	}
	return value
}
