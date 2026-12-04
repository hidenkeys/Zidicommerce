package bot

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/auth"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/authz"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/commerce/core"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/httperror"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/jobs"
)

// buildDOCX returns a minimal .docx whose body is the given document.xml body.
func buildDOCX(t *testing.T, body string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>%s</w:body></w:document>`, body)
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func docxParagraph(text string, style string) string {
	props := ""
	if style != "" {
		props = `<w:pPr><w:pStyle w:val="` + style + `"/></w:pPr>`
	}
	return `<w:p>` + props + `<w:r><w:t xml:space="preserve">` + text + `</w:t></w:r></w:p>`
}

// buildPDF writes a small, valid single-page PDF with one line per entry.
func buildPDF(lines []string) []byte {
	var content strings.Builder
	content.WriteString("BT /F1 12 Tf 72 720 Td 14 TL\n")
	for _, line := range lines {
		content.WriteString("(" + line + ") Tj T*\n")
	}
	content.WriteString("ET")
	stream := content.String()
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(stream), stream),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	}
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objects))
	for i, object := range objects {
		offsets[i] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", i+1, object)
	}
	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, offset := range offsets {
		fmt.Fprintf(&buf, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)
	return buf.Bytes()
}

func apiStatus(err error) int {
	var apiErr httperror.APIError
	if errors.As(err, &apiErr) {
		return apiErr.StatusCode
	}
	return 0
}

func TestExtractDocumentTextFormats(t *testing.T) {
	ctx := context.Background()
	docx := buildDOCX(t, docxParagraph("Delivery", "Heading1")+docxParagraph("Lagos delivery takes 24 to 48 hours.", "")+
		`<w:tbl><w:tr><w:tc>`+docxParagraph("Zone", "")+`</w:tc><w:tc>`+docxParagraph("Fee", "")+`</w:tc></w:tr>`+
		`<w:tr><w:tc>`+docxParagraph("Island", "")+docxParagraph("(Lekki, VI)", "")+`</w:tc><w:tc>`+docxParagraph("NGN 4000", "")+`</w:tc></w:tr></w:tbl>`+
		docxParagraph("Returns", "Heading2")+docxParagraph("Returns are accepted within 7 days.", ""))
	got, err := extractDocumentText(ctx, "Policies.docx", docx)
	if err != nil {
		t.Fatal(err)
	}
	if got.MimeType != mimeDOCX || !strings.Contains(got.Text, "# Delivery") || !strings.Contains(got.Text, "# Returns") || !strings.Contains(got.Text, "within 7 days") ||
		!strings.Contains(got.Text, "Zone | Fee\nIsland (Lekki, VI) | NGN 4000\n") {
		t.Fatalf("unexpected docx extraction: %+v", got)
	}

	txt, err := extractDocumentText(ctx, "notes.txt", append([]byte{0xEF, 0xBB, 0xBF}, []byte("Open daily from 9am.\r\n\r\n\r\nClosed on Sundays.")...))
	if err != nil {
		t.Fatal(err)
	}
	if txt.Text != "Open daily from 9am.\n\nClosed on Sundays." || txt.MimeType != mimeText {
		t.Fatalf("unexpected text extraction: %q", txt.Text)
	}

	md, err := extractDocumentText(ctx, "faq.md", []byte("# Payment\nWe accept bank transfer."))
	if err != nil || md.MimeType != mimeMarkdown {
		t.Fatalf("expected markdown, got %+v %v", md, err)
	}

	pdfDoc, err := extractDocumentText(ctx, "menu.pdf", buildPDF([]string{"Jollof tray: NGN 12000", "Delivery fee: NGN 2000"}))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(pdfDoc.Text, "Jollof tray") || !strings.Contains(pdfDoc.Text, "Delivery fee") {
		t.Fatalf("expected PDF text, got %q", pdfDoc.Text)
	}
}

func TestExtractDocumentTextRejectsBadInput(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name     string
		filename string
		data     []byte
		status   int
	}{
		{"unsupported type", "photo.png", []byte("\x89PNG\r\n\x1a\nxxxx"), 400},
		{"renamed binary", "fake.pdf", []byte("not really a pdf"), 400},
		{"corrupt pdf", "broken.pdf", []byte("%PDF-1.4\n1 0 obj <<garbage"), 422},
		{"non utf8 text", "latin.txt", []byte{0x66, 0x6f, 0xe9, 0xff, 0x6f}, 422},
		{"empty", "empty.txt", nil, 400},
		{"scanned pdf", "scan.pdf", buildPDF(nil), 422},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := extractDocumentText(ctx, tc.filename, tc.data)
			if err == nil {
				t.Fatal("expected an error")
			}
			if status := apiStatus(err); status != tc.status {
				t.Fatalf("expected status %d, got %d (%v)", tc.status, status, err)
			}
		})
	}
}

func TestExtractDOCXCapsDecompressedBody(t *testing.T) {
	// ~30 MB of XML that compresses to a few hundred KB: the reader must stop
	// at maxDocxXMLBytes instead of inflating all of it.
	paragraph := docxParagraph(strings.Repeat("a", 1000), "")
	body := strings.Repeat(paragraph, (30<<20)/len(paragraph))
	docx := buildDOCX(t, body)
	got, err := extractDocumentText(context.Background(), "bomb.docx", docx)
	if err != nil {
		t.Fatal(err)
	}
	if n := len([]rune(got.Text)); n > maxExtractedRunes {
		t.Fatalf("expected extracted text to be capped at %d runes, got %d", maxExtractedRunes, n)
	}
}

func newDocumentFixture(t *testing.T) botFixture {
	t.Helper()
	fx := newBotFixture(t)
	if err := fx.db.AutoMigrate(&jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	fx.service.ConfigureJobs(jobs.NewService(fx.db, nil))
	fx.service.ConfigureKnowledgeEmbeddings(true)
	return fx
}

func countBatchJobs(t *testing.T, fx botFixture, organizationID uuid.UUID) int64 {
	t.Helper()
	var count int64
	if err := fx.db.Model(&jobs.Job{}).Where("job_type = ? AND correlation_id = ?", jobs.JobTypeKnowledgeEmbeddingBatch, organizationID.String()).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	return count
}

func linkedEntries(t *testing.T, fx botFixture, sourceID uuid.UUID) []KnowledgeEntry {
	t.Helper()
	ids, err := linkedKnowledgeIDsForSource(fx.db, fx.actor.OrganizationID, sourceID)
	if err != nil {
		t.Fatal(err)
	}
	var entries []KnowledgeEntry
	if err := fx.db.Where("id IN ?", ids).Find(&entries).Error; err != nil {
		t.Fatal(err)
	}
	return entries
}

func TestUploadDocumentSourceAutoApprovesAndQueuesOneBatchJob(t *testing.T) {
	fx := newDocumentFixture(t)
	docx := buildDOCX(t, docxParagraph("Delivery", "Heading1")+docxParagraph("Lagos delivery takes 24 to 48 hours.", "")+
		docxParagraph("Returns", "Heading1")+docxParagraph("Returns are accepted within 7 days with receipt.", ""))
	source, err := fx.service.UploadDocumentSource(context.Background(), fx.actor, DocumentUploadInput{Filename: "store_policies.docx", Data: docx})
	if err != nil {
		t.Fatal(err)
	}
	if source.SourceType != DocumentSourceUpload || source.Status != DocumentStatusActive || source.Title != "store policies" || source.ContentSHA256 == "" || source.MimeType != mimeDOCX {
		t.Fatalf("unexpected source: %+v", source)
	}
	if len(source.Chunks) != 2 || source.ActiveLinkedKnowledgeCount != 2 || source.EmbeddingPendingCount != 2 {
		t.Fatalf("expected two active pending entries, got %+v", source)
	}
	for _, entry := range linkedEntries(t, fx, source.ID) {
		if entry.Status != core.StatusActive || entry.SourceType != KnowledgeSourceDocumentChunk || entry.EmbeddingStatus != KnowledgeEmbeddingStatusPending {
			t.Fatalf("unexpected entry: %+v", entry)
		}
		if !strings.Contains(entry.Metadata, source.ID.String()) {
			t.Fatalf("expected entry metadata to name its document: %s", entry.Metadata)
		}
	}
	if count := countBatchJobs(t, fx, fx.actor.OrganizationID); count != 1 {
		t.Fatalf("expected one batch embedding job, got %d", count)
	}

	// A second document while the first job still waits does not add a job.
	if _, err := fx.service.UploadDocumentSource(context.Background(), fx.actor, DocumentUploadInput{Filename: "hours.txt", Data: []byte("Open 9am to 6pm daily.")}); err != nil {
		t.Fatal(err)
	}
	if count := countBatchJobs(t, fx, fx.actor.OrganizationID); count != 1 {
		t.Fatalf("expected the waiting batch job to be reused, got %d", count)
	}

	// Same bytes again: duplicate. Another tenant may upload the same file.
	if _, err := fx.service.UploadDocumentSource(context.Background(), fx.actor, DocumentUploadInput{Filename: "copy.docx", Data: docx}); apiStatus(err) != 409 {
		t.Fatalf("expected duplicate upload to be rejected with 409, got %v", err)
	}
	other := auth.CurrentUser{ID: uuid.New(), OrganizationID: uuid.New(), Role: authz.MerchantAdmin}
	if _, err := fx.service.UploadDocumentSource(context.Background(), other, DocumentUploadInput{Filename: "store_policies.docx", Data: docx}); err != nil {
		t.Fatalf("expected another tenant to upload the same file, got %v", err)
	}
	if sources, _ := fx.service.ListDocumentSources(context.Background(), other, DocumentSourceFilter{}); len(sources) != 1 {
		t.Fatalf("expected tenant isolation, got %d sources", len(sources))
	}
}

func TestUploadDocumentSourceRequiresManagePermission(t *testing.T) {
	fx := newDocumentFixture(t)
	support := auth.CurrentUser{ID: uuid.New(), OrganizationID: fx.actor.OrganizationID, Role: authz.SupportAgent}
	if _, err := fx.service.UploadDocumentSource(context.Background(), support, DocumentUploadInput{Filename: "a.txt", Data: []byte("text")}); apiStatus(err) != 403 {
		t.Fatalf("expected forbidden, got %v", err)
	}
	if _, err := fx.service.UploadDocumentSource(context.Background(), fx.actor, DocumentUploadInput{Filename: "big.txt", Data: make([]byte, MaxDocumentUploadBytes+1)}); apiStatus(err) != 413 {
		t.Fatalf("expected 413 for an oversized file, got %v", err)
	}
}

func TestChunkEditsFlowIntoKnowledgeAndArchiveRetiresIt(t *testing.T) {
	fx := newDocumentFixture(t)
	source, err := fx.service.CreateDocumentSource(context.Background(), fx.actor, DocumentSourceInput{
		Title:   "Policies",
		RawText: "# Delivery\nDelivery takes 2 days.\n\n# Returns\nReturns within 7 days.",
	})
	if err != nil {
		t.Fatal(err)
	}
	chunk := source.Chunks[0]
	// Pretend the entry was embedded, so the edit has to reset it.
	if err := fx.db.Model(&KnowledgeEntry{}).Where("id = ?", *chunk.KnowledgeEntryID).Update("embedding_status", KnowledgeEmbeddingStatusReady).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := fx.service.UpdateDocumentChunk(context.Background(), fx.actor, chunk.ID, DocumentChunkInput{Content: "Delivery takes 3 days in Lagos."}); err != nil {
		t.Fatal(err)
	}
	var entry KnowledgeEntry
	if err := fx.db.First(&entry, "id = ?", *chunk.KnowledgeEntryID).Error; err != nil {
		t.Fatal(err)
	}
	if entry.Answer != "Delivery takes 3 days in Lagos." || entry.EmbeddingStatus != KnowledgeEmbeddingStatusPending || entry.EmbeddingContentHash != KnowledgeEmbeddingHash(entry) {
		t.Fatalf("expected the edit to reach the knowledge entry and re-queue embedding, got %+v", entry)
	}

	if _, err := fx.service.ArchiveDocumentChunk(context.Background(), fx.actor, chunk.ID); err != nil {
		t.Fatal(err)
	}
	if err := fx.db.First(&entry, "id = ?", *chunk.KnowledgeEntryID).Error; err != nil {
		t.Fatal(err)
	}
	if entry.Status != "archived" || entry.EmbeddingStatus != KnowledgeEmbeddingStatusDisabled {
		t.Fatalf("expected archived chunk to archive its knowledge, got %+v", entry)
	}

	// Archiving the document retires all of its knowledge without a flag.
	if _, err := fx.service.ArchiveDocumentSource(context.Background(), fx.actor, source.ID, DocumentSourceArchiveOptions{}); err != nil {
		t.Fatal(err)
	}
	for _, linked := range linkedEntries(t, fx, source.ID) {
		if linked.Status != "archived" {
			t.Fatalf("expected archived document to archive all knowledge, got %+v", linked)
		}
	}
}

func TestReplacingDocumentTextReplacesItsKnowledge(t *testing.T) {
	fx := newDocumentFixture(t)
	source, err := fx.service.CreateDocumentSource(context.Background(), fx.actor, DocumentSourceInput{Title: "Hours", RawText: "Open 9am to 5pm."})
	if err != nil {
		t.Fatal(err)
	}
	oldEntryID := *source.Chunks[0].KnowledgeEntryID
	updated, err := fx.service.UpdateDocumentSource(context.Background(), fx.actor, source.ID, DocumentSourceInput{RawText: "Open 8am to 8pm, every day."})
	if err != nil {
		t.Fatal(err)
	}
	var old KnowledgeEntry
	if err := fx.db.First(&old, "id = ?", oldEntryID).Error; err != nil {
		t.Fatal(err)
	}
	if old.Status != "archived" {
		t.Fatalf("expected the replaced text's knowledge to be archived, got %+v", old)
	}
	if updated.Status != DocumentStatusActive || len(updated.Chunks) != 1 || updated.Chunks[0].KnowledgeEntryID == nil || updated.ActiveLinkedKnowledgeCount != 1 {
		t.Fatalf("expected new active knowledge for the new text, got %+v", updated)
	}
}

func TestReindexDocumentSourceRequeuesEntries(t *testing.T) {
	fx := newDocumentFixture(t)
	source, err := fx.service.CreateDocumentSource(context.Background(), fx.actor, DocumentSourceInput{Title: "Hours", RawText: "Open 9am to 5pm."})
	if err != nil {
		t.Fatal(err)
	}
	entryID := *source.Chunks[0].KnowledgeEntryID
	if err := fx.db.Model(&KnowledgeEntry{}).Where("id = ?", entryID).Updates(map[string]any{"embedding_status": KnowledgeEmbeddingStatusFailed, "embedding_error": "offline"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := fx.db.Model(&jobs.Job{}).Where("1 = 1").Update("status", jobs.StatusCompleted).Error; err != nil {
		t.Fatal(err)
	}
	reindexed, err := fx.service.ReindexDocumentSource(context.Background(), fx.actor, source.ID)
	if err != nil {
		t.Fatal(err)
	}
	if reindexed.EmbeddingPendingCount != 1 || reindexed.EmbeddingFailedCount != 0 {
		t.Fatalf("expected the failed entry to be pending again, got %+v", reindexed)
	}
	if count := countBatchJobs(t, fx, fx.actor.OrganizationID); count != 2 {
		t.Fatalf("expected a fresh batch job, got %d", count)
	}
}

func TestDocumentChunksOverlapWithinASection(t *testing.T) {
	var paragraphs []string
	for i := 0; i < 6; i++ {
		paragraphs = append(paragraphs, fmt.Sprintf("Paragraph %d explains a delivery rule in some detail. %s End of paragraph %d.", i, strings.Repeat("More words here. ", 18), i))
	}
	drafts := chunkDocumentText("Guide", "# Delivery\n"+strings.Join(paragraphs, "\n\n"), documentChunkMaxLength)
	if len(drafts) < 2 {
		t.Fatalf("expected several chunks, got %d", len(drafts))
	}
	for i, draft := range drafts {
		if n := len([]rune(draft.Content)); n > documentChunkMaxLength {
			t.Fatalf("chunk %d is %d runes, over the limit", i, n)
		}
		if i > 0 && !strings.HasPrefix(draft.Content, "… ") {
			t.Fatalf("expected chunk %d to start with overlap from the previous chunk: %q", i, draft.Content[:40])
		}
	}
	// A new section starts clean.
	drafts = chunkDocumentText("Guide", "# A\n"+paragraphs[0]+"\n\n"+paragraphs[1]+"\n\n# B\n"+paragraphs[2], documentChunkMaxLength)
	if last := drafts[len(drafts)-1]; last.Heading != "B" || strings.HasPrefix(last.Content, "…") {
		t.Fatalf("expected section B to start without overlap, got %+v", last)
	}
}

func TestKnowledgeListCanExcludeDocumentChunks(t *testing.T) {
	fx := newDocumentFixture(t)
	if _, err := fx.service.CreateDocumentSource(context.Background(), fx.actor, DocumentSourceInput{Title: "Hours", RawText: "Open 9am to 5pm."}); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.service.CreateKnowledgeEntry(context.Background(), fx.actor, KnowledgeEntryInput{Kind: KnowledgeKindFAQ, Title: "Parking", Question: "Is there parking?", Answer: "Yes, free parking.", Status: core.StatusActive}); err != nil {
		t.Fatal(err)
	}
	all, err := fx.service.ListKnowledgeEntries(context.Background(), fx.actor, KnowledgeEntryFilter{})
	if err != nil {
		t.Fatal(err)
	}
	manual, err := fx.service.ListKnowledgeEntries(context.Background(), fx.actor, KnowledgeEntryFilter{ExcludeSourceType: KnowledgeSourceDocumentChunk})
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 || len(manual) != 1 || manual[0].Title != "Parking" {
		t.Fatalf("expected the filter to hide document chunks, all=%d manual=%+v", len(all), manual)
	}
}
