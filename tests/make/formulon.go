package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// The goldens of Formulon's Excel oracle (tests/sources/formulon/golden, Formulon v0.19.0, Apache-2.0: LICENSE and
// NOTICE beside them): each case is one formula typed into Z1 (or its formula_cell) of a new workbook in Mac Excel
// 365 en-US, after its setup cells, with the value Excel gave (ENVIRONMENT.md has the Excel builds). Every case
// becomes one case here with outputs restricted to the formula's cell or spill range, so the setup's own formulas
// are inputs only. Left out, with the reason:
//   - cases without an expectation (Formulon's file says why Excel gave none);
//   - cases calling a function in excluded (time, chance, the machine, services) or ENCODEURL, which Mac Excel
//     does not have (it answers #NAME?, where Windows Excel encodes);
//   - the one case with merged cells, which the contract's cells cannot express.

const formulonVersion = "v0.19.0"

type golden struct {
	Suite       string `json:"suite"`
	Environment struct {
		Date1904  bool `json:"date1904"`
		Iterative bool `json:"iterative"`
	} `json:"environment"`
	Cases []struct {
		ID          string          `json:"id"`
		Formula     string          `json:"formula"`
		Setup       json.RawMessage `json:"setup"`
		Expect      *goldenValue    `json:"expect"`
		FormulaCell string          `json:"formula_cell"`
		Merges      json.RawMessage `json:"merges"`
	} `json:"cases"`
}

type goldenValue struct {
	Kind    string                     `json:"kind"`
	Value   json.RawMessage            `json:"value"`
	Code    string                     `json:"code"`
	Formula string                     `json:"formula"`
	Shape   []int                      `json:"shape"`
	Samples map[string]json.RawMessage `json:"samples"`
}

// selfReferring are the goldens whose formula refers to its own cell, by suite/id, with that cell: Excel reports
// it as a circular reference (https://support.microsoft.com/en-us/office/remove-or-allow-a-circular-reference-in-excel-8540bd0f-6e97-4483-bcf7-1b49cd50d123),
// which the golden, a value, does not record.
var selfReferring = map[string]string{
	"locale_tokens/formulatext_r1c1_style_ref":                           "Sheet1!A1",
	"whole_axis_spill/axis_self_ref_derived_col":                         "Sheet1!A1",
	"whole_axis_spill/axis_self_ref_sum_derived_col":                     "Sheet1!C1",
	"whole_axis_spill/bounded_rectangle_containing_its_own_formula_cell": "Sheet1!B2",
}

var reMacMissing = regexp.MustCompile(`(?i)(^|[^A-Za-z0-9_.])(_xlfn\.)?ENCODEURL\s*\(`)

func formulonCases(sources string) ([]m, error) {
	dir := path.Join(sources, "formulon", "golden")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []m
	for _, e := range entries {
		b, err := os.ReadFile(path.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		var g golden
		d := json.NewDecoder(bytes.NewReader(b))
		if err := d.Decode(&g); err != nil {
			return nil, fmt.Errorf("%s: %w", e.Name(), err)
		}
		src := "https://github.com/libraz/formulon/blob/" + formulonVersion + "/tests/oracle/targets/mac-365-en_US/golden/" + e.Name()
		for _, c := range g.Cases {
			if c.Expect == nil || len(c.Merges) > 0 || c.Expect.Kind == "" {
				continue
			}
			formula := strings.TrimPrefix(c.Formula, "=")
			skip := reExcl.MatchString(formula) || reMacMissing.MatchString(formula)
			// Setup cells may name another sheet (Sheet2!A1, 'R'!A1), added after the last one when first named, as
			// the oracle's driver does; the formula goes on Sheet1 (tests/sources/formulon/ENVIRONMENT.md).
			order := []string{"Sheet1"}
			cells := map[string][]m{}
			setup, err := orderedObject(c.Setup)
			if err != nil {
				return nil, fmt.Errorf("%s %s: %w", e.Name(), c.ID, err)
			}
			for _, kv := range setup {
				sh, ref := "Sheet1", kv.key
				if i := strings.LastIndex(ref, "!"); i >= 0 {
					sh, ref = strings.ReplaceAll(strings.Trim(ref[:i], "'"), "''", "'"), ref[i+1:]
				}
				if j := slices.IndexFunc(order, func(n string) bool { return strings.EqualFold(n, sh) }); j >= 0 {
					sh = order[j]
				} else {
					order = append(order, sh)
				}
				var v goldenValue
				if err := json.Unmarshal(kv.value, &v); err != nil {
					return nil, fmt.Errorf("%s %s %s: %w", e.Name(), c.ID, kv.key, err)
				}
				switch v.Kind {
				case "formula":
					f := strings.TrimPrefix(v.Formula, "=")
					skip = skip || reExcl.MatchString(f) || reMacMissing.MatchString(f)
					cells[sh] = append(cells[sh], m{"ref": ref, "formula": f})
				case "blank":

				default:
					typ, val, err := goldenScalar(v.Kind, v.Value, v.Code)
					if err != nil {
						return nil, fmt.Errorf("%s %s %s: %w", e.Name(), c.ID, kv.key, err)
					}
					cells[sh] = append(cells[sh], m{"ref": ref, "type": typ, "value": val})
				}
			}
			if skip {
				continue
			}
			at := c.FormulaCell
			if at == "" {
				at = "Z1"
			}
			cells["Sheet1"] = append(cells["Sheet1"], m{"ref": at, "formula": formula})
			res, outputs, err := goldenResults(at, formula, c.Expect)
			if err != nil {
				return nil, fmt.Errorf("%s %s: %w", e.Name(), c.ID, err)
			}
			var sheets []any
			for _, sh := range order {
				cs := []any{}
				for _, x := range sortedCells(cells[sh]) {
					cs = append(cs, x)
				}
				sheets = append(sheets, m{"name": sh, "cells": cs})
			}
			k := m{
				"note":     fmt.Sprintf("Formulon's Excel oracle %s/%s: =%s", g.Suite, c.ID, formula),
				"source":   src,
				"sheets":   sheets,
				"outputs":  outputs,
				"valid":    true,
				"problems": []any{},
				"date1904": g.Environment.Date1904,
				"cells":    res,
			}
			if ref, ok := selfReferring[g.Suite+"/"+c.ID]; ok {
				k["circular"] = []any{ref}
				usedSelf[g.Suite+"/"+c.ID] = true
			}
			if g.Environment.Date1904 {
				k["input_date1904"] = true
			}
			if g.Environment.Iterative {
				// Excel's defaults: 100 iterations, a change of at most 0.001.
				// (https://support.microsoft.com/en-us/office/remove-or-allow-a-circular-reference-in-excel-8540bd0f-6e97-4483-bcf7-1b49cd50d123)
				k["iteration"] = m{"enabled": true, "max_count": 100, "max_change": "0.001"}
			}
			out = append(out, k)
		}
	}
	for k := range selfReferring {
		if !usedSelf[k] {
			return nil, fmt.Errorf("selfReferring names no golden: %s", k)
		}
	}
	return out, nil
}

var usedSelf = map[string]bool{}

type keyValue struct {
	key   string
	value json.RawMessage
}

func orderedObject(raw json.RawMessage) ([]keyValue, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return nil, fmt.Errorf("setup is not an object")
	}
	var out []keyValue
	for d.More() {
		t, err := d.Token()
		if err != nil {
			return nil, err
		}
		var v json.RawMessage
		if err := d.Decode(&v); err != nil {
			return nil, err
		}
		key, _ := t.(string)
		out = append(out, keyValue{key, v})
	}
	return out, nil
}

func mapKeys[V any](x map[string]V) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range x {
			if !yield(k) {
				return
			}
		}
	}
}

// goldenScalar is one value of a golden in the contract's form (contract/openapi.yaml, CellResult).
func goldenScalar(kind string, raw json.RawMessage, code string) (string, string, error) {
	switch kind {
	case "number":
		var x float64
		if err := json.Unmarshal(raw, &x); err != nil {
			return "", "", err
		}
		return "number", number(x), nil
	case "text":
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return "", "", err
		}
		return "string", s, nil
	case "bool":
		var b bool
		if err := json.Unmarshal(raw, &b); err != nil {
			return "", "", err
		}
		return "boolean", strings.ToUpper(strconv.FormatBool(b)), nil
	case "error":
		return "error", code, nil
	}
	return "", "", fmt.Errorf("value kind %q", kind)
}

// goldenElement is one element of an array result: a number, text, a boolean or {"kind":"error","code":…}.
// (contract/openapi.yaml, CellResult)
func goldenElement(raw json.RawMessage) (string, string, error) {
	var x any
	if err := json.Unmarshal(raw, &x); err != nil {
		return "", "", err
	}
	switch v := x.(type) {
	case float64:
		return "number", number(v), nil
	case string:
		return "string", v, nil
	case bool:
		return "boolean", strings.ToUpper(strconv.FormatBool(v)), nil
	case map[string]any:
		if v["kind"] == "error" {
			code, _ := v["code"].(string)
			return "error", code, nil
		}
	}
	return "", "", fmt.Errorf("array element %s", raw)
}

// goldenResults are the expected cells and the outputs that ask for exactly them.
// (contract/openapi.yaml, Workbook.outputs)
func goldenResults(at, formula string, e *goldenValue) ([]any, []any, error) {
	r0, c0 := cellRC(at)
	switch e.Kind {
	case "array":
		var vals []json.RawMessage
		if err := json.Unmarshal(e.Value, &vals); err != nil {
			return nil, nil, err
		}
		if len(e.Shape) != 2 || e.Shape[0]*e.Shape[1] != len(vals) {
			return nil, nil, fmt.Errorf("array shape %v for %d values", e.Shape, len(vals))
		}
		end := colName(c0+e.Shape[1]-1) + strconv.Itoa(r0+e.Shape[0]-1)
		var res []any
		for i, raw := range vals {
			typ, val, err := goldenElement(raw)
			if err != nil {
				return nil, nil, err
			}
			ref := colName(c0+i%e.Shape[1]) + strconv.Itoa(r0+i/e.Shape[1])
			cell := m{"sheet": "Sheet1", "ref": ref, "type": typ, "value": val}
			if i == 0 {
				cell["formula"] = formula
				if len(vals) > 1 {
					cell["spill"] = at + ":" + end
				}
			}
			res = append(res, withTolerance(cell, formula))
		}
		out := "Sheet1!" + at
		if len(vals) > 1 {
			out += ":" + end
		}
		return res, []any{out}, nil
	case "array_shape":
		end := colName(c0+e.Shape[1]-1) + strconv.Itoa(r0+e.Shape[0]-1)
		var res, outs []any
		refs := slices.SortedFunc(mapKeys(e.Samples), func(a, b string) int {
			ra, ca := cellRC(a)
			rb, cb := cellRC(b)
			if ra != rb {
				return ra - rb
			}
			return ca - cb
		})
		for _, ref := range refs {
			typ, val, err := goldenElement(e.Samples[ref])
			if err != nil {
				return nil, nil, err
			}
			cell := m{"sheet": "Sheet1", "ref": ref, "type": typ, "value": val}
			if ref == at {
				cell["formula"] = formula
				cell["spill"] = at + ":" + end
			}
			res = append(res, withTolerance(cell, formula))
			outs = append(outs, "Sheet1!"+ref)
		}
		return res, outs, nil
	}
	typ, val, err := goldenScalar(e.Kind, e.Value, e.Code)
	if err != nil {
		return nil, nil, err
	}
	cell := withTolerance(m{"sheet": "Sheet1", "ref": at, "type": typ, "value": val, "formula": formula}, formula)
	return []any{cell}, []any{"Sheet1!" + at}, nil
}
