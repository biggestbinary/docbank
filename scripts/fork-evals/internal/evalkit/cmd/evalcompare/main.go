//go:build docbank_eval

// Command evalcompare prints the before/after Markdown table for two eval
// result files:
//
//	go run -tags docbank_eval ./scripts/fork-evals/internal/evalkit/cmd/evalcompare before.json after.json
package main

import (
	"fmt"
	"os"

	"go.kenn.io/docbank/scripts/fork-evals/internal/evalkit"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: evalcompare before.json after.json")
		os.Exit(2)
	}
	var results [2]*evalkit.Result
	for i, path := range os.Args[1:] {
		result, err := evalkit.Load(path)
		if err != nil {
			fmt.Fprintln(os.Stderr, "evalcompare:", err)
			os.Exit(1)
		}
		results[i] = result
	}
	evalkit.Compare(os.Stdout, results[0], results[1])
}
