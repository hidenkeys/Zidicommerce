package docextract

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

const maxOfficeBytes = 20 * 1024 * 1024
const maxTextBytes = 200000

func clip(s string) string {
	if len(s) > maxTextBytes {
		s = s[:maxTextBytes]
		for !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
	}
	return s
}
func ReadOffice(b []byte) (map[string][]byte, error) {
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return nil, err
	}
	if len(z.File) > 2000 {
		return nil, fmt.Errorf("too many ZIP entries")
	}
	entries := map[string][]byte{}
	total := 0
	for _, f := range z.File {
		if f.Flags&1 != 0 || f.UncompressedSize64 > maxOfficeBytes || total+int(f.UncompressedSize64) > maxOfficeBytes {
			return nil, fmt.Errorf("oversized ZIP")
		}
		if _, ok := entries[f.Name]; ok {
			return nil, fmt.Errorf("duplicate ZIP entry")
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		raw, err := io.ReadAll(io.LimitReader(rc, int64(maxOfficeBytes-total+1)))
		rc.Close()
		if err != nil {
			return nil, err
		}
		total += len(raw)
		if total > maxOfficeBytes {
			return nil, fmt.Errorf("oversized ZIP")
		}
		entries[f.Name] = raw
	}
	return entries, nil
}
func DOCXText(b []byte) (string, error) {
	d := xml.NewDecoder(bytes.NewReader(b))
	var out strings.Builder
	inText := false
	for {
		t, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		switch v := t.(type) {
		case xml.StartElement:
			if v.Name.Local == "t" {
				inText = true
			}
			if v.Name.Local == "tab" {
				out.WriteString("\t")
			}
		case xml.EndElement:
			if v.Name.Local == "t" {
				inText = false
			}
			if v.Name.Local == "p" || v.Name.Local == "tr" {
				out.WriteString("\n")
			}
			if v.Name.Local == "tc" {
				out.WriteString("\t")
			}
		case xml.CharData:
			if inText {
				out.Write(v)
			}
		}
		if out.Len() > maxTextBytes {
			return clip(out.String()), nil
		}
	}
	return out.String(), nil
}
