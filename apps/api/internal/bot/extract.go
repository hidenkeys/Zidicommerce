package bot

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/hidenkeys/zidicommerce/apps/api/internal/httperror"
	"github.com/ledongthuc/pdf"
)

const (
	// MaxDocumentUploadBytes is the largest file a merchant can upload.
	MaxDocumentUploadBytes = 10 << 20
	// maxDocxXMLBytes caps the uncompressed document.xml (zip-bomb guard).
	maxDocxXMLBytes = 25 << 20
	// maxExtractedRunes caps the text kept from one document.
	maxExtractedRunes = 1_000_000
	pdfExtractTimeout = 20 * time.Second
)

const (
	mimePDF      = "application/pdf"
	mimeDOCX     = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	mimeMarkdown = "text/markdown"
	mimeText     = "text/plain"
)

// extractedDocument is the text pulled out of an uploaded file.
type extractedDocument struct {
	Text     string
	MimeType string
}

func unprocessable(message string) error {
	return httperror.New(http.StatusUnprocessableEntity, "document_unreadable", message)
}

// extractDocumentText detects the file type from its name and contents and
// returns plain text with markdown-style headings where the format has them.
func extractDocumentText(ctx context.Context, filename string, data []byte) (extractedDocument, error) {
	if len(data) == 0 {
		return extractedDocument{}, httperror.BadRequest("The uploaded file is empty")
	}
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(filename)))
	sniffed := http.DetectContentType(data)
	var (
		text string
		mime string
		err  error
	)
	switch {
	case ext == ".pdf" && strings.HasPrefix(sniffed, "application/pdf"):
		mime = mimePDF
		text, err = extractPDFText(ctx, data)
	case ext == ".docx" && (strings.HasPrefix(sniffed, "application/zip") || strings.HasPrefix(sniffed, "application/octet-stream")):
		mime = mimeDOCX
		text, err = extractDOCXText(data)
	case ext == ".txt" || ext == ".md" || ext == ".markdown":
		mime = mimeText
		if ext != ".txt" {
			mime = mimeMarkdown
		}
		text, err = extractPlainText(data)
	default:
		return extractedDocument{}, httperror.BadRequest("Upload a PDF, Word (.docx), text (.txt) or Markdown (.md) file")
	}
	if err != nil {
		return extractedDocument{}, err
	}
	text = normalizeExtractedText(text)
	if strings.TrimSpace(text) == "" {
		if mime == mimePDF {
			return extractedDocument{}, unprocessable("This PDF has no selectable text (it may be a scanned image). Upload a text-based PDF or a Word file instead.")
		}
		return extractedDocument{}, unprocessable("No readable text was found in this file")
	}
	if utf8.RuneCountInString(text) > maxExtractedRunes {
		text = string([]rune(text)[:maxExtractedRunes])
	}
	return extractedDocument{Text: text, MimeType: mime}, nil
}

func extractPlainText(data []byte) (string, error) {
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	if !utf8.Valid(data) {
		return "", unprocessable("This text file is not UTF-8 encoded. Save it as UTF-8 and upload it again.")
	}
	return string(data), nil
}

// extractPDFText runs the parser with a deadline and turns parser panics on
// malformed files into a normal error.
func extractPDFText(ctx context.Context, data []byte) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, pdfExtractTimeout)
	defer cancel()
	type result struct {
		text string
		err  error
	}
	done := make(chan result, 1)
	go func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				done <- result{err: unprocessable("This PDF could not be read. It may be damaged or password-protected.")}
			}
		}()
		text, err := readPDFText(data)
		done <- result{text: text, err: err}
	}()
	select {
	case <-ctx.Done():
		return "", unprocessable("This PDF took too long to read. Try a smaller file or a Word document.")
	case res := <-done:
		return res.text, res.err
	}
}

func readPDFText(data []byte) (string, error) {
	reader, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", unprocessable("This PDF could not be read. It may be damaged or password-protected.")
	}
	var b strings.Builder
	pages := reader.NumPage()
	for i := 1; i <= pages; i++ {
		page := reader.Page(i)
		if page.V.IsNull() {
			continue
		}
		rows, err := page.GetTextByRow()
		if err != nil {
			continue
		}
		for _, row := range rows {
			var line strings.Builder
			for _, word := range row.Content {
				line.WriteString(word.S)
			}
			text := strings.TrimSpace(line.String())
			if text != "" {
				b.WriteString(text)
				b.WriteString("\n")
			}
			if b.Len() > maxExtractedRunes*4 {
				return b.String(), nil
			}
		}
		b.WriteString("\n")
	}
	return b.String(), nil
}

// extractDOCXText reads word/document.xml. Paragraphs become lines, Heading
// styles become "# " lines so the chunker keeps sections together.
func extractDOCXText(data []byte) (string, error) {
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", unprocessable("This Word file could not be opened. Save it as .docx and try again.")
	}
	var documentFile *zip.File
	for _, file := range archive.File {
		if file.Name == "word/document.xml" {
			documentFile = file
			break
		}
	}
	if documentFile == nil {
		return "", unprocessable("This Word file has no document body")
	}
	rc, err := documentFile.Open()
	if err != nil {
		return "", unprocessable("This Word file could not be opened")
	}
	defer rc.Close()
	return parseDOCXXML(io.LimitReader(rc, maxDocxXMLBytes))
}

func parseDOCXXML(r io.Reader) (string, error) {
	decoder := xml.NewDecoder(r)
	var (
		out       strings.Builder
		paragraph strings.Builder
		inText    bool
		heading   bool
		inTable   int
		cell      []string
		row       []string
	)
	flush := func() {
		text := strings.TrimSpace(paragraph.String())
		paragraph.Reset()
		if inTable > 0 {
			// Inside a table, paragraphs belong to the current cell; the row
			// is written as one "a | b | c" line when it ends.
			if text != "" {
				cell = append(cell, text)
			}
			heading = false
			return
		}
		if text != "" {
			if heading {
				out.WriteString("# ")
			}
			out.WriteString(text)
			out.WriteString("\n")
			if inTable == 0 {
				out.WriteString("\n")
			}
		}
		heading = false
	}
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			// A truncated (capped) or slightly malformed body still yields the
			// text read so far.
			if out.Len() > 0 || paragraph.Len() > 0 {
				break
			}
			return "", unprocessable("This Word file could not be read")
		}
		switch el := token.(type) {
		case xml.StartElement:
			switch el.Name.Local {
			case "p":
				paragraph.Reset()
				heading = false
			case "pStyle":
				for _, attr := range el.Attr {
					if attr.Name.Local == "val" {
						style := strings.ToLower(attr.Value)
						if strings.HasPrefix(style, "heading") || style == "title" {
							heading = true
						}
					}
				}
			case "t":
				inText = true
			case "tab":
				paragraph.WriteString(" ")
			case "br", "cr":
				paragraph.WriteString(" ")
			case "tbl":
				inTable++
			case "tc":
				cell = cell[:0]
			case "tr":
				row = row[:0]
			}
		case xml.EndElement:
			switch el.Name.Local {
			case "p":
				flush()
			case "t":
				inText = false
			case "tc":
				row = append(row, strings.Join(cell, " "))
				cell = cell[:0]
			case "tr":
				if line := strings.TrimSpace(strings.Join(row, " | ")); strings.Trim(line, "| ") != "" {
					out.WriteString(line)
					out.WriteString("\n")
				}
				row = row[:0]
			case "tbl":
				if inTable > 0 {
					inTable--
				}
				out.WriteString("\n")
			}
		case xml.CharData:
			if inText {
				paragraph.Write(el)
			}
		}
	}
	flush()
	return out.String(), nil
}

func normalizeExtractedText(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	text = strings.ReplaceAll(text, " ", " ")
	text = strings.ToValidUTF8(text, "")
	lines := strings.Split(text, "\n")
	out := make([]string, 0, len(lines))
	blank := 0
	for _, line := range lines {
		line = strings.Join(strings.Fields(line), " ")
		if line == "" {
			blank++
			if blank > 1 {
				continue
			}
		} else {
			blank = 0
		}
		out = append(out, line)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

func documentTitleFromFilename(filename string) string {
	base := strings.TrimSpace(filepath.Base(filename))
	base = strings.TrimSuffix(base, filepath.Ext(base))
	base = strings.NewReplacer("_", " ", "-", " ").Replace(base)
	base = strings.Join(strings.Fields(base), " ")
	if base == "" {
		return "Uploaded document"
	}
	if utf8.RuneCountInString(base) > 120 {
		base = string([]rune(base)[:120])
	}
	return base
}

func describeUploadSize(n int) string {
	return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
}
