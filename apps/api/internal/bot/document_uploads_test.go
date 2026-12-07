package bot

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/gofiber/fiber/v2"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/auth"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hidenkeys/zidicommerce/apps/api/internal/authz"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/httperror"
	"gorm.io/gorm"
)

func uploadFile(name string, raw []byte) DocumentUploadFile {
	return DocumentUploadFile{Name: name, Data: base64.StdEncoding.EncodeToString(raw)}
}
func documentPDF(text string) []byte {
	var out bytes.Buffer
	out.WriteString("%PDF-1.4\n")
	stream := "BT /F1 12 Tf 20 100 Td (" + text + ") Tj ET"
	objects := []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Resources << /Font << /F1 4 0 R >> >> /Contents 5 0 R >>", "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>", fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(stream), stream)}
	offsets := []int{0}
	for i, obj := range objects {
		offsets = append(offsets, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", i+1, obj)
	}
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(offsets))
	for _, offset := range offsets[1:] {
		fmt.Fprintf(&out, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), xref)
	return out.Bytes()
}
func TestDocumentUploadsAndAutoApproval(t *testing.T) {
	fx := newBotFixture(t)
	fx.service.ConfigureKnowledgeEmbeddings(true)
	var doc bytes.Buffer
	z := zip.NewWriter(&doc)
	w, _ := z.Create("word/document.xml")
	_, _ = w.Write([]byte(`<w:document xmlns:w="word"><w:body><w:p><w:r><w:t>Our shop opens every day.</w:t></w:r></w:p></w:body></w:document>`))
	_ = z.Close()
	files := []DocumentUploadFile{uploadFile("Hours.txt", []byte("We open at nine.")), uploadFile("Delivery.md", []byte("# Delivery\nDelivery takes two days.")), uploadFile("About.docx", doc.Bytes()), uploadFile("Terms.pdf", documentPDF("Returns within seven days."))}
	sources, err := fx.service.UploadDocumentSources(context.Background(), fx.actor, DocumentUploadInput{Files: files, AutoApprove: true, Kind: KnowledgeKindBusinessInfo})
	if err != nil {
		t.Fatal(err)
	}
	if len(sources) != 4 {
		t.Fatalf("sources: %d", len(sources))
	}
	for _, source := range sources {
		if source.SourceType != DocumentSourceUpload || source.OriginalFilename == "" || source.RawText == "" || source.ActiveLinkedKnowledgeCount != len(source.Chunks) || source.Status != DocumentStatusActive {
			t.Fatalf("unexpected source %+v", source)
		}
		for _, chunk := range source.Chunks {
			if chunk.Status != DocumentChunkStatusApproved || chunk.KnowledgeEntryID == nil {
				t.Fatalf("unapproved %+v", chunk)
			}
			entry, err := fx.service.GetKnowledgeEntry(context.Background(), fx.actor, *chunk.KnowledgeEntryID)
			if err != nil {
				t.Fatal(err)
			}
			if entry.Kind != KnowledgeKindBusinessInfo || entry.Status != "active" || entry.EmbeddingStatus != KnowledgeEmbeddingStatusPending {
				t.Fatalf("entry %+v", entry)
			}
		}
	}
}
func TestDocumentUploadValidationIsAtomic(t *testing.T) {
	fx := newBotFixture(t)
	tests := []struct {
		name    string
		files   []DocumentUploadFile
		message string
	}{
		{"unsupported", []DocumentUploadFile{uploadFile("ok.txt", []byte("Valid text")), uploadFile("bad.exe", []byte("bad"))}, "supported"},
		{"oversize", []DocumentUploadFile{uploadFile("large.txt", bytes.Repeat([]byte("x"), maxDocumentUploadBytes+1))}, "10 MB"},
		{"total", []DocumentUploadFile{uploadFile("a.txt", bytes.Repeat([]byte("x"), maxDocumentUploadBytes)), uploadFile("b.txt", bytes.Repeat([]byte("x"), maxDocumentUploadBytes)), uploadFile("c.txt", []byte("x"))}, "20 MB"},
		{"scanned", []DocumentUploadFile{uploadFile("Scan.pdf", documentPDF(""))}, "Scan.pdf has no selectable text. Paste the text, or attach it in Zidi and ask it to save it as business knowledge."},
		{"invalid base64", []DocumentUploadFile{{Name: "bad.txt", Data: "????"}}, "Invalid"},
		{"empty", nil, "1-10"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := fx.service.UploadDocumentSources(context.Background(), fx.actor, DocumentUploadInput{Files: tt.files})
			var apiErr httperror.APIError
			if !errors.As(err, &apiErr) || apiErr.StatusCode != 400 || !strings.Contains(err.Error(), tt.message) {
				t.Fatalf("error: %v", err)
			}
			var count int64
			fx.db.Model(&DocumentSource{}).Count(&count)
			if count != 0 {
				t.Fatalf("created %d sources for failed batch", count)
			}
		})
	}
}
func TestDocumentApproveAllAndPermissions(t *testing.T) {
	fx := newBotFixture(t)
	ctx := context.Background()
	source, err := fx.service.CreateDocumentSource(ctx, fx.actor, DocumentSourceInput{Title: "Policies", RawText: "# Delivery\nTwo days.\n\n# Returns\nSeven days.", Kind: KnowledgeKindPolicy})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fx.service.ArchiveDocumentChunk(ctx, fx.actor, source.Chunks[1].ID); err != nil {
		t.Fatal(err)
	}
	source, err = fx.service.ApproveAllDocumentChunks(ctx, fx.actor, source.ID)
	if err != nil {
		t.Fatal(err)
	}
	if source.ActiveLinkedKnowledgeCount != 1 || source.ReviewRequiredChunkCount != 0 || source.Chunks[1].Status != DocumentChunkStatusArchived {
		t.Fatalf("source %+v", source)
	}
	source, err = fx.service.ApproveAllDocumentChunks(ctx, fx.actor, source.ID)
	if err != nil || source.ActiveLinkedKnowledgeCount != 1 {
		t.Fatalf("repeat approval %+v %v", source, err)
	}
	entry, err := fx.service.GetKnowledgeEntry(ctx, fx.actor, *source.Chunks[0].KnowledgeEntryID)
	if err != nil || entry.Kind != KnowledgeKindPolicy {
		t.Fatalf("forced kind %s %v", entry.Kind, err)
	}
	actor := fx.actor
	actor.Role = authz.Viewer
	_, err = fx.service.UploadDocumentSources(ctx, actor, DocumentUploadInput{Files: []DocumentUploadFile{uploadFile("x.txt", []byte("Text"))}})
	var apiErr httperror.APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 403 {
		t.Fatalf("upload permission %v", err)
	}
	_, err = fx.service.ApproveAllDocumentChunks(ctx, actor, source.ID)
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 403 {
		t.Fatalf("approval permission %v", err)
	}
	source, err = fx.service.CreateDocumentSource(ctx, fx.actor, DocumentSourceInput{Title: "Business", RawText: "We sell locally.", AutoApprove: true})
	if err != nil || source.ActiveLinkedKnowledgeCount != 1 {
		t.Fatalf("pasted approval %+v %v", source, err)
	}
}

func TestBulkApprovalPreservesACompletedReview(t *testing.T) {
	fx := newBotFixture(t)
	ctx := context.Background()
	source, err := fx.service.CreateDocumentSource(ctx, fx.actor, DocumentSourceInput{Title: "Handbook", RawText: "Delivery within two days."})
	if err != nil {
		t.Fatal(err)
	}
	chunk, err := fx.service.ApproveDocumentChunk(ctx, fx.actor, source.Chunks[0].ID, DocumentChunkApprovalInput{Kind: KnowledgeKindDelivery, Title: "Reviewed delivery"})
	if err != nil {
		t.Fatal(err)
	}
	// Model a bulk request that selected this chunk before the individual review
	// completed, then obtained its lock after that review committed.
	err = fx.db.Transaction(func(tx *gorm.DB) error {
		_, err := fx.service.approveDocumentChunkTx(ctx, tx, fx.actor, chunk.ID, DocumentChunkApprovalInput{}, true)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	entry, err := fx.service.GetKnowledgeEntry(ctx, fx.actor, *chunk.KnowledgeEntryID)
	if err != nil || entry.Title != "Reviewed delivery" || entry.Kind != KnowledgeKindDelivery {
		t.Fatalf("bulk approval overwrote completed review: %+v, %v", entry, err)
	}
}

func TestDocumentUploadHTTPContract(t *testing.T) {
	fx := newBotFixture(t)
	actor := fx.actor
	app := fiber.New(fiber.Config{ErrorHandler: httperror.Handler, BodyLimit: 30 * 1024 * 1024})
	app.Use(func(c *fiber.Ctx) error { auth.SetCurrentUser(c, actor); return c.Next() })
	NewHandler(fx.service).Register(app)
	request := func(url string, input any, status int) []byte {
		t.Helper()
		raw, _ := json.Marshal(input)
		req := httptest.NewRequest("POST", url, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != status {
			t.Fatalf("%s status %d want %d: %s", url, resp.StatusCode, status, body)
		}
		return body
	}
	request("/document-sources/upload", DocumentUploadInput{Files: []DocumentUploadFile{uploadFile("bad.exe", []byte("bad"))}}, 400)
	request("/document-sources/upload", DocumentUploadInput{Files: []DocumentUploadFile{uploadFile("large.txt", bytes.Repeat([]byte("x"), maxDocumentUploadBytes+1))}}, 400)
	body := request("/document-sources/upload", DocumentUploadInput{Files: []DocumentUploadFile{uploadFile("Policy.txt", []byte("Delivery takes two days."))}}, 200)
	var result struct {
		Data []DocumentSource `json:"data"`
	}
	if err := json.Unmarshal(body, &result); err != nil || len(result.Data) != 1 {
		t.Fatalf("response %s %v", body, err)
	}
	if result.Data[0].ReviewRequiredChunkCount != 1 {
		t.Fatalf("pending count %+v", result.Data[0])
	}
	request("/document-sources/"+result.Data[0].ID.String()+"/approve-all", map[string]any{}, 200)
	actor.Role = authz.Viewer
	request("/document-sources/upload", DocumentUploadInput{Files: []DocumentUploadFile{uploadFile("test.txt", []byte("Text"))}}, 403)
	request("/document-sources/"+result.Data[0].ID.String()+"/approve-all", map[string]any{}, 403)
}

func TestPDFTextKeepsLinesAndWordsApart(t *testing.T) {
	// Two lines, and a second line drawn as two separate runs.
	raw := documentPDF("Terms and Conditions) Tj 0 -14 Td (Orders are) Tj 60 0 Td (confirmed after payment.")
	text, err := pdfText(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "Terms and Conditions\n") || !strings.Contains(text, "Orders are confirmed") {
		t.Fatalf("unexpected PDF text %q", text)
	}
}

func TestInferKnowledgeKindRecognisesFAQs(t *testing.T) {
	if got := inferKnowledgeKindFromDocument("FAQ Do you deliver to Ikeja? Yes."); got != KnowledgeKindFAQ {
		t.Fatalf("got %s", got)
	}
	if got := inferKnowledgeKindFromDocument("Delivery takes two days."); got != KnowledgeKindDelivery {
		t.Fatalf("got %s", got)
	}
}

func TestChunkingSplitsAtPlainTitles(t *testing.T) {
	text := "Opening hours\n\nWe open Monday to Saturday, 9am to 9pm.\n\nDelivery\nWe deliver within Lagos mainland.\n\nRefunds\n\nTell us within 2 hours."
	chunks := chunkDocumentText("Handbook", text, documentChunkMaxLength)
	if len(chunks) != 3 || chunks[0].Title != "Opening hours" || chunks[1].Title != "Delivery" || chunks[1].Content != "We deliver within Lagos mainland." || chunks[2].Title != "Refunds" {
		t.Fatalf("unexpected chunks %+v", chunks)
	}
	if single := chunkDocumentText("Note", "We open daily", documentChunkMaxLength); len(single) != 1 || single[0].Content != "We open daily" {
		t.Fatalf("single line lost: %+v", single)
	}
}
