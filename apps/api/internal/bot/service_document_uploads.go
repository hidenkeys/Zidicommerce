package bot

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/auth"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/docextract"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/httperror"
	"github.com/ledongthuc/pdf"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const maxDocumentUploadBytes = 10 * 1024 * 1024

func (s *Service) UploadDocumentSources(ctx context.Context, actor auth.CurrentUser, input DocumentUploadInput) ([]DocumentSource, error) {
	if !canManageKnowledge(actor.Role) {
		return nil, httperror.Forbidden("You cannot manage merchant documents")
	}
	if len(input.Files) < 1 || len(input.Files) > 10 {
		return nil, httperror.BadRequest("Upload 1-10 documents")
	}
	if input.Kind != "" && !validKnowledgeKind(input.Kind) {
		return nil, httperror.BadRequest("Knowledge kind is not valid")
	}
	inputs := make([]DocumentSourceInput, 0, len(input.Files))
	total := 0
	for _, file := range input.Files {
		name := strings.TrimSpace(file.Name)
		if name == "" || len(name) > 255 || len(file.Data) > base64.StdEncoding.EncodedLen(maxDocumentUploadBytes) {
			return nil, httperror.BadRequest("Each document must have a name and be at most 10 MB")
		}
		raw, err := base64.StdEncoding.Strict().DecodeString(file.Data)
		if err != nil || len(raw) == 0 || len(raw) > maxDocumentUploadBytes {
			return nil, httperror.BadRequest("Invalid document data or document exceeds 10 MB")
		}
		total += len(raw)
		if total > 20*1024*1024 {
			return nil, httperror.BadRequest("Documents must total at most 20 MB")
		}
		text, mime, err := extractDocument(name, raw)
		if err != nil {
			return nil, err
		}
		in := DocumentSourceInput{Title: strings.TrimSuffix(path.Base(name), path.Ext(name)), SourceType: DocumentSourceUpload, OriginalFilename: name, MimeType: mime, RawText: text, Kind: input.Kind, AutoApprove: input.AutoApprove}
		if _, _, err := documentSourceFromInput(actor, in, true); err != nil {
			return nil, err
		}
		inputs = append(inputs, in)
	}
	sources := make([]DocumentSource, 0, len(inputs))
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		service := &Service{db: tx, jobs: s.jobs, embeddingsEnabled: s.embeddingsEnabled, now: s.now}
		for _, in := range inputs {
			source, err := service.CreateDocumentSource(ctx, actor, in)
			if err != nil {
				return err
			}
			sources = append(sources, source)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return sources, nil
}

func extractDocument(name string, raw []byte) (text, mime string, err error) {
	invalid := func() (string, string, error) {
		return "", "", httperror.BadRequest(fmt.Sprintf("%s is not a supported PDF, DOCX, TXT or MD document", name))
	}
	switch {
	case bytes.HasPrefix(raw, []byte("%PDF")):
		mime = "application/pdf"
		// Invalid/encrypted files are rejected, including parser panics on malformed input.
		text, err = pdfText(raw)
		if err != nil {
			return invalid()
		}
		if strings.TrimSpace(text) == "" {
			return "", "", httperror.BadRequest(name + " has no selectable text. Paste the text, or attach it in Zidi and ask it to save it as business knowledge.")
		}
	case bytes.HasPrefix(raw, []byte{'P', 'K', 3, 4}):
		entries, e := docextract.ReadOffice(raw)
		if e != nil || entries["word/document.xml"] == nil {
			return invalid()
		}
		text, err = docextract.DOCXText(entries["word/document.xml"])
		if err != nil {
			return invalid()
		}
		mime = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	case (strings.EqualFold(path.Ext(name), ".txt") || strings.EqualFold(path.Ext(name), ".md")) && utf8.Valid(raw) && !bytes.ContainsRune(raw, 0):
		text = string(raw)
		mime = "text/plain"
		if strings.EqualFold(path.Ext(name), ".md") {
			mime = "text/markdown"
		}
	default:
		return invalid()
	}
	if strings.TrimSpace(text) == "" {
		return "", "", httperror.BadRequest(name + " has no text")
	}
	return text, mime, nil
}
func pdfText(raw []byte) (text string, err error) {
	defer func() {
		if recover() != nil {
			err = fmt.Errorf("invalid PDF")
		}
	}()
	reader, err := pdf.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return "", err
	}
	var out strings.Builder
	for i := 1; i <= reader.NumPage(); i++ {
		page := reader.Page(i)
		if page.V.IsNull() {
			continue
		}
		out.WriteString(pdfPageText(page.Content().Text))
		if out.Len() > 20*1024*1024 {
			return "", fmt.Errorf("PDF text exceeds limit")
		}
		out.WriteByte('\n')
	}
	return out.String(), nil
}

// pdfPageText rebuilds lines and word gaps from glyph positions: a new line
// when the baseline moves, a space when the next glyph is visibly apart.
func pdfPageText(texts []pdf.Text) string {
	var b strings.Builder
	for i, t := range texts {
		if i > 0 {
			prev := texts[i-1]
			size := prev.FontSize
			if size <= 0 {
				size = 10
			}
			dy := t.Y - prev.Y
			dx := t.X - (prev.X + prev.W)
			switch {
			case dy > size*0.5 || dy < -size*0.5:
				b.WriteByte('\n')
			case (dx > size*0.15 || dx < -size*0.15) && !strings.HasSuffix(prev.S, " ") && !strings.HasPrefix(t.S, " "):
				b.WriteByte(' ')
			}
		}
		b.WriteString(t.S)
	}
	return strings.TrimSpace(b.String()) + "\n"
}

func (s *Service) ApproveAllDocumentChunks(ctx context.Context, actor auth.CurrentUser, sourceID uuid.UUID) (DocumentSource, error) {
	if !canManageKnowledge(actor.Role) {
		return DocumentSource{}, httperror.Forbidden("You cannot manage merchant documents")
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var source DocumentSource
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("organization_id = ? AND id = ?", actor.OrganizationID, sourceID).First(&source).Error; err != nil {
			return mapNotFound(err, "Document source not found")
		}
		if source.Status == DocumentStatusArchived {
			return httperror.BadRequest("Archived document sources cannot be approved")
		}
		var chunks []DocumentChunk
		if err := tx.Where("organization_id = ? AND document_source_id = ? AND status NOT IN ?", actor.OrganizationID, sourceID, []string{DocumentChunkStatusArchived, DocumentChunkStatusApproved}).Order("chunk_index ASC").Find(&chunks).Error; err != nil {
			return err
		}
		for _, chunk := range chunks {
			if _, err := s.approveDocumentChunkTx(ctx, tx, actor, chunk.ID, DocumentChunkApprovalInput{}, true); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return DocumentSource{}, err
	}
	return s.GetDocumentSource(ctx, actor, sourceID)
}

// CreateKnowledgeBatch participates in the caller's transaction while retaining
// the normal knowledge validation, audit and embedding lifecycle.
func (s *Service) CreateKnowledgeBatch(ctx context.Context, tx *gorm.DB, actor auth.CurrentUser, inputs []KnowledgeEntryInput) ([]KnowledgeEntry, error) {
	service := &Service{db: tx, jobs: s.jobs, embeddingsEnabled: s.embeddingsEnabled, now: s.now}
	entries := make([]KnowledgeEntry, 0, len(inputs))
	for _, input := range inputs {
		entry, err := service.CreateKnowledgeEntry(ctx, actor, input)
		if err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}
	return entries, nil
}
