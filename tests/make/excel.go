package main

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The workbooks in tests/sources/excel were last saved by Microsoft Excel (docProps/app.xml), so the values cached
// in their formula cells are Excel's results: every one becomes an expected value, with the workbook's address
// upstream as the source. The case sends the workbook with those values taken out, so only recalculation can give
// them back.
//
// Formulas whose result Excel itself cannot reproduce on another machine or day are not tested: they and the
// cells of their array ranges become constants holding Excel's cached value, so the formulas that use them still
// are (excluded below) (tests/sources/excel/reference.json).
var corpora = []struct{ dir, url string }{
	{"ironcalc", "https://github.com/ironcalc/IronCalc/blob/v0.9.1/xlsx/tests/"},
	{"poi", "https://github.com/apache/poi/blob/REL_5_5_1/test-data/spreadsheet/"},
}

// excluded are the functions whose result depends on the time, chance, the machine, files, services or Excel's
// user interface, or on parts of a workbook this Gear does not calculate (tests/sources/excel/reference.json).
var excluded = []string{
	"NOW", "TODAY", "RAND", "RANDBETWEEN", "RANDARRAY",
	"INFO", "CELL",
	"WEBSERVICE", "FILTERXML", "STOCKHISTORY", "IMAGE", "PY", "COPILOT", "TRANSLATE", "DETECTLANGUAGE", "RTD",
	"CALL", "REGISTER.ID", "SQL.REQUEST", "EUROCONVERT", "FIELDVALUE", "ENTITY",
	"CUBEKPIMEMBER", "CUBEMEMBER", "CUBEMEMBERPROPERTY", "CUBERANKEDMEMBER", "CUBESET", "CUBESETCOUNT", "CUBEVALUE",
	"GETPIVOTDATA", "PIVOTBY", "GROUPBY", "PHONETIC",
	"TABLE",
}

var (
	reCell    = regexp.MustCompile(`(?s)<c\b[^>]*?(?:/>|>.*?</c>)`)
	reAttr    = regexp.MustCompile(`([\w:]+)="([^"]*)"`)
	reF       = regexp.MustCompile(`(?s)<f\b([^>]*?)(?:/>|>(.*?)</f>)`)
	reV       = regexp.MustCompile(`(?s)<v\b[^>/]*>(.*?)</v>`)
	reVEmpty  = regexp.MustCompile(`<v\b[^>]*/>`)
	reExtRef  = regexp.MustCompile(`\[\d+\]`)
	reXEscape = regexp.MustCompile(`_x([0-9A-Fa-f]{4})_`)
	reExcl    *regexp.Regexp
	// reExcelApp are the applications of Excel's own calculation engine; "Microsoft Excel Compatible / Openpyxl"
	// is not one (ISO/IEC 29500-1 15.2.12.3, the extended properties).
	reExcelApp = regexp.MustCompile(`<Application>(Microsoft (Macintosh )?Excel( Online)?|Excel Android)</Application>`)
)

func init() {
	var q []string
	for _, f := range excluded {
		q = append(q, regexp.QuoteMeta(f))
	}
	reExcl = regexp.MustCompile(`(?i)(^|[^A-Za-z0-9_.])(_xlfn\.|_xlws\.)?(` + strings.Join(q, "|") + `)\s*\(`)
}

type pkg struct {
	names []string
	parts map[string][]byte
}

func openPkg(b []byte) (*pkg, error) {
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return nil, err
	}
	p := &pkg{parts: map[string][]byte{}}
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(r)
		_ = r.Close()
		if err != nil {
			return nil, err
		}
		p.names = append(p.names, f.Name)
		p.parts[f.Name] = data
	}
	return p, nil
}

func (p *pkg) bytes() []byte {
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, n := range p.names {
		h := &zip.FileHeader{Name: n, Method: zip.Deflate, Modified: time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)}
		f, err := w.CreateHeader(h)
		if err == nil {
			_, err = f.Write(p.parts[n])
		}
		if err != nil {
			panic(err)
		}
	}
	if err := w.Close(); err != nil {
		panic(err)
	}
	return b.Bytes()
}

func attrs(s string) map[string]string {
	m := map[string]string{}
	for _, a := range reAttr.FindAllStringSubmatch(s, -1) {
		m[a[1]] = a[2]
	}
	return m
}

// text decodes XML character data and the _xHHHH_ escapes of ISO/IEC 29500-1 22.9.2.19. A line break written as
// CR LF or CR is read as LF, as every XML processor reads it (XML 1.0 section 2.11); a CR written as &#13; stays.
func text(s string) string {
	s = strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(s)
	s = html.UnescapeString(s)
	return reXEscape.ReplaceAllStringFunc(s, func(m string) string {
		n, _ := strconv.ParseUint(m[2:6], 16, 32)
		return string(rune(n))
	})
}

func sharedStrings(b []byte) []string {
	var out []string
	d := xml.NewDecoder(bytes.NewReader(b))
	var cur strings.Builder
	in, rph := false, false
	for {
		t, err := d.Token()
		if err != nil {
			return out
		}
		switch e := t.(type) {
		case xml.StartElement:
			switch e.Name.Local {
			case "si":
				in = true
				cur.Reset()
			case "rPh":
				rph = true
			}
		case xml.EndElement:
			switch e.Name.Local {
			case "si":
				in = false
				out = append(out, reXEscape.ReplaceAllStringFunc(cur.String(), func(m string) string {
					n, _ := strconv.ParseUint(m[2:6], 16, 32)
					return string(rune(n))
				}))
			case "rPh":
				rph = false
			}
		case xml.CharData:
			if in && !rph {
				cur.Write(e)
			}
		}
	}
}

type sheetPart struct{ name, part string }

func sheets(p *pkg) []sheetPart {
	rels := map[string]string{}
	for _, m := range regexp.MustCompile(`<Relationship\b[^>]*>`).FindAllString(string(p.parts["xl/_rels/workbook.xml.rels"]), -1) {
		a := attrs(m)
		t := a["Target"]
		if strings.HasPrefix(t, "/") {
			t = t[1:]
		} else {
			t = path.Join("xl", t)
		}
		rels[a["Id"]] = t
	}
	var out []sheetPart
	for _, m := range regexp.MustCompile(`<sheet\b[^>]*>`).FindAllString(string(p.parts["xl/workbook.xml"]), -1) {
		a := attrs(m)
		if part := rels[a["r:id"]]; part != "" {
			if _, ok := p.parts[part]; ok && strings.Contains(part, "worksheets/") {
				out = append(out, sheetPart{text(a["name"]), part})
			}
		}
	}
	return out
}

type rng struct{ r1, c1, r2, c2 int }

func cellRC(ref string) (int, int) {
	r, c := 0, 0
	for _, ch := range strings.ToUpper(strings.ReplaceAll(ref, "$", "")) {
		switch {
		case ch >= 'A' && ch <= 'Z':
			c = c*26 + int(ch-'A'+1)
		case ch >= '0' && ch <= '9':
			r = r*10 + int(ch-'0')
		}
	}
	return r, c
}

func parseRange(s string) rng {
	a, b, ok := strings.Cut(s, ":")
	if !ok {
		b = a
	}
	r1, c1 := cellRC(a)
	r2, c2 := cellRC(b)
	return rng{r1, c1, r2, c2}
}

func (g rng) has(r, c int) bool { return r >= g.r1 && r <= g.r2 && c >= g.c1 && c <= g.c2 }

func colName(c int) string {
	s := ""
	for c > 0 {
		c--
		s = string(rune('A'+c%26)) + s
		c /= 26
	}
	return s
}

type cellValue struct{ typ, value string }

// cached reads the value a cell holds: its type and value in the contract's form (ISO/IEC 29500-1 18.3.1.4).
func cached(t, v string, isPresent bool, sst []string) cellValue {
	switch t {
	case "s":
		i, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil || i < 0 || i >= len(sst) {
			return cellValue{"string", ""}
		}
		return cellValue{"string", sst[i]}
	case "str":
		return cellValue{"string", text(v)}
	case "b":
		if strings.TrimSpace(v) == "1" {
			return cellValue{"boolean", "TRUE"}
		}
		return cellValue{"boolean", "FALSE"}
	case "e":
		return cellValue{"error", text(v)}
	}
	if !isPresent {
		return cellValue{"empty", ""}
	}
	x, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
	if err != nil {
		return cellValue{"empty", ""}
	}
	return cellValue{"number", number(x)}
}

type excelCase struct {
	source, file, note string
	// rel is the workbook's path under tests/sources/excel; app and version are the application and its version
	// that last saved it (docProps/app.xml Application and AppVersion) (tests/sources/excel/reference.json).
	rel, app, version string
	date1904          bool
	cells             []any
}

// corpusCases makes one case for every workbook of tests/sources/excel, in path order (tests/sources/excel/reference.json).
func corpusCases(sources string) ([]excelCase, error) {
	var out []excelCase
	for _, c := range corpora {
		dir := filepath.Join(sources, "excel", c.dir)
		var files []string
		err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err == nil && strings.HasSuffix(p, ".xlsx") {
				files = append(files, p)
			}
			return err
		})
		if err != nil {
			return nil, err
		}
		slices.Sort(files)
		for _, f := range files {
			rel, _ := filepath.Rel(dir, f)
			rel = filepath.ToSlash(rel)
			b, err := os.ReadFile(f)
			if err != nil {
				return nil, err
			}
			ec, err := corpusCase(b)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", f, err)
			}
			if len(ec.cells) == 0 {
				continue
			}
			ec.source = c.url + rel
			ec.rel = c.dir + "/" + rel
			ec.note = c.dir + "/" + rel + ": Excel's cached values"
			out = append(out, ec)
		}
	}
	return out, nil
}

func corpusCase(b []byte) (excelCase, error) {
	p, err := openPkg(b)
	if err != nil {
		return excelCase{}, err
	}
	app := string(p.parts["docProps/app.xml"])
	if !reExcelApp.MatchString(app) {
		return excelCase{}, fmt.Errorf("not saved by Microsoft Excel")
	}
	wb := string(p.parts["xl/workbook.xml"])
	if strings.Contains(wb, `calcMode="manual"`) {
		return excelCase{}, fmt.Errorf("manual calculation: the cached values may be stale")
	}
	ec := excelCase{date1904: regexp.MustCompile(`date1904="(1|true)"`).MatchString(wb), app: reExcelApp.FindStringSubmatch(app)[1]}
	if v := regexp.MustCompile(`<AppVersion>([^<]*)</AppVersion>`).FindStringSubmatch(app); v != nil {
		ec.version = v[1]
	}
	sst := sharedStrings(p.parts["xl/sharedStrings.xml"])
	dynamic := strings.Contains(string(p.parts["xl/metadata.xml"]), "fDynamic=\"1\"")
	for _, sh := range sheets(p) {
		xmlText := string(p.parts[sh.part])
		cells := reCell.FindAllStringIndex(xmlText, -1)
		type arr struct {
			g        rng
			excluded bool
			dynamic  bool
			formula  string
		}
		var arrays []arr
		exclShared := map[string]bool{}
		sharedText := map[string]string{}
		for _, ix := range cells {
			cell := xmlText[ix[0]:ix[1]]
			fm := reF.FindStringSubmatch(cell)
			if fm == nil {
				continue
			}
			fa := attrs(fm[1])
			ex := reExcl.MatchString(text(fm[2])) || reExtRef.MatchString(fm[2]) || fa["t"] == "dataTable"
			if fa["t"] == "shared" && fm[2] != "" {
				exclShared[fa["si"]] = exclShared[fa["si"]] || ex
				sharedText[fa["si"]] = text(fm[2])
			}
			if fa["t"] == "array" && fa["ref"] != "" {
				ca := attrs(cell[:strings.Index(cell, ">")])
				arrays = append(arrays, arr{parseRange(fa["ref"]), ex, dynamic && ca["cm"] != "", text(fm[2])})
			}
		}
		inArray := func(r, c int) (arr, bool) {
			for _, a := range arrays {
				if a.g.has(r, c) {
					return a, true
				}
			}
			return arr{}, false
		}
		var nb strings.Builder
		last := 0
		for _, ix := range cells {
			cell := xmlText[ix[0]:ix[1]]
			nb.WriteString(xmlText[last:ix[0]])
			last = ix[1]
			end := strings.Index(cell, ">")
			ca := attrs(cell[:end])
			ref := ca["r"]
			r, c := cellRC(ref)
			fm := reF.FindStringSubmatch(cell)
			a, isArr := inArray(r, c)
			if fm == nil && !isArr {
				nb.WriteString(cell)
				continue
			}
			var fa map[string]string
			ftext := ""
			if fm != nil {
				fa = attrs(fm[1])
				ftext = text(fm[2])
			}
			ex := false
			switch {
			case fm != nil && fa["t"] == "array":
				ex = a.excluded
			case fm != nil && isArr && ftext == "" && fa["t"] != "shared":
				// An empty f element (<f ca="1"/>) in the other cells of an array range belongs to the range.
				// (ISO/IEC 29500-1 18.3.1.40)
				ex = a.excluded
			case fm != nil:
				ex = reExcl.MatchString(ftext) || reExtRef.MatchString(fm[2]) || fa["t"] == "dataTable" ||
					(fa["t"] == "shared" && exclShared[fa["si"]])
			default:
				ex = a.excluded
			}
			vm := reV.FindStringSubmatch(cell)
			v, hasV := "", vm != nil || reVEmpty.MatchString(cell)
			if vm != nil {
				v = vm[1]
			}
			if ex {
				// Excel's result stays as a constant: drop the formula, a str result becomes an inline string (tests/sources/excel/reference.json).
				out := cell
				if fm != nil {
					out = strings.Replace(out, fm[0], "", 1)
				}
				if ca["t"] == "str" {
					out = strings.Replace(out, ` t="str"`, ` t="inlineStr"`, 1)
					if vm != nil {
						out = strings.Replace(out, vm[0], `<is><t xml:space="preserve">`+vm[1]+`</t></is>`, 1)
					}
				}
				nb.WriteString(out)
				continue
			}
			val := cached(ca["t"], v, hasV, sst)
			res := m{"sheet": sh.name, "ref": ref, "type": val.typ}
			if val.typ != "empty" {
				res["value"] = val.value
			}
			if fm != nil {
				f := ftext
				if f == "" && fa["t"] == "shared" {
					f = ""
				}
				res["formula"] = f
				if fa["t"] == "array" && a.dynamic && (a.g.r1 != a.g.r2 || a.g.c1 != a.g.c2) {
					res["spill"] = fa["ref"]
				}
			}
			calc := ftext
			switch {
			case fm != nil && fa["t"] == "shared" && ftext == "":
				calc = sharedText[fa["si"]]
			case fm == nil:
				calc = a.formula
			}
			ec.cells = append(ec.cells, withTolerance(res, calc))
			out := cell
			if vm != nil {
				out = strings.Replace(out, vm[0], "", 1)
			}
			out = reVEmpty.ReplaceAllString(out, "")
			// The cell's type describes the cached value: without the value it goes too, as when a producer writes
			// a formula it has not calculated (a t="e" or t="str" with no <v> is refused by some readers) (tests/sources/excel/reference.json).
			if t, ok := ca["t"]; ok {
				e := strings.Index(out, ">")
				out = strings.Replace(out[:e], ` t="`+t+`"`, "", 1) + out[e:]
			}
			nb.WriteString(out)
		}
		nb.WriteString(xmlText[last:])
		p.parts[sh.part] = []byte(nb.String())
	}
	ec.file = base64.StdEncoding.EncodeToString(p.bytes())
	return ec, nil
}

type m = map[string]any

func (e excelCase) json() m {
	c := m{
		"note":     e.note,
		"source":   e.source,
		"file":     e.file,
		"valid":    true,
		"problems": []any{},
		"date1904": e.date1904,
		"cells":    e.cells,
	}
	return c
}

// excelReference is tests/sources/excel/reference.json, the record of Microsoft Excel's output as a reference
// (devkit's README, candidates.yaml roles; launchpad docs/platform/gears.md section 2.4): the values Excel cached in
// each workbook of tests/sources/excel when it last saved it, which the workbook's case expects. The values stay in
// the workbooks; each entry names one, the application and version that saved it and how many values its case
// expects.
func excelReference(cases []excelCase) m {
	var entries []any
	for _, c := range cases {
		e := m{"file": c.rel, "application": c.app, "cells": len(c.cells), "source": c.source}
		if c.version != "" {
			e["app_version"] = c.version
		}
		entries = append(entries, e)
	}
	return m{
		"reference": m{
			"name":     "Microsoft Excel",
			"version":  "each entry's app_version (docProps/app.xml AppVersion): 12.0000 (Excel 2007) to 16.0300 (Microsoft 365)",
			"runtime":  "each entry's application (docProps/app.xml Application): Excel for Windows, Mac, the web and Android",
			"settings": "automatic calculation (workbooks in manual calculation are left out); the values cached in the formula cells (the v elements) when Excel saved the workbook",
		},
		"entries": entries,
	}
}
