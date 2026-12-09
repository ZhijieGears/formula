package formula

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/ZhijieGears/formula/engine"
	"github.com/ZhijieGears/formula/gen"
)

// RequestError is a request that cannot be processed at all, the only kind that is an error (contract/openapi.yaml).
type RequestError struct{ Detail string }

func (e *RequestError) Error() string { return e.Detail }

func badRequest(format string, args ...any) error {
	return &RequestError{Detail: fmt.Sprintf(format, args...)}
}

// Excel's grid: 1048576 rows and 16384 columns, XFD
// (https://support.microsoft.com/en-us/office/excel-specifications-and-limits-1672b34d-7043-467e-8e27-269d656771c3).
const (
	maxRows = 1 << 20
	maxCols = 1 << 14
)

func (g *Gear) Calculate(ctx context.Context, req *gen.CalculateRequest) (*gen.CalculateOK, error) {
	e, err := g.engine()
	if err != nil {
		return nil, err
	}
	if e.missing != nil {
		return nil, e.missing
	}
	out := make([]gen.WorkbookResult, len(req.Workbooks))
	for i := range req.Workbooks {
		if out[i], err = g.calculate(ctx, e.e, &req.Workbooks[i]); err != nil {
			var re *RequestError
			if errors.As(err, &re) {
				re.Detail = fmt.Sprintf("workbooks[%d]: %s", i, re.Detail)
			}
			return nil, err
		}
	}
	return &gen.CalculateOK{Results: out}, nil
}

func (g *Gear) calculate(ctx context.Context, e *engine.Engine, w *gen.Workbook) (gen.WorkbookResult, error) {
	if w.File == nil && len(w.Sheets) == 0 {
		return gen.WorkbookResult{}, badRequest("neither a file nor sheets")
	}
	q, err := request(w)
	if err != nil {
		return gen.WorkbookResult{}, err
	}
	var app []byte
	if w.File != nil {
		var p gen.FileProblem
		if p, app = checkPackage(w.File, g.limits); p != "" {
			return gen.WorkbookResult{Valid: false, Problems: []gen.FileProblem{p}}, nil
		}
	}
	q.Profile = profileFor(app)
	res, err := e.Calc(ctx, q)
	switch {
	case errors.Is(err, engine.ErrLoad):
		return gen.WorkbookResult{Valid: false, Problems: []gen.FileProblem{problemMalformed}}, nil
	case errors.Is(err, engine.ErrApply):
		return gen.WorkbookResult{}, &RequestError{Detail: err.Error()}
	case err != nil:
		return gen.WorkbookResult{}, err
	}
	cells, err := outputs(res, w.Outputs)
	if err != nil {
		return gen.WorkbookResult{}, err
	}
	r := gen.WorkbookResult{Valid: true, Problems: []gen.FileProblem{}, Date1904: gen.NewOptBool(res.Date1904), Cells: cells}
	for _, c := range res.Circular {
		r.Circular = append(r.Circular, sheetRef(res.Sheets[c.Sheet].Name)+"!"+cellRef(c.Row, c.Col))
	}
	r.Unsupported = unsupported(e, res, w.Names)
	if w.ReturnFile.Value {
		r.File = gen.NewOptString(base64.StdEncoding.EncodeToString(res.File))
	}
	return r, nil
}

func request(w *gen.Workbook) (*engine.Request, error) {
	q := &engine.Request{File: w.File, HasFile: w.File != nil, ReturnFile: w.ReturnFile.Value}
	if w.Date1904.Set {
		v := w.Date1904.Value
		q.Date1904 = &v
	}
	if it, ok := w.Iteration.Get(); ok {
		q.SetIteration, q.Iteration = true, it.Enabled
		q.MaxCount = uint32(it.MaxCount.Or(100)) //nolint:gosec // 1 to 32767 by the contract
		change := it.MaxChange.Or("0.001")
		v, err := strconv.ParseFloat(change, 64)
		if err != nil || v < 0 || math.IsInf(v, 0) {
			return nil, badRequest("iteration.max_change %q is not a decimal number", change)
		}
		q.MaxChange = v
	}
	for _, s := range w.Sheets {
		sheet := engine.Sheet{Name: s.Name, Cells: make([]engine.Cell, 0, len(s.Cells))}
		for _, c := range s.Cells {
			row, col, ok := parseCell(c.Ref)
			if !ok {
				return nil, badRequest("sheet %s: %q is not a cell reference", s.Name, c.Ref)
			}
			cell, err := inputCell(row, col, c)
			if err != nil {
				return nil, badRequest("%s!%s: %v", s.Name, c.Ref, err)
			}
			sheet.Cells = append(sheet.Cells, cell)
		}
		q.Sheets = append(q.Sheets, sheet)
	}
	for _, n := range w.Names {
		q.Names = append(q.Names, engine.Name{Name: n.Name, Sheet: n.Sheet.Value, Value: n.Value})
	}
	return q, nil
}

func inputCell(row, col uint32, c gen.CellInput) (engine.Cell, error) {
	cell := engine.Cell{Row: row, Col: col}
	if f, ok := c.Formula.Get(); ok {
		if c.Type.Set || c.Value.Set {
			return cell, errors.New("a formula and a constant")
		}
		cell.Kind, cell.Text = engine.Formula, f
		if a, ok := c.Array.Get(); ok {
			r1, c1, r2, c2, ok := parseRange(a)
			if !ok || r1 != row || c1 != col {
				return cell, fmt.Errorf("array %q is not a range starting at the cell", a)
			}
			cell.Kind, cell.LastRow, cell.LastCol = engine.Array, r2, c2
		}
		return cell, nil
	}
	if c.Array.Set {
		return cell, errors.New("array without a formula")
	}
	t, ok := c.Type.Get()
	if !ok {
		if c.Value.Set {
			return cell, errors.New("a value without a type")
		}
		cell.Kind = engine.Empty
		return cell, nil
	}
	v := c.Value.Value
	switch t {
	case gen.CellInputTypeNumber:
		x, err := strconv.ParseFloat(v, 64)
		if err != nil || math.IsInf(x, 0) {
			return cell, fmt.Errorf("%q is not a decimal number", v)
		}
		cell.Kind, cell.Num = engine.Number, x
	case gen.CellInputTypeString:
		cell.Kind, cell.Text = engine.String, v
	case gen.CellInputTypeBoolean:
		switch v {
		case "TRUE":
			cell.Bool = true
		case "FALSE":
		default:
			return cell, fmt.Errorf("%q is not TRUE or FALSE", v)
		}
		cell.Kind = engine.Boolean
	case gen.CellInputTypeError:
		cell.Kind, cell.Text = engine.Error, v
	default:
		return cell, fmt.Errorf("type %q", t)
	}
	return cell, nil
}

type rect struct{ r1, c1, r2, c2 uint32 }

func (r rect) has(row, col uint32) bool {
	return row >= r.r1 && row <= r.r2 && col >= r.c1 && col <= r.c2
}

// outputs picks the cells asked for: without outputs every formula cell and every cell a dynamic array spills
// into; with them the cells of their ranges that are not empty. Sheet by sheet in workbook order, row by row
// (contract/openapi.yaml, Workbook.outputs and WorkbookResult.cells).
func outputs(res *engine.Result, asked []string) ([]gen.CellResult, error) {
	want := map[int][]rect{}
	for _, o := range asked {
		sheet, ref, ok := splitSheet(o)
		if !ok {
			return nil, badRequest("outputs: %q has no sheet", o)
		}
		r1, c1, r2, c2, ok := parseRange(ref)
		if !ok {
			return nil, badRequest("outputs: %q is not a range", o)
		}
		i := slices.IndexFunc(res.Sheets, func(s engine.ResultSheet) bool { return strings.EqualFold(s.Name, sheet) })
		if i < 0 {
			return nil, badRequest("outputs: no sheet %q", sheet)
		}
		want[i] = append(want[i], rect{r1, c1, r2, c2})
	}
	cells := []gen.CellResult{}
	for i, s := range res.Sheets {
		var spills []rect
		if asked == nil {
			for _, c := range s.Cells {
				if c.Spill != nil {
					spills = append(spills, rect{c.Spill.FirstRow, c.Spill.FirstCol, c.Spill.LastRow, c.Spill.LastCol})
				}
			}
		}
		for _, c := range s.Cells {
			switch {
			case asked == nil:
				if c.Formula == "" && !slices.ContainsFunc(spills, func(r rect) bool { return r.has(c.Row, c.Col) }) {
					continue
				}
			case !slices.ContainsFunc(want[i], func(r rect) bool { return r.has(c.Row, c.Col) }):
				continue
			}
			cells = append(cells, resultCell(s.Name, c))
		}
	}
	return cells, nil
}

func resultCell(sheet string, c engine.ResultCell) gen.CellResult {
	r := gen.CellResult{Sheet: sheet, Ref: cellRef(c.Row, c.Col)}
	switch c.Type {
	case engine.Number:
		r.Type, r.Value = gen.CellResultTypeNumber, gen.NewOptString(number(c.Num))
	case engine.String:
		r.Type, r.Value = gen.CellResultTypeString, gen.NewOptString(c.Text)
	case engine.Boolean:
		r.Type, r.Value = gen.CellResultTypeBoolean, gen.NewOptString(map[bool]string{true: "TRUE", false: "FALSE"}[c.Bool])
	case engine.Error:
		r.Type, r.Value = gen.CellResultTypeError, gen.NewOptString(c.Text)
	default:
		// Empty, and a picture, which contract/openapi.yaml has no type for: Excel shows a picture, not a value.
		r.Type = gen.CellResultTypeEmpty
	}
	if c.Formula != "" {
		r.Formula = gen.NewOptString(c.Formula)
	}
	if s := c.Spill; s != nil {
		r.Spill = gen.NewOptString(cellRef(s.FirstRow, s.FirstCol) + ":" + cellRef(s.LastRow, s.LastCol))
	}
	return r
}

// number writes x as the contract writes numbers: rounded to 15 significant digits (Excel's precision, Excel
// specifications and limits) and written as ECMAScript's Number::toString writes it (ECMA-262 6.1.6.1.20).
func number(x float64) string {
	if x == 0 || math.IsNaN(x) || math.IsInf(x, 0) {
		return "0"
	}
	r, _ := strconv.ParseFloat(strconv.FormatFloat(x, 'e', 14, 64), 64)
	sign := ""
	if r < 0 {
		sign, r = "-", -r
	}
	mant, exp, _ := strings.Cut(strconv.FormatFloat(r, 'e', -1, 64), "e")
	digits := strings.Replace(mant, ".", "", 1)
	k := len(digits)
	p, _ := strconv.Atoi(exp)
	n := p + 1
	switch {
	case k <= n && n <= 21:
		return sign + digits + strings.Repeat("0", n-k)
	case 0 < n && n <= 21:
		return sign + digits[:n] + "." + digits[n:]
	case -6 < n && n <= 0:
		return sign + "0." + strings.Repeat("0", -n) + digits
	}
	s := digits[:1]
	if k > 1 {
		s += "." + digits[1:]
	}
	if n-1 >= 0 {
		return sign + s + "e+" + strconv.Itoa(n-1)
	}
	return sign + s + "e-" + strconv.Itoa(1-n)
}

// unsupported lists, by name, the Excel functions the formulas call that Formulon does not calculate: a name
// followed by "(" outside strings, sheet names and structured references that is not a defined name (a LAMBDA kept
// in one) nor a LAMBDA parameter (_xlpm.). A name Excel has no function for is no function at all (#NAME? in Excel
// too), not an unsupported one (contract/openapi.yaml, WorkbookResult.unsupported).
func unsupported(e *engine.Engine, res *engine.Result, names []gen.DefinedName) []string {
	defined := map[string]bool{}
	for _, n := range res.Names {
		defined[strings.ToUpper(n)] = true
	}
	for _, n := range names {
		defined[strings.ToUpper(n.Name)] = true
	}
	var out []string
	for _, s := range res.Sheets {
		for _, c := range s.Cells {
			for _, f := range calls(c.Formula) {
				if e.Unsupported(f) && !defined[f] && !slices.Contains(out, f) {
					out = append(out, f)
				}
			}
		}
	}
	slices.Sort(out)
	return out
}

// calls gives the upper-case names a formula calls, without the _xlfn., _xlws. and _xludf. prefixes of the file
// format ([MS-XLSX] 2.2.2, https://learn.microsoft.com/en-us/openspecs/office_standards/ms-xlsx/).
func calls(f string) []string {
	var out []string
	for i := 0; i < len(f); {
		switch ch := f[i]; {
		case ch == '"' || ch == '\'':
			// A string or a quoted sheet name; a doubled quote stays inside (ISO/IEC 29500-1 18.17.2).
			i++
			for i < len(f) {
				if f[i] == ch {
					if i+1 < len(f) && f[i+1] == ch {
						i += 2
						continue
					}
					break
				}
				i++
			}
			i++
		case ch == '[':
			depth := 0
			for ; i < len(f); i++ {
				if f[i] == '[' {
					depth++
				} else if f[i] == ']' {
					if depth--; depth == 0 {
						break
					}
				}
			}
			i++
		case isNameStart(ch):
			j := i
			for j < len(f) && isNameChar(f[j]) {
				j++
			}
			name := strings.ToUpper(f[i:j])
			if j < len(f) && f[j] == '(' && !strings.HasPrefix(name, "_XLPM.") {
				for _, p := range []string{"_XLFN.", "_XLWS.", "_XLUDF."} {
					name = strings.TrimPrefix(name, p)
				}
				out = append(out, name)
			}
			i = j
		default:
			i++
		}
	}
	return out
}

func isNameStart(c byte) bool {
	return c == '_' || c == '\\' || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || c >= 0x80
}

func isNameChar(c byte) bool { return isNameStart(c) || c == '.' || (c >= '0' && c <= '9') }

// splitSheet splits Sheet1!A1 or 'My sheet'!B2:D9 into the sheet name and the reference (ISO/IEC 29500-1 18.17.2).
func splitSheet(s string) (string, string, bool) {
	if strings.HasPrefix(s, "'") {
		var b strings.Builder
		for i := 1; i < len(s); i++ {
			if s[i] == '\'' {
				if i+1 < len(s) && s[i+1] == '\'' {
					b.WriteByte('\'')
					i++
					continue
				}
				if i+1 < len(s) && s[i+1] == '!' {
					return b.String(), s[i+2:], b.Len() > 0
				}
				return "", "", false
			}
			b.WriteByte(s[i])
		}
		return "", "", false
	}
	i := strings.LastIndexByte(s, '!')
	if i <= 0 {
		return "", "", false
	}
	return s[:i], s[i+1:], true
}

// sheetRef writes a sheet name as a reference does: quoted, with quotes doubled, unless it is letters, digits and
// underscores not starting with a digit nor looking like a cell (ISO/IEC 29500-1 18.17.2).
func sheetRef(name string) string {
	plain := name != "" && (name[0] < '0' || name[0] > '9')
	for _, c := range name {
		if c != '_' && c != '.' && (c < 'A' || c > 'Z') && (c < 'a' || c > 'z') && (c < '0' || c > '9') && c < 0x80 {
			plain = false
		}
	}
	if _, _, ok := parseCell(name); ok {
		plain = false
	}
	if plain {
		return name
	}
	return "'" + strings.ReplaceAll(name, "'", "''") + "'"
}

// parseRange reads A1, A1:B2, C:C or 3:5 (with optional $) into 0-based corners (ISO/IEC 29500-1 18.17.2).
func parseRange(s string) (r1, c1, r2, c2 uint32, ok bool) {
	a, b, two := strings.Cut(s, ":")
	if !two {
		r, c, ok := parseCell(a)
		return r, c, r, c, ok
	}
	if r1, c1, ok := parseCell(a); ok {
		r2, c2, ok := parseCell(b)
		return min(r1, r2), min(c1, c2), max(r1, r2), max(c1, c2), ok
	}
	if x, ok := parseCol(a); ok {
		y, ok := parseCol(b)
		return 0, min(x, y), maxRows - 1, max(x, y), ok
	}
	if x, ok := parseRow(a); ok {
		y, ok := parseRow(b)
		return min(x, y), 0, max(x, y), maxCols - 1, ok
	}
	return 0, 0, 0, 0, false
}

func parseCell(s string) (row, col uint32, ok bool) {
	i := 0
	if i < len(s) && s[i] == '$' {
		i++
	}
	for i < len(s) && isLetter(s[i]) {
		i++
	}
	c, ok := parseCol(s[:i])
	if !ok {
		return 0, 0, false
	}
	r, ok := parseRow(s[i:])
	return r, c, ok
}

func isLetter(c byte) bool { return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') }

func parseCol(s string) (uint32, bool) {
	s = strings.TrimPrefix(s, "$")
	if s == "" || len(s) > 3 {
		return 0, false
	}
	n := uint32(0)
	for i := 0; i < len(s); i++ {
		if !isLetter(s[i]) {
			return 0, false
		}
		n = n*26 + uint32(s[i]|0x20-'a'+1)
	}
	return n - 1, n <= maxCols
}

func parseRow(s string) (uint32, bool) {
	s = strings.TrimPrefix(s, "$")
	if s == "" || s[0] == '0' || len(s) > 7 {
		return 0, false
	}
	n, err := strconv.ParseUint(s, 10, 32)
	if err != nil || n > maxRows {
		return 0, false
	}
	return uint32(n - 1), true
}

func cellRef(row, col uint32) string {
	var b []byte
	for c := col + 1; c > 0; c = (c - 1) / 26 {
		b = append([]byte{byte('A' + (c-1)%26)}, b...)
	}
	return string(b) + strconv.FormatUint(uint64(row)+1, 10)
}

// profileFor is the Excel whose behaviour Formulon follows (its profiles: Formulon v0.19.0 src/excel_profile.h), as
// Formulon's own test of Excel-saved workbooks chooses it (tests/oracle/external_corpus_loaded_test.cpp
// profile_from_application): a file Excel for Mac saved (docProps/app.xml Application "Microsoft Macintosh Excel")
// to Mac Excel 365 in English (United States), a file another Excel saved to Windows Excel 365 in English (United
// States). Anything else, cells without a file included, to the Mac profile: Formulon measured its Mac profiles
// against Excel itself and estimated its English Windows one from them (is_measured_profile), and on this Gear's
// cases the Windows profile misses 219 of the Mac Excel oracle's results the Mac profile gives (2026-12-09).
func profileFor(app []byte) string {
	application := ""
	if a, _, ok := bytes.Cut(app, []byte("</Application>")); ok {
		if i := bytes.LastIndex(a, []byte("<Application>")); i >= 0 {
			application = string(a[i+len("<Application>"):])
		}
	}
	if strings.Contains(application, "Excel") && !strings.Contains(application, "Macintosh") {
		return "win-365-en_US"
	}
	return "mac-365-en_US"
}
