package main

import (
	"encoding/json"
	"regexp"
	"strings"
)

// Numbers compare exactly at 15 significant digits, except the results of formulas calling a function whose
// Excel result depends on where an approximation stops: those get a relative tolerance (casejson.Tolerance on the
// expected cell; the largest when a formula calls several). Functions Excel computes by a fixed algorithm another
// implementation can reproduce digit for digit (ERF, GAMMALN, NORM.DIST and the other forward distributions, the
// trigonometric functions with Excel's argument reduction) compare exactly.
var tolerances = []struct {
	functions []string
	tolerance string
	why       string
}{
	{[]string{"IRR"}, "1e-7", "Microsoft's IRR page: IRR iterates until the result is accurate within 0.00001 percent " +
		"(https://support.microsoft.com/en-us/excel/functions/irr-function)"},
	{[]string{"RATE"}, "1e-7", "Microsoft's RATE page: RATE iterates until successive results converge to within 0.0000001 " +
		"(https://support.microsoft.com/en-us/excel/functions/rate-function)"},
	{[]string{"XIRR"}, "1e-8", "Microsoft's XIRR page: XIRR iterates until the result is accurate within 0.000001 percent " +
		"(https://support.microsoft.com/en-us/excel/functions/xirr-function)"},
	{[]string{"BESSELI", "BESSELJ", "BESSELK", "BESSELY"}, "1e-8", "Excel computes the Bessel functions with " +
		"polynomial and asymptotic approximations and publishes neither them nor their precision; the classic ones " +
		"(Abramowitz and Stegun 9.4, 9.8) are accurate to about 1e-8"},
	{[]string{"BETA.INV", "BETAINV", "CHISQ.INV", "CHISQ.INV.RT", "CHIINV", "F.INV", "F.INV.RT", "FINV", "GAMMA.INV",
		"GAMMAINV", "LOGNORM.INV", "LOGINV", "NORM.INV", "NORMINV", "NORM.S.INV", "NORMSINV", "T.INV", "T.INV.2T", "TINV",
		"YIELD", "ODDFYIELD"}, "1e-9", "Microsoft's pages say the inverses seek the x whose distribution is the " +
		"probability (their precision depends on the distribution's) and YIELD and ODDFYIELD change the yield by Newton's " +
		"method through 100 iterations, with no precision given: where the search stops moves the last digits; 1e-9 " +
		"keeps nine significant digits"},
}

var (
	toleranceOf = map[string]string{}
	reCalled    = regexp.MustCompile(`(?i)\b([A-Za-z][A-Za-z0-9.]*)\s*\(`)
)

func init() {
	for _, t := range tolerances {
		for _, f := range t.functions {
			toleranceOf[f] = t.tolerance
		}
	}
}

// tolerance is the relative tolerance for a number the formula gives, or "" to compare exactly.
func tolerance(formula string) string {
	best := ""
	for _, g := range reCalled.FindAllStringSubmatch(stripStrings(formula), -1) {
		t, ok := toleranceOf[strings.ToUpper(g[1])]
		if ok && (best == "" || larger(t, best)) {
			best = t
		}
	}
	return best
}

func larger(a, b string) bool {
	var x, y float64
	_ = json.Unmarshal([]byte(a), &x)
	_ = json.Unmarshal([]byte(b), &y)
	return x > y
}

// stripStrings blanks the string literals of a formula, so a function name inside text is not a call.
func stripStrings(f string) string {
	var b strings.Builder
	in := false
	for _, r := range f {
		if r == '"' {
			in = !in
			b.WriteRune(r)
			continue
		}
		if in {
			b.WriteRune(' ')
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// withTolerance sets the tolerance on an expected number cell whose value comes from formula.
func withTolerance(cell m, formula string) m {
	if cell["type"] == "number" {
		if t := tolerance(formula); t != "" {
			cell["tolerance"] = json.Number(t)
		}
	}
	return cell
}
