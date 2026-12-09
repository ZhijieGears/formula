// Command make writes tests/cases/calculate.json: go run ./tests/make <dir> writes cases/calculate.json under dir
// (go run ./tests/make tests from the repository root to update it).
//
// It reads tests/sources from the working directory, which is the repository root. No expected value comes from
// the implementation (launchpad docs/platform/gears.md section 2.4):
//   - excel.go: workbooks last saved by Microsoft Excel, whose cached values are Excel's results (source: the
//     workbook's address upstream);
//   - microsoft.go: the examples of Microsoft's function reference with the results it prints (source: the page);
//   - formulon.go: the goldens Formulon's oracle captured from Mac Excel 365 en-US (source: the golden file);
//   - semantics.go: date systems, circular references, spilling, outputs and unusable files (source: Microsoft's
//     article on the behaviour, or reference for what only the contract defines).
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: go run ./tests/make <dir>")
		os.Exit(2)
	}
	if err := run(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(dir string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	if err := root.MkdirAll("cases", 0o750); err != nil {
		return err
	}
	var cases []any
	corpus, err := corpusCases(path.Join("tests", "sources"))
	if err != nil {
		return err
	}
	for _, c := range corpus {
		cases = append(cases, c.json())
	}
	ms, err := microsoftCases(path.Join("tests", "sources"))
	if err != nil {
		return err
	}
	for _, c := range ms {
		cases = append(cases, c)
	}
	fo, err := formulonCases(path.Join("tests", "sources"))
	if err != nil {
		return err
	}
	for _, c := range fo {
		cases = append(cases, c)
	}
	for _, c := range semanticCases() {
		cases = append(cases, c)
	}
	for _, c := range cases {
		nest(c.(m))
	}
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	e.SetIndent("", " ")
	if err := e.Encode(m{"operation": "calculate", "echo": []string{"cells.formula"}, "cases": cases}); err != nil {
		return err
	}
	return root.WriteFile(path.Join("cases", "calculate.json"), b.Bytes(), 0o600)
}

// inputs are the fields of a request's workbook; a case keeps them under workbook, the batch item gear_test sends.
var inputs = []string{"file", "sheets", "names", "date1904", "iteration", "outputs", "return_file"}

// nest moves a case's inputs under workbook. date1904 is also a result field: the result's is kept, the input's
// only when the case gives one (the cases write it as input_date1904).
func nest(c m) {
	w := m{}
	for _, k := range inputs {
		if k == "date1904" {
			if v, ok := c["input_date1904"]; ok {
				w[k] = v
				delete(c, "input_date1904")
			}
			continue
		}
		if v, ok := c[k]; ok {
			w[k] = v
			delete(c, k)
		}
	}
	c["workbook"] = w
}
