package main

import "encoding/base64"

// The behaviour the contract describes beyond single functions: date systems, circular references and iteration,
// spilling, the outputs asked for, and files that cannot be used. Each says where its expected values come from.
// (contract/openapi.yaml)

const (
	leapYearBug = "https://learn.microsoft.com/en-us/troubleshoot/microsoft-365-apps/excel/wrongly-assumes-1900-is-leap-year"
	dateSystems = "https://support.microsoft.com/en-us/office/date-systems-in-excel-e7fe7167-48a9-4b96-bb53-5612a800b487"
	circular    = "https://support.microsoft.com/en-us/office/remove-or-allow-a-circular-reference-in-excel-8540bd0f-6e97-4483-bcf7-1b49cd50d123"
	spilling    = "https://support.microsoft.com/en-us/office/dynamic-array-formulas-and-spilled-array-behavior-205c6b06-03ba-4151-89a1-87a7eb36e531"
	arrays      = "https://support.microsoft.com/en-us/office/guidelines-and-examples-of-array-formulas-7d94a64e-3ff3-4686-9372-ecfd5caa57c7"
	names       = "https://support.microsoft.com/en-us/office/define-and-use-names-in-formulas-4d0f13ac-53b7-422e-afd2-abd7ff379c64"
)

func formulaCell(ref, f string) m { return m{"ref": ref, "formula": f} }
func numberCell(ref, v string) m  { return m{"ref": ref, "type": "number", "value": v} }

func result(ref, typ, value, formula string) m {
	r := m{"sheet": "Sheet1", "ref": ref, "type": typ}
	if value != "" {
		r["value"] = value
	}
	if formula != "" {
		r["formula"] = formula
	}
	return r
}

func sheet1(cells ...m) []any {
	var cs []any
	for _, c := range cells {
		cs = append(cs, c)
	}
	return []any{m{"name": "Sheet1", "cells": cs}}
}

func semanticCases() []m {
	return []m{
		{
			"note":   "the 1900 date system counts 29 February 1900, so serials from 1 March 1900 are one more than the days since 31 December 1899",
			"source": leapYearBug,
			"sheets": sheet1(formulaCell("A1", "DATE(1900,2,28)"), formulaCell("A2", "DATE(1900,2,29)"), formulaCell("A3", "DATE(1900,3,1)")),
			"valid":  true, "problems": []any{}, "date1904": false,
			"cells": []any{
				result("A1", "number", "59", "DATE(1900,2,28)"), result("A2", "number", "60", "DATE(1900,2,29)"),
				result("A3", "number", "61", "DATE(1900,3,1)"),
			},
		},
		{
			"note":   "5 July 2011 is 40729 in the 1900 date system",
			"source": dateSystems,
			"sheets": sheet1(formulaCell("A1", "DATE(2011,7,5)")),
			"valid":  true, "problems": []any{}, "date1904": false,
			"cells": []any{result("A1", "number", "40729", "DATE(2011,7,5)")},
		},
		{
			"note":   "5 July 2011 is 39267 in the 1904 date system",
			"source": dateSystems,
			"sheets": sheet1(formulaCell("A1", "DATE(2011,7,5)")), "input_date1904": true, "date1904": true,
			"valid": true, "problems": []any{},
			"cells": []any{result("A1", "number", "39267", "DATE(2011,7,5)")},
		},
		{
			"note":   "a formula that refers to its own cell without iteration: the cell is 0 and listed",
			"source": circular,
			"sheets": sheet1(formulaCell("A1", "A1+1"), formulaCell("C1", "A1+10")),
			"valid":  true, "problems": []any{}, "date1904": false,
			"cells":    []any{result("A1", "number", "0", "A1+1"), result("C1", "number", "10", "A1+10")},
			"circular": []any{"Sheet1!A1"},
		},
		{
			"note":      "iteration stops after max_count recalculations when the change never falls below max_change",
			"source":    circular,
			"sheets":    sheet1(formulaCell("A1", "A1+1")),
			"iteration": m{"enabled": true, "max_count": 100, "max_change": "0.001"},
			"valid":     true, "problems": []any{}, "date1904": false,
			"cells": []any{result("A1", "number", "100", "A1+1")},
		},
		{
			"note":   "a dynamic array spills below its formula",
			"source": spilling,
			"sheets": sheet1(formulaCell("A1", "SEQUENCE(3)")),
			"valid":  true, "problems": []any{}, "date1904": false,
			"cells": []any{
				m{"sheet": "Sheet1", "ref": "A1", "type": "number", "value": "1", "formula": "SEQUENCE(3)", "spill": "A1:A3"},
				result("A2", "number", "2", ""), result("A3", "number", "3", ""),
			},
		},
		{
			"note":   "a dynamic array blocked by a value is #SPILL!",
			"source": spilling,
			"sheets": sheet1(formulaCell("A1", "SEQUENCE(3)"), numberCell("A3", "5")),
			"valid":  true, "problems": []any{}, "date1904": false,
			"cells": []any{result("A1", "error", "#SPILL!", "SEQUENCE(3)")},
		},
		{
			"note":    "outputs give the cells of their ranges that are not empty, constants too",
			"source":  "reference",
			"sheets":  sheet1(numberCell("A1", "2"), formulaCell("A2", "A1*3"), formulaCell("B1", "A2+1")),
			"outputs": []any{"Sheet1!A1:A3"},
			"valid":   true, "problems": []any{}, "date1904": false,
			"cells": []any{result("A1", "number", "2", ""), result("A2", "number", "6", "A1*3")},
		},
		{
			"note":   "a legacy array formula fills exactly its range, without a spill range",
			"source": arrays,
			"sheets": sheet1(numberCell("A1", "1"), numberCell("A2", "2"), m{"ref": "B1", "formula": "A1:A2*2", "array": "B1:B2"}),
			"valid":  true, "problems": []any{}, "date1904": false,
			"cells": []any{result("B1", "number", "2", "A1:A2*2"), result("B2", "number", "4", "")},
		},
		{
			"note":   "a defined name given in the request is used by the formulas",
			"source": names,
			"sheets": sheet1(numberCell("A1", "200"), formulaCell("B1", "A1*Rate")),
			"names":  []any{m{"name": "Rate", "value": "0.07"}},
			"valid":  true, "problems": []any{}, "date1904": false,
			"cells": []any{result("B1", "number", "14", "A1*Rate")},
		},
		{
			"note":    "a function that needs a service is listed in unsupported",
			"source":  "reference",
			"sheets":  sheet1(numberCell("A1", "1"), formulaCell("B1", `WEBSERVICE("https://example.com/")`)),
			"outputs": []any{"Sheet1!A1"},
			"valid":   true, "problems": []any{}, "date1904": false,
			"cells":       []any{result("A1", "number", "1", "")},
			"unsupported": []any{"WEBSERVICE"},
		},
		{
			"note":   "not a ZIP file",
			"source": "reference",
			"file":   base64.StdEncoding.EncodeToString([]byte("A1,B1\n1,2\n")),
			"valid":  false, "problems": []any{"not_package"},
		},
		{
			"note":   "a binary Excel file (an OLE compound file)",
			"source": "reference",
			"file":   base64.StdEncoding.EncodeToString(append([]byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}, make([]byte, 504)...)),
			"valid":  false, "problems": []any{"legacy"},
		},
	}
}
