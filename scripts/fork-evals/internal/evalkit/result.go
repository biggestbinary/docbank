//go:build docbank_eval

// Package evalkit is the shared harness for the fork evals in
// scripts/fork-evals. An eval measures one checkout and writes a Result; the
// same eval runs on a base commit (before) and on a branch (after), and
// cmd/evalcompare prints the delta as Markdown.
//
//	EVAL_LABEL=after  EVAL_OUT=after.json  go test -tags "fts5 docbank_eval" ./scripts/fork-evals/<feature>
//	EVAL_LABEL=before EVAL_OUT=before.json go test -tags "fts5 docbank_eval <feature>_eval_before" ./scripts/fork-evals/<feature>
//	go run -tags docbank_eval ./scripts/fork-evals/internal/evalkit/cmd/evalcompare before.json after.json
//
// Every input an eval builds is synthetic.
package evalkit

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

// Environment variables every eval honors.
const (
	EnvLabel = "EVAL_LABEL" // names the run in the comparison
	EnvOut   = "EVAL_OUT"   // file the JSON result is written to
)

// Group holds the numeric measurements for one named part of an eval: a file
// extension, a scenario, a search mode. Counts and rates share one map.
type Group map[string]float64

// Sample is one input's outcome, as strings, for case-by-case comparison.
type Sample struct {
	Name  string            `json:"name"`
	Attrs map[string]string `json:"attrs,omitempty"`
}

// Result is the JSON document one run writes.
type Result struct {
	Label   string           `json:"label"`
	Groups  map[string]Group `json:"groups"`
	Samples []Sample         `json:"samples,omitempty"`
}

// NewResult starts an empty result labeled from EVAL_LABEL ("run" when unset).
func NewResult() *Result {
	label := os.Getenv(EnvLabel)
	if label == "" {
		label = "run"
	}
	return &Result{Label: label, Groups: map[string]Group{}}
}

// Group returns the named group, creating it on first use.
func (r *Result) Group(name string) Group {
	group := r.Groups[name]
	if group == nil {
		group = Group{}
		r.Groups[name] = group
	}
	return group
}

// AddSample records one case outcome.
func (r *Result) AddSample(name string, attrs map[string]string) {
	r.Samples = append(r.Samples, Sample{Name: name, Attrs: attrs})
}

// Marshal renders the result as indented, key-sorted JSON.
func (r *Result) Marshal() ([]byte, error) {
	data, err := json.Marshal(r, json.Deterministic(true), jsontext.WithIndent("  "))
	return append(data, '\n'), err
}

// Report logs the result and writes it to EVAL_OUT when that is set.
func (r *Result) Report(t *testing.T) {
	t.Helper()
	data, err := r.Marshal()
	require.NoError(t, err)
	if out := os.Getenv(EnvOut); out != "" {
		require.NoError(t, os.WriteFile(out, data, 0o600))
	}
	t.Logf("%s", data)
}

// Load reads a result file written by Report.
func Load(path string) (*Result, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var result Result
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, err
	}
	return &result, nil
}
