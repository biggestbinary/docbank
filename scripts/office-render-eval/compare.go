package main

import (
	"encoding/json/v2"
	"fmt"
	"io"
	"os"
	"text/tabwriter"
)

func load(path string) (Result, error) {
	var result Result
	data, err := os.ReadFile(path)
	if err != nil {
		return result, err
	}
	return result, json.Unmarshal(data, &result)
}

func yesNo(value bool) string {
	if value {
		return "yes"
	}
	return "no"
}

func short(reason string) string {
	if reason == "" {
		return "-"
	}
	return reason
}

// compare prints three Markdown tables: admission, rendition and timing.
func compare(out io.Writer, beforePath, afterPath string) error {
	before, err := load(beforePath)
	if err != nil {
		return err
	}
	after, err := load(afterPath)
	if err != nil {
		return err
	}
	previous := map[string]Row{}
	for _, row := range before.Rows {
		previous[row.Extension] = row
	}
	fmt.Fprintf(out, "Before = %s, After = %s, %d attempts per format.\n\n", before.Commit, after.Commit, after.Reps)
	fmt.Fprintln(out, "Admission to the local Office converter (preflight inspection)")
	fmt.Fprintln(out)
	writer := tabwriter.NewWriter(out, 0, 0, 1, ' ', tabwriter.Debug)
	fmt.Fprintln(writer, "| ext | in catalog before | in catalog after | admitted before | admitted after | refusal before | refusal after |")
	fmt.Fprintln(writer, "|---|---|---|---|---|---|---|")
	for _, row := range after.Rows {
		old := previous[row.Extension]
		fmt.Fprintf(writer, "| .%s | %s | %s | %s | %s | %s | %s |\n", row.Extension, yesNo(old.InCatalog), yesNo(row.InCatalog),
			yesNo(old.AdmittedOffice), yesNo(row.AdmittedOffice), short(old.ReasonOffice), short(row.ReasonOffice))
	}
	writer.Flush()
	fmt.Fprintln(out)
	fmt.Fprintln(out, "Sandboxed conversion (success, text found, pages)")
	fmt.Fprintln(out)
	fmt.Fprintln(out, "| ext | converted before | converted after | text before | text after | pages before | pages after | first error before |")
	fmt.Fprintln(out, "|---|---|---|---|---|---|---|---|")
	for _, row := range after.Rows {
		old := previous[row.Extension]
		fmt.Fprintf(out, "| .%s | %d/%d | %d/%d | %d/%d | %d/%d | %d | %d | %s |\n", row.Extension,
			old.Converted, old.Attempts, row.Converted, row.Attempts,
			old.NonEmptyText, old.Attempts, row.NonEmptyText, row.Attempts, old.Pages, row.Pages, short(old.FirstError))
	}
	fmt.Fprintln(out)
	fmt.Fprintln(out, "Conversion time in milliseconds, successful attempts only")
	fmt.Fprintln(out)
	fmt.Fprintln(out, "| ext | p50 before | p50 after | p95 before | p95 after | sandbox failures after |")
	fmt.Fprintln(out, "|---|---|---|---|---|---|")
	for _, row := range after.Rows {
		old := previous[row.Extension]
		fmt.Fprintf(out, "| .%s | %.0f | %.0f | %.0f | %.0f | %d |\n", row.Extension,
			old.P50MS, row.P50MS, old.P95MS, row.P95MS, row.Failures)
	}
	return nil
}
