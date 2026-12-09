package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// The examples of Microsoft's function reference (tests/sources/microsoft/examples.json, written by extract.py
// there: the input cells the formulas use, the formulas and the printed results, without the pages' prose): each
// table's inputs go at their places from A1 of an empty sheet, as the pages say, and every formula row becomes one
// case with the result the page prints. The page shows results formatted, so a number is compared as shown: the
// formula is wrapped in ROUND to the decimals shown (two more for a percentage), a date in INT. Results the
// pages show in a way that cannot be read back as one value (several values, times, prose) are left out, as are
// rows listed in skipped with the reason.

type msPage struct {
	Functions []string  `json:"functions"`
	URL       string    `json:"url"`
	Tables    []msTable `json:"tables"`
}

type msTable struct {
	Cells    map[string]string `json:"cells"`
	Examples []struct {
		Row     int    `json:"row"`
		Formula string `json:"formula"`
		Result  string `json:"result"`
	} `json:"examples"`
}

// skipped are the example rows that cannot be cases, by page and formula, with the reason (tests/sources/microsoft/examples.json).
var usedSkips = map[string]bool{}

var skipped = map[string]string{
	"https://support.microsoft.com/en-us/excel/functions/count-function COUNT(A5:A6)":                     "A5 and A6 hold TRUE and #DIV/0!, neither of which COUNT counts in a reference (the same page says so), so it is 0, not the page's 1",
	"https://support.microsoft.com/en-us/excel/functions/arraytotext-function ARRAYTOTEXT(A2:B4,0)":       "the result shows B4 as its currency format writes it (1,123), which the case's cells, values without formats, cannot carry",
	"https://support.microsoft.com/en-us/excel/functions/arraytotext-function ARRAYTOTEXT(A2:B4,1)":       "the result shows B4 as its currency format writes it (1,123), which the case's cells, values without formats, cannot carry",
	"https://support.microsoft.com/en-us/excel/functions/averagea-function AVERAGEA(A2:A5,A7)":            "the page's 5.6 counts the empty cell A7, which AVERAGEA ignores as the same page says: (10+7+9+2)/4 is 7",
	"https://support.microsoft.com/en-us/excel/functions/index-function INDEX({1,2 ; 3,4},0,2)":           "column 2 of the array is two values, which Excel 365 spills (dynamic arrays); the page shows only the first",
	"https://support.microsoft.com/en-us/excel/functions/mode-mult-function MODE.MULT(A2:A13)":            "MODE.MULT returns every mode, 1, 2 and 3, which Excel 365 spills (dynamic arrays); the page shows only the first",
	"https://support.microsoft.com/en-us/excel/functions/linest-function SUM(LINEST(B1:B6, A1:A6)*{9,1})": "the ranges include the table's header row (Month, Sales), so in the table as shown the formula is #VALUE!",
	"https://support.microsoft.com/en-us/excel/functions/isformula-function 3/0":                          "the Formula column holds the cell ISFORMULA looks at and Result is ISFORMULA's answer, not the formula's value",
	"https://support.microsoft.com/en-us/excel/functions/indirect-function INDIRECT(A4)":                  "uses the defined name George, which the page's workbook has and its table does not show",
	"https://support.microsoft.com/en-us/excel/functions/chisq-inv-function CHISQ.INV(0.93,1)":            "the page cuts the value off instead of rounding it: CHISQ.INV(0.93,1) = NORM.S.INV(0.965)^2 = 3.28302028676, shown to 9 decimals as 3.283020287",
}

var (
	reNumber = regexp.MustCompile(`^(-|\()?(?:\$ ?)?(-)?(\d{1,3}(,\d{3})+|\d+)?(\.\d+)?(E[+-]?\d+)?(%)?\)?$`)
	reDate   = regexp.MustCompile(`^(\d{1,2})/(\d{1,2})/(\d{2}|\d{4})$`)
	reDate2  = regexp.MustCompile(`^(\d{1,2})-(Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec)-(\d{2}|\d{4})$`)
	reCall   = regexp.MustCompile(`([A-Za-z_][A-Za-z0-9._]*)\(`)
	reError  = regexp.MustCompile(`^#(NULL!|DIV/0!|VALUE!|REF!|NAME\?|NUM!|N/A|SPILL!|CALC!|GETTING_DATA|FIELD!|BLOCKED!|CONNECT!|UNKNOWN!|BUSY!)$`)
	reTopFn  = regexp.MustCompile(`^(?i)(_xlfn\.)?([A-Z][A-Z0-9.]*)\(`)
	reTime   = regexp.MustCompile(`(?i)^\d{1,2}:\d{2}(:\d{2})?( ?[AP]M)?$`)
)

// textFunctions return text even when it looks like a number ("$1,234.57", "12") (tests/sources/microsoft/examples.json).
var textFunctions = map[string]bool{}

func init() {
	for _, f := range strings.Fields(`TEXT DOLLAR FIXED CONCAT CONCATENATE TEXTJOIN LEFT RIGHT MID LEFTB RIGHTB MIDB
		SUBSTITUTE REPLACE REPLACEB REPT TRIM CLEAN UPPER LOWER PROPER CHAR UNICHAR T DEC2BIN DEC2HEX DEC2OCT BIN2HEX
		BIN2OCT HEX2BIN HEX2OCT OCT2BIN OCT2HEX BASE ROMAN ADDRESS FORMULATEXT TEXTBEFORE TEXTAFTER VALUETOTEXT
		ARRAYTOTEXT BAHTTEXT COMPLEX IMSUM IMSUB IMPRODUCT IMDIV IMPOWER IMSQRT IMEXP IMLN IMLOG10 IMLOG2 IMSIN IMCOS
		IMTAN IMSINH IMCOSH IMSEC IMSECH IMCSC IMCSCH IMCOT IMCONJUGATE ENCODEURL REGEXEXTRACT REGEXREPLACE ASC DBCS
		JIS`) {
		textFunctions[f] = true
	}
}

// excelNumber reads a value typed into a cell the way Excel's en-US input does: 8% is 0.08, ($1,037.03) is
// -1037.03; decimals is the number of decimals shown, counting a percentage's two.
func excelNumber(s string) (x float64, decimals int, ok bool) {
	g := reNumber.FindStringSubmatch(s)
	if g == nil || (g[3] == "" && g[5] == "") {
		return 0, 0, false
	}
	if (g[1] == "(") != strings.HasSuffix(s, ")") {
		return 0, 0, false
	}
	t := strings.ReplaceAll(g[3], ",", "") + g[5] + g[6]
	x, err := strconv.ParseFloat(t, 64)
	if err != nil {
		return 0, 0, false
	}
	if g[5] != "" {
		decimals = len(g[5]) - 1
	}
	if g[1] != "" || g[2] != "" {
		x = -x
	}
	if g[7] != "" {
		x /= 100
		decimals += 2
	}
	if g[6] != "" {
		decimals = -1
	}
	return x, decimals, true
}

// serial is the 1900-system serial of an en-US date m/d/yyyy (after 28 February 1900, where Excel counts the 29th).
// (https://learn.microsoft.com/en-us/troubleshoot/microsoft-365-apps/excel/wrongly-assumes-1900-is-leap-year)
func serial(s string) (int, bool) {
	var mo, d, y int
	if g := reDate.FindStringSubmatch(s); g != nil {
		mo, _ = strconv.Atoi(g[1])
		d, _ = strconv.Atoi(g[2])
		y, _ = strconv.Atoi(g[3])
	} else if g := reDate2.FindStringSubmatch(s); g != nil {
		d, _ = strconv.Atoi(g[1])
		mo = strings.Index("JanFebMarAprMayJunJulAugSepOctNovDec", g[2])/3 + 1
		y, _ = strconv.Atoi(g[3])
	} else {
		return 0, false
	}
	if y < 100 {
		// Two-digit years: 00-29 are 2000-2029, 30-99 are 1930-1999 (https://learn.microsoft.com/en-us/office/troubleshoot/excel/two-digit-year-numbers).
		y += 2000
		if y >= 2030 {
			y -= 100
		}
	}
	t := time.Date(y, time.Month(mo), d, 0, 0, 0, 0, time.UTC)
	if t.Month() != time.Month(mo) || y < 1900 {
		return 0, false
	}
	n := int(t.Sub(time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)).Hours() / 24)
	if n <= 60 {
		n--
	}
	return n, n >= 1
}

// input is what Excel holds after the text is typed into a cell (tests/sources/microsoft/examples.json).
func input(ref, s string) m {
	s = strings.TrimSpace(s)
	switch {
	case strings.HasPrefix(s, "=") && len(s) > 1:
		return m{"ref": ref, "formula": formulaText(s)}
	case strings.EqualFold(s, "TRUE"), strings.EqualFold(s, "FALSE"):
		return m{"ref": ref, "type": "boolean", "value": strings.ToUpper(s)}
	case reError.MatchString(s):
		return m{"ref": ref, "type": "error", "value": s}
	}
	if x, _, ok := excelNumber(s); ok {
		return m{"ref": ref, "type": "number", "value": jsNumber(x)}
	}
	if n, ok := serial(s); ok {
		return m{"ref": ref, "type": "number", "value": strconv.Itoa(n)}
	}
	return m{"ref": ref, "type": "string", "value": s}
}

func formulaText(s string) string {
	s = strings.TrimPrefix(strings.TrimSpace(s), "=")
	return strings.NewReplacer("\u201c", `"`, "\u201d", `"`, "\u2019", "'", "\u2018", "'", "\u00a0", " ", "\u2212", "-", "\u2060", "", "\u200b", "").Replace(s)
}

// expected turns a printed result into the formula to send and the result to expect; ok is false when the
// printed result cannot be read back as one value (tests/sources/microsoft/examples.json).
func expected(formula, result string) (string, m, bool) {
	r := strings.TrimSpace(result)
	if v, rest, ok := strings.Cut(r, " "); ok && len(strings.Fields(rest)) >= 3 && strings.ContainsAny(rest, "abcdefghijklmnopqrstuvwxyz") {
		// A value followed by an explanation ("91 In criteria_range1 the cells ..."): the value (tests/sources/microsoft/examples.json).
		if _, _, num := excelNumber(v); num || reError.MatchString(v) || strings.EqualFold(v, "TRUE") || strings.EqualFold(v, "FALSE") {
			r = v
		}
	}
	top := ""
	if g := reTopFn.FindStringSubmatch(formula); g != nil {
		top = strings.ToUpper(g[2])
	}
	switch {
	case r == "":
		return "", nil, false
	case reError.MatchString(r):
		return formula, m{"type": "error", "value": r}, true
	case strings.EqualFold(r, "TRUE"), strings.EqualFold(r, "FALSE"):
		return formula, m{"type": "boolean", "value": strings.ToUpper(r)}, true
	case reTime.MatchString(r):
		return "", nil, false
	}
	if textFunctions[top] {
		return formula, m{"type": "string", "value": r}, true
	}
	if x, dec, ok := excelNumber(r); ok {
		switch {
		case dec < 0:
			digits := len(strings.TrimLeft(strings.ReplaceAll(strings.Split(strings.ToUpper(r), "E")[0], ".", ""), "-"))
			return fmt.Sprintf("ROUND((%s)/1E%d,%d)*1E%d", formula, exponent(x), digits-1, exponent(x)), m{"type": "number", "value": jsNumber(x)}, true
		default:
			return fmt.Sprintf("ROUND(%s,%d)", formula, dec), m{"type": "number", "value": jsNumber(math.Round(x*math.Pow10(dec)) / math.Pow10(dec))}, true
		}
	}
	if n, ok := serial(r); ok {
		return fmt.Sprintf("INT(%s)", formula), m{"type": "number", "value": strconv.Itoa(n)}, true
	}
	if strings.ContainsAny(r, "\n") || len(strings.Fields(r)) >= 4 {
		return "", nil, false
	}
	return formula, m{"type": "string", "value": r}, true
}

func exponent(x float64) int {
	if x == 0 {
		return 0
	}
	return int(math.Floor(math.Log10(math.Abs(x))))
}

// callsOnlyFunctions tells whether every name the formula calls is one of Excel's functions and none is excluded:
// examples that call names defined elsewhere in their workbook (LAMBDA names, data types' methods) cannot be cases.
// (tests/sources/microsoft/functions.json)
func callsOnlyFunctions(formula string, functions map[string]string) bool {
	for _, g := range reCall.FindAllStringSubmatch(formula, -1) {
		name := strings.ToUpper(strings.TrimPrefix(strings.TrimPrefix(strings.ToLower(g[1]), "_xlfn."), "_xlws."))
		if _, ok := functions[name]; !ok || reExcl.MatchString(name+"(") {
			return false
		}
	}
	return true
}

func microsoftCases(sources string) ([]m, error) {
	b, err := os.ReadFile(sources + "/microsoft/examples.json")
	if err != nil {
		return nil, err
	}
	fb, err := os.ReadFile(sources + "/microsoft/functions.json")
	if err != nil {
		return nil, err
	}
	functions := map[string]string{}
	if err := json.Unmarshal(fb, &functions); err != nil {
		return nil, err
	}
	var pages []msPage
	if err := json.Unmarshal(b, &pages); err != nil {
		return nil, err
	}
	var out []m
	for _, p := range pages {
		for _, t := range p.Tables {
			out = append(out, tableCases(p, t, functions)...)
		}
	}
	for k := range skipped {
		if !usedSkips[k] {
			return nil, fmt.Errorf("skipped names no example: %s", k)
		}
	}
	return out, nil
}

func tableCases(p msPage, t msTable, functions map[string]string) []m {
	var data []m
	for ref, s := range t.Cells {
		data = append(data, input(ref, s))
	}
	var out []m
	for _, f := range t.Examples {
		formula0 := formulaText(f.Formula)
		key := p.URL + " " + formula0
		if _, skip := skipped[key]; skip {
			usedSkips[key] = true
			continue
		}
		if !callsOnlyFunctions(formula0, functions) {
			continue
		}
		formula, want, ok := expected(formula0, f.Result)
		if !ok {
			continue
		}
		ref := "A" + strconv.Itoa(f.Row)
		cells := append(append([]m{}, data...), m{"ref": ref, "formula": formula})
		var cellsAny []any
		for _, c := range sortedCells(cells) {
			cellsAny = append(cellsAny, c)
		}
		res := m{"sheet": "Sheet1", "ref": ref, "formula": formula}
		for k, v := range want {
			res[k] = v
		}
		res = withTolerance(res, formula)
		out = append(out, m{
			"note":     fmt.Sprintf("%s example =%s, shown as %s", strings.Join(p.Functions, ", "), formula0, f.Result),
			"source":   p.URL,
			"sheets":   []any{m{"name": "Sheet1", "cells": cellsAny}},
			"outputs":  []any{"Sheet1!" + ref},
			"valid":    true,
			"problems": []any{},
			"date1904": false,
			"cells":    []any{res},
		})
	}
	return out
}

func sortedCells(cells []m) []m {
	out := append([]m{}, cells...)
	key := func(c m) [2]int {
		ref, _ := c["ref"].(string)
		r, col := cellRC(ref)
		return [2]int{r, col}
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0; j-- {
			a, b := key(out[j-1]), key(out[j])
			if a[0] < b[0] || (a[0] == b[0] && a[1] <= b[1]) {
				break
			}
			out[j-1], out[j] = out[j], out[j-1]
		}
	}
	return out
}
