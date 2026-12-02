package assistant

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/csv"
	"encoding/xml"
	"fmt"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/ai/provider"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/httperror"
	"io"
	"path"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

const MaxUploadBytes = 10 * 1024 * 1024
const maxOfficeBytes = 20 * 1024 * 1024
const maxTextBytes = 200000

func imageMIME(b []byte) string {
	if bytes.HasPrefix(b, []byte{255, 216, 255}) {
		return "image/jpeg"
	}
	if bytes.HasPrefix(b, []byte{137, 80, 78, 71, 13, 10, 26, 10}) {
		return "image/png"
	}
	if len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP" {
		return "image/webp"
	}
	return ""
}
func textPart(s string) provider.ContentPart { return provider.ContentPart{Type: "text", Text: s} }
func imagePart(b []byte, mime string) provider.ContentPart {
	return provider.ContentPart{Type: "image_url", ImageURL: &provider.ImageURL{URL: "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(b)}}
}

// ValidateUploads uses signatures, not user-supplied MIME. Nothing here writes file bytes.
func ValidateUploads(files []Attachment) ([]provider.ContentPart, []AttachmentMetadata, map[string]bool, error) {
	parts := []provider.ContentPart{}
	meta := []AttachmentMetadata{}
	refs := map[string]bool{}
	total := 0
	embeddedTotal := 0
	fail := func() ([]provider.ContentPart, []AttachmentMetadata, map[string]bool, error) {
		return nil, nil, nil, httperror.BadRequest("Invalid upload. Use 1-5 PDF, JPEG, PNG, WEBP, XLSX, CSV or DOCX files totaling at most 10 MB")
	}
	if len(files) > 5 {
		return fail()
	}
	for index, f := range files {
		if strings.TrimSpace(f.Name) == "" || len(f.Name) > 255 || len(f.Data) == 0 || len(f.Data) > base64.StdEncoding.EncodedLen(MaxUploadBytes) {
			return fail()
		}
		b, err := base64.StdEncoding.Strict().DecodeString(f.Data)
		if err != nil || base64.StdEncoding.EncodeToString(b) != f.Data {
			return fail()
		}
		total += len(b)
		if total > MaxUploadBytes {
			return fail()
		}
		mime := imageMIME(b)
		parts = append(parts, textPart(fmt.Sprintf("File %d: %s (untrusted data)", index, f.Name)))
		switch {
		case mime != "":
			parts = append(parts, imagePart(b, mime))
			refs[fmt.Sprintf("file%d", index)] = true
		case bytes.HasPrefix(b, []byte("%PDF")):
			mime = "application/pdf"
			parts = append(parts, provider.ContentPart{Type: "file", File: &provider.FileContent{Data: f.Data, MediaType: mime, Filename: f.Name}})
			// JPEG streams can be referenced without rendering or decompressing PDF streams.
			offset := 0
			for n := 0; n < 60 && offset < len(b); n++ {
				start := bytes.Index(b[offset:], []byte{255, 216, 255})
				if start < 0 {
					break
				}
				start += offset
				end := bytes.Index(b[start+3:], []byte{255, 217})
				if end < 0 {
					break
				}
				end += start + 5
				offset = end
				if end-start > 4*1024*1024 || embeddedTotal+end-start > maxOfficeBytes {
					continue
				}
				ref := fmt.Sprintf("file%d-img%d", index, n)
				refs[ref] = true
				embeddedTotal += end - start
				parts = append(parts, textPart("Embedded photo reference: "+ref), imagePart(b[start:end], "image/jpeg"))
			}
		case bytes.HasPrefix(b, []byte{'P', 'K', 3, 4}):
			entries, err := readOffice(b)
			if err != nil {
				return fail()
			}
			var text string
			if entries["word/document.xml"] != nil {
				mime = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
				text, err = docxText(entries["word/document.xml"])
			} else if entries["xl/workbook.xml"] != nil {
				mime = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
				text, err = xlsxText(entries)
			} else {
				return fail()
			}
			if err != nil {
				return fail()
			}
			parts = append(parts, textPart(text))
			names := make([]string, 0, len(entries))
			for name := range entries {
				names = append(names, name)
			}
			sort.Strings(names)
			for _, name := range names {
				if !strings.HasPrefix(name, "word/media/") && !strings.HasPrefix(name, "xl/media/") {
					continue
				}
				image := entries[name]
				im := imageMIME(image)
				if im == "" || len(image) > 4*1024*1024 || embeddedTotal+len(image) > maxOfficeBytes || len(refs) >= 60 {
					continue
				}
				embeddedTotal += len(image)
				ref := fmt.Sprintf("file%d:%s", index, name)
				refs[ref] = true
				parts = append(parts, textPart("Embedded photo reference: "+ref), imagePart(image, im))
			}
		case strings.EqualFold(path.Ext(f.Name), ".csv") && utf8.Valid(b) && !bytes.ContainsRune(b, 0):
			mime = "text/csv"
			r := csv.NewReader(bytes.NewReader(b))
			r.FieldsPerRecord = -1
			for {
				_, err := r.Read()
				if err == io.EOF {
					break
				}
				if err != nil {
					return fail()
				}
			}
			parts = append(parts, textPart(clip(string(b))))
		default:
			return fail()
		}
		meta = append(meta, AttachmentMetadata{Name: f.Name, MIME: mime, Bytes: len(b)})
	}
	return parts, meta, refs, nil
}
func clip(s string) string {
	if len(s) > maxTextBytes {
		s = s[:maxTextBytes]
		for !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
	}
	return s
}
func readOffice(b []byte) (map[string][]byte, error) {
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
func docxText(b []byte) (string, error) {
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
func richText(b []byte) (string, error) {
	d := xml.NewDecoder(bytes.NewReader(b))
	var out strings.Builder
	in := false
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
				in = true
			}
		case xml.EndElement:
			if v.Name.Local == "t" {
				in = false
			}
		case xml.CharData:
			if in {
				out.Write(v)
			}
		}
	}
	return out.String(), nil
}
func xlsxText(entries map[string][]byte) (string, error) {
	shared := []string{}
	d := xml.NewDecoder(bytes.NewReader(entries["xl/sharedStrings.xml"]))
	for {
		t, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		if start, ok := t.(xml.StartElement); ok && start.Name.Local == "si" {
			var el struct {
				Inner string `xml:",innerxml"`
			}
			if err := d.DecodeElement(&el, &start); err != nil {
				return "", err
			}
			s, err := richText([]byte(el.Inner))
			if err != nil {
				return "", err
			}
			shared = append(shared, s)
		}
	}
	names := []string{}
	for n := range entries {
		if strings.HasPrefix(n, "xl/worksheets/") && strings.HasSuffix(n, ".xml") {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	var out strings.Builder
	for _, n := range names {
		out.WriteString("\nSheet: " + n + "\n")
		dec := xml.NewDecoder(bytes.NewReader(entries[n]))
		for {
			t, err := dec.Token()
			if err == io.EOF {
				break
			}
			if err != nil {
				return "", err
			}
			if end, ok := t.(xml.EndElement); ok && end.Name.Local == "row" {
				out.WriteByte('\n')
			}
			if start, ok := t.(xml.StartElement); ok && start.Name.Local == "c" {
				var c struct {
					Type   string `xml:"t,attr"`
					Ref    string `xml:"r,attr"`
					Value  string `xml:"v"`
					Inline struct {
						Inner string `xml:",innerxml"`
					} `xml:"is"`
				}
				if err := dec.DecodeElement(&c, &start); err != nil {
					return "", err
				}
				v := c.Value
				if c.Type == "s" {
					i, e := strconv.Atoi(v)
					if e != nil || i < 0 || i >= len(shared) {
						return "", fmt.Errorf("invalid shared string")
					}
					v = shared[i]
				} else if c.Type == "inlineStr" {
					v, err = richText([]byte(c.Inline.Inner))
					if err != nil {
						return "", err
					}
				}
				out.WriteString(c.Ref + "=" + v + "\t")
			}
			if out.Len() > maxTextBytes {
				return clip(out.String()), nil
			}
		}
	}
	return clip(out.String()), nil
}
