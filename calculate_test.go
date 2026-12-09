package formula

import (
	"math"
	"slices"
	"testing"
)

// Numbers are written rounded to 15 significant digits as ECMAScript's Number::toString writes them
// (contract/openapi.yaml; ECMA-262 6.1.6.1.20 for the examples).
func TestNumberText(t *testing.T) {
	for _, c := range []struct {
		x    float64
		want string
	}{
		{0.1 + 0.2, "0.3"},
		{1234.5, "1234.5"},
		{1e21, "1e+21"},
		{1.5e-8, "1.5e-8"},
		{1e-7, "1e-7"},
		{123456789012345678, "123456789012346000"},
		{-2.5, "-2.5"},
		{math.Copysign(0, -1), "0"},
		{0.000001, "0.000001"},
	} {
		if got := number(c.x); got != c.want {
			t.Errorf("number(%v) = %s, want %s", c.x, got, c.want)
		}
	}
}

// The functions a formula calls, outside strings, quoted sheet names and structured references, without the file
// format's prefixes and LAMBDA parameters ([MS-XLSX] 2.2.2, https://learn.microsoft.com/en-us/openspecs/office_standards/ms-xlsx/).
func TestCalls(t *testing.T) {
	for _, c := range []struct {
		f    string
		want []string
	}{
		{`SUM(A1,_xlfn.XLOOKUP(1,B:B,C:C))`, []string{"SUM", "XLOOKUP"}},
		{`"WEBSERVICE(x)"&'It''s(1)'!A1`, nil},
		{`Table1[[#This Row],[Q(1)]]+LEN("a")`, []string{"LEN"}},
		{`_xlfn.LAMBDA(_xlpm.f,_xlpm.f(2))(ABS)`, []string{"LAMBDA"}},
		{`_xludf.MYFN(1)`, []string{"MYFN"}},
	} {
		if got := calls(c.f); !slices.Equal(got, c.want) {
			t.Errorf("calls(%s) = %v, want %v", c.f, got, c.want)
		}
	}
}

// References of outputs and cells: A1 notation with optional $, whole columns and rows, sheet names quoted with
// doubled quotes (ISO/IEC 29500-1 18.17.2).
func TestReferences(t *testing.T) {
	if r1, c1, r2, c2, ok := parseRange("$B$3:A1"); !ok || r1 != 0 || c1 != 0 || r2 != 2 || c2 != 1 {
		t.Errorf("B3:A1 = %d %d %d %d %v", r1, c1, r2, c2, ok)
	}
	if _, c1, r2, c2, ok := parseRange("C:C"); !ok || c1 != 2 || c2 != 2 || r2 != maxRows-1 {
		t.Errorf("C:C = %d %d %d %v", c1, r2, c2, ok)
	}
	if r1, _, r2, c2, ok := parseRange("2:3"); !ok || r1 != 1 || r2 != 2 || c2 != maxCols-1 {
		t.Errorf("2:3 = %d %d %d %v", r1, r2, c2, ok)
	}
	for _, bad := range []string{"A0", "XFE1", "A1048577", "1A", ""} {
		if _, _, ok := parseCell(bad); ok {
			t.Errorf("%q parses", bad)
		}
	}
	if s, ref, ok := splitSheet("'It''s'!B2:D9"); !ok || s != "It's" || ref != "B2:D9" {
		t.Errorf("split = %q %q %v", s, ref, ok)
	}
	for name, want := range map[string]string{"Sheet1": "Sheet1", "My sheet": "'My sheet'", "It's": "'It''s'", "A1": "'A1'", "2024": "'2024'"} {
		if got := sheetRef(name); got != want {
			t.Errorf("sheetRef(%q) = %s, want %s", name, got, want)
		}
	}
	if got := cellRef(0, 16383); got != "XFD1" {
		t.Errorf("cellRef = %s", got)
	}
}

// The Excel a file's behaviour follows: Mac for Excel for Mac's files, Windows for another Excel's, Mac otherwise
// (contract/openapi.yaml, info.description).
func TestProfileFor(t *testing.T) {
	for app, want := range map[string]string{
		"<Properties><Application>Microsoft Macintosh Excel</Application></Properties>": "mac-365-en_US",
		"<Properties><Application>Microsoft Excel</Application></Properties>":           "win-365-en_US",
		"<Properties><Application>Microsoft Excel Online</Application></Properties>":    "win-365-en_US",
		"<Properties><Application>LibreOffice</Application></Properties>":               "mac-365-en_US",
		"": "mac-365-en_US",
	} {
		if got := profileFor([]byte(app)); got != want {
			t.Errorf("profileFor(%s) = %s, want %s", app, got, want)
		}
	}
}
