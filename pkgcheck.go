package formula

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"strings"

	"github.com/ZhijieGears/formula/gen"
)

// ogen v1.27.0 generates no constants for an x-extensible-enum.
const (
	problemNotPackage   gen.FileProblem = "not_package"
	problemEncrypted    gen.FileProblem = "encrypted"
	problemLegacy       gen.FileProblem = "legacy"
	problemKind         gen.FileProblem = "kind"
	problemTooLarge     gen.FileProblem = "too_large"
	problemTooManyParts gen.FileProblem = "too_many_parts"
	problemRatio        gen.FileProblem = "ratio"
	problemPartName     gen.FileProblem = "part_name"
	problemDTD          gen.FileProblem = "dtd"
	problemMalformed    gen.FileProblem = "malformed"
)

type Limits struct {
	FileBytes     int64  `json:"file_bytes"`
	UnpackedBytes uint64 `json:"unpacked_bytes"`
	Parts         int    `json:"parts"`
	Ratio         uint64 `json:"ratio"`
}

// DefaultLimits are the defaults of gear.yaml, the office Gear's (https://github.com/ZhijieGears/office ops/opc.go).
func DefaultLimits() Limits {
	return Limits{FileBytes: 50 << 20, UnpackedBytes: 256 << 20, Parts: 10000, Ratio: 200}
}

// ratioGrace is the size below which a part's inflation ratio is not checked: small XML parts compress far
// better than 200 to 1 without being hostile (the office Gear's ops/opc.go, https://github.com/ZhijieGears/office).
const ratioGrace = 1 << 20

var cfbMagic = []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}

// checkPackage opens data as an OPC package (ISO/IEC 29500-2) under the limits before Formulon reads it, and tells
// the first problem found, or "" for a spreadsheet package that may be handed over, with its docProps/app.xml (nil
// when it has none): every part is inflated under the limits once and every XML part checked for a document type
// declaration. It follows the office Gear's ops/opc.go (github.com/ZhijieGears/office).
func checkPackage(data []byte, l Limits) (gen.FileProblem, []byte) {
	p, parts := inspect(data, l)
	return p, parts["docprops/app.xml"]
}

func inspect(data []byte, l Limits) (gen.FileProblem, map[string][]byte) {
	if int64(len(data)) > l.FileBytes {
		return problemTooLarge, nil
	}
	if bytes.HasPrefix(data, cfbMagic) {
		// An encrypted OOXML document is an OLE compound file with the stream "EncryptedPackage"
		// (https://learn.microsoft.com/en-us/openspecs/office_file_formats/ms-offcrypto/ 2.3.4.4);
		// directory entry names are UTF-16LE.
		if bytes.Contains(data, utf16le("EncryptedPackage")) {
			return problemEncrypted, nil
		}
		return problemLegacy, nil
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		return problemNotPackage, nil
	}
	if len(zr.File) > l.Parts {
		return problemTooManyParts, nil
	}
	byName := map[string]*zip.File{}
	var declared uint64
	for _, f := range zr.File {
		if !validPartName(f.Name) {
			return problemPartName, nil
		}
		if strings.HasSuffix(f.Name, "/") {
			continue
		}
		key := strings.ToLower("/" + f.Name)
		if _, dup := byName[key]; dup {
			return problemPartName, nil
		}
		byName[key] = f
		declared += f.UncompressedSize64
		if declared > l.UnpackedBytes {
			return problemTooLarge, nil
		}
		if f.UncompressedSize64 > ratioGrace && f.UncompressedSize64 > l.Ratio*f.CompressedSize64 {
			return problemRatio, nil
		}
	}
	if _, ok := byName["/[content_types].xml"]; !ok {
		return problemNotPackage, nil
	}
	var inflated uint64
	parts := map[string][]byte{}
	for _, f := range zr.File {
		if strings.HasSuffix(f.Name, "/") {
			continue
		}
		b, p := inflate(f, l, &inflated)
		if p != "" {
			return p, nil
		}
		name := strings.ToLower(f.Name)
		if strings.HasSuffix(name, ".xml") || strings.HasSuffix(name, ".rels") || strings.HasSuffix(name, ".vml") {
			if hasDTD(b) {
				return problemDTD, nil
			}
			if name == "[content_types].xml" || name == "_rels/.rels" || name == "docprops/app.xml" {
				parts[name] = b
			}
		}
	}
	return spreadsheet(parts["[content_types].xml"], parts["_rels/.rels"]), parts
}

func inflate(f *zip.File, l Limits, inflated *uint64) ([]byte, gen.FileProblem) {
	rc, err := f.Open()
	if err != nil {
		return nil, problemMalformed
	}
	defer func() { _ = rc.Close() }()
	var out bytes.Buffer
	buf := make([]byte, 32<<10)
	var read uint64
	for {
		n, err := rc.Read(buf)
		out.Write(buf[:n])
		read += uint64(n)      //nolint:gosec // n >= 0
		*inflated += uint64(n) //nolint:gosec // n >= 0
		if *inflated > l.UnpackedBytes {
			return nil, problemTooLarge
		}
		if read > ratioGrace && read > l.Ratio*f.CompressedSize64 {
			return nil, problemRatio
		}
		if err == io.EOF {
			return out.Bytes(), ""
		}
		if err != nil {
			return nil, problemMalformed
		}
	}
}

// hasDTD tells whether an XML part declares a document type: in the prolog, before the root element (XML 1.0
// section 2.8).
func hasDTD(b []byte) bool {
	d := xml.NewDecoder(bytes.NewReader(b))
	for {
		t, err := d.RawToken()
		if err != nil {
			return false
		}
		switch x := t.(type) {
		case xml.Directive:
			if bytes.HasPrefix(bytes.TrimSpace(x), []byte("DOCTYPE")) {
				return true
			}
		case xml.StartElement:
			return false
		}
	}
}

// spreadsheet tells, from [Content_Types].xml and the package relationships, whether the main part (the
// officeDocument relationship's target) is an Excel workbook (ISO/IEC 29500-1 12.3.23): "" when it is,
// kind for another kind of document or an xlsb (whose workbook is binary), malformed when either part is missing or
// does not parse.
func spreadsheet(types, rels []byte) gen.FileProblem {
	var ct struct {
		Default []struct {
			Extension   string `xml:"Extension,attr"`
			ContentType string `xml:"ContentType,attr"`
		} `xml:"Default"`
		Override []struct {
			PartName    string `xml:"PartName,attr"`
			ContentType string `xml:"ContentType,attr"`
		} `xml:"Override"`
	}
	var rs struct {
		Relationship []struct {
			Type       string `xml:"Type,attr"`
			Target     string `xml:"Target,attr"`
			TargetMode string `xml:"TargetMode,attr"`
		} `xml:"Relationship"`
	}
	if types == nil || rels == nil || xml.Unmarshal(types, &ct) != nil || xml.Unmarshal(rels, &rs) != nil {
		return problemMalformed
	}
	for _, r := range rs.Relationship {
		if !strings.HasSuffix(r.Type, "/officeDocument") || r.TargetMode == "External" {
			continue
		}
		part := "/" + strings.TrimPrefix(r.Target, "/")
		contentType := ""
		for _, o := range ct.Override {
			if strings.EqualFold(o.PartName, part) {
				contentType = o.ContentType
			}
		}
		if contentType == "" {
			if dot := strings.LastIndexByte(part, '.'); dot >= 0 {
				for _, d := range ct.Default {
					if strings.EqualFold(d.Extension, part[dot+1:]) {
						contentType = d.ContentType
					}
				}
			}
		}
		ct := strings.ToLower(contentType)
		// SpreadsheetML (xlsx, xltx) or Excel's macro-enabled kinds (xlsm, xltm: application/vnd.ms-excel.*.main+xml);
		// xlsb's main part is application/vnd.ms-excel.sheet.binary.macroEnabled.main
		// ([MS-XLSB] 2.1.1, https://learn.microsoft.com/en-us/openspecs/office_file_formats/ms-xlsb/).
		if (strings.Contains(ct, "spreadsheetml") || strings.Contains(ct, "ms-excel")) && !strings.Contains(ct, "binary") {
			return ""
		}
		return problemKind
	}
	return problemMalformed
}

func utf16le(s string) []byte {
	out := make([]byte, 0, 2*len(s))
	for _, c := range []byte(s) {
		out = append(out, c, 0)
	}
	return out
}

// validPartName applies the part name rules of ISO/IEC 29500-2 6.2.2 to a ZIP entry name (which lacks the
// leading "/"): non-empty segments, none "." or ".." or ending in ".", no backslash. A trailing "/" marks a
// folder entry, which some ZIP tools write; it is skipped but its name is checked all the same.
func validPartName(name string) bool {
	if name == "" || strings.ContainsAny(name, "\\\x00") || strings.HasPrefix(name, "/") {
		return false
	}
	for _, seg := range strings.Split(strings.TrimSuffix(name, "/"), "/") {
		if seg == "" || seg == "." || seg == ".." || strings.HasSuffix(seg, ".") {
			return false
		}
	}
	return true
}
