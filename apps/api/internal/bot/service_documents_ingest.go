package bot

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/google/uuid"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/auth"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/commerce/core"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/httperror"
	"gorm.io/gorm"
)

// maxDocumentChunks caps how many chunks (and knowledge entries) one document
// can create, so a huge file cannot flood an organization's knowledge.
const maxDocumentChunks = 500

// UploadDocumentSource extracts text from an uploaded file, chunks it and makes
// every chunk available to the assistant straight away. The file itself is not
// stored; only its text, name, type and hash are kept.
func (s *Service) UploadDocumentSource(ctx context.Context, actor auth.CurrentUser, input DocumentUploadInput) (DocumentSource, error) {
	if !canManageKnowledge(actor.Role) {
		return DocumentSource{}, httperror.Forbidden("You cannot manage merchant documents")
	}
	if len(input.Data) > MaxDocumentUploadBytes {
		return DocumentSource{}, httperror.New(413, "file_too_large", "Files can be up to 10 MB (this one is "+describeUploadSize(len(input.Data))+")")
	}
	sum := sha256.Sum256(input.Data)
	digest := hex.EncodeToString(sum[:])
	var duplicate DocumentSource
	err := s.db.WithContext(ctx).
		Where("organization_id = ? AND content_sha256 = ? AND status <> ?", actor.OrganizationID, digest, DocumentStatusArchived).
		First(&duplicate).Error
	if err == nil {
		return DocumentSource{}, httperror.Conflict("This file is already in your documents as “" + duplicate.Title + "”")
	}
	if err != gorm.ErrRecordNotFound {
		return DocumentSource{}, err
	}
	extracted, err := extractDocumentText(ctx, input.Filename, input.Data)
	if err != nil {
		return DocumentSource{}, err
	}
	title := strings.TrimSpace(input.Title)
	if title == "" {
		title = documentTitleFromFilename(input.Filename)
	}
	drafts := chunkDocumentText(title, extracted.Text, documentChunkMaxLength)
	if len(drafts) == 0 {
		return DocumentSource{}, unprocessable("No readable text was found in this file")
	}
	if len(drafts) > maxDocumentChunks {
		return DocumentSource{}, unprocessable("This document is too long. Split it into smaller files (up to about 500,000 characters each).")
	}
	source := DocumentSource{
		ID:               uuid.New(),
		OrganizationID:   actor.OrganizationID,
		Title:            title,
		SourceType:       DocumentSourceUpload,
		OriginalFilename: strings.TrimSpace(input.Filename),
		SourceLabel:      strings.TrimSpace(input.SourceLabel),
		MimeType:         extracted.MimeType,
		ContentSHA256:    digest,
		RawText:          extracted.Text,
		CreatedBy:        &actor.ID,
		Metadata:         "{}",
	}
	if err := s.createAutoApprovedDocumentSource(ctx, actor, &source, drafts); err != nil {
		return DocumentSource{}, err
	}
	return s.GetDocumentSource(ctx, actor, source.ID)
}

// createAutoApprovedDocumentSource stores the source, its chunks and one active
// knowledge entry per chunk in a single transaction, then queues embedding.
func (s *Service) createAutoApprovedDocumentSource(ctx context.Context, actor auth.CurrentUser, source *DocumentSource, drafts []documentChunkDraft) error {
	source.Status = DocumentStatusActive
	source.Metadata = withAutoApproved(source.Metadata)
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(source).Error; err != nil {
			return err
		}
		chunks := documentChunksFromDrafts(actor.OrganizationID, source.ID, drafts)
		if err := s.autoApproveChunksTx(ctx, tx, actor, *source, chunks); err != nil {
			return err
		}
		return auditTx(tx, actor.OrganizationID, actor.ID, "merchant_document_source", source.ID, "document_source_created", documentSourceAuditMetadata(*source, len(chunks)))
	})
}

// autoApproveChunksTx creates the knowledge entries for new chunks, links them
// and inserts the chunks as approved. Chunks must not exist yet.
func (s *Service) autoApproveChunksTx(ctx context.Context, tx *gorm.DB, actor auth.CurrentUser, source DocumentSource, chunks []DocumentChunk) error {
	if len(chunks) == 0 {
		return nil
	}
	now := s.now()
	entries := make([]KnowledgeEntry, 0, len(chunks))
	for i := range chunks {
		input := knowledgeInputFromChunk(chunks[i], source, actor, now, DocumentChunkApprovalInput{})
		entry, err := knowledgeEntryFromInput(actor.OrganizationID, input, true)
		if err != nil {
			return err
		}
		s.applyKnowledgeEmbeddingLifecycle(&entry)
		entries = append(entries, entry)
		chunks[i].Status = DocumentChunkStatusApproved
	}
	if err := tx.CreateInBatches(&entries, 100).Error; err != nil {
		return err
	}
	for i := range chunks {
		chunks[i].KnowledgeEntryID = &entries[i].ID
	}
	if err := tx.CreateInBatches(&chunks, 100).Error; err != nil {
		return err
	}
	return s.enqueueKnowledgeEmbeddingBatchTx(ctx, tx, actor.OrganizationID)
}

// ReindexDocumentSource re-embeds every active entry of a document, for
// example after a failed run or a model change.
func (s *Service) ReindexDocumentSource(ctx context.Context, actor auth.CurrentUser, sourceID uuid.UUID) (DocumentSource, error) {
	if !canManageKnowledge(actor.Role) {
		return DocumentSource{}, httperror.Forbidden("You cannot manage merchant documents")
	}
	var source DocumentSource
	if err := s.db.WithContext(ctx).Where("organization_id = ? AND id = ?", actor.OrganizationID, sourceID).First(&source).Error; err != nil {
		return DocumentSource{}, mapNotFound(err, "Document source not found")
	}
	if !s.embeddingsEnabled {
		return DocumentSource{}, httperror.BadRequest("Semantic search is not enabled for this workspace")
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		linkedIDs, err := linkedKnowledgeIDsForSource(tx, actor.OrganizationID, source.ID)
		if err != nil || len(linkedIDs) == 0 {
			return err
		}
		if err := tx.Model(&KnowledgeEntry{}).
			Where("organization_id = ? AND id IN ? AND status = ?", actor.OrganizationID, linkedIDs, core.StatusActive).
			Updates(map[string]any{"embedding_status": KnowledgeEmbeddingStatusPending, "embedding_error": "", "updated_at": s.now()}).Error; err != nil {
			return err
		}
		if err := s.enqueueKnowledgeEmbeddingBatchTx(ctx, tx, actor.OrganizationID); err != nil {
			return err
		}
		return auditTx(tx, actor.OrganizationID, actor.ID, "merchant_document_source", source.ID, "document_source_reindexed", "{}")
	})
	if err != nil {
		return DocumentSource{}, err
	}
	return s.GetDocumentSource(ctx, actor, sourceID)
}

// archiveLinkedEntriesTx archives the knowledge entries made from a source's
// chunks so archived or replaced documents stop reaching customers.
func archiveLinkedEntriesTx(tx *gorm.DB, organizationID uuid.UUID, entryIDs []uuid.UUID, now any) (int64, error) {
	if len(entryIDs) == 0 {
		return 0, nil
	}
	result := tx.Model(&KnowledgeEntry{}).
		Where("organization_id = ? AND id IN ? AND status <> ?", organizationID, entryIDs, "archived").
		Updates(map[string]any{"status": "archived", "embedding_status": KnowledgeEmbeddingStatusDisabled, "embedding": nil, "embedding_error": "", "updated_at": now})
	return result.RowsAffected, result.Error
}

func withAutoApproved(raw string) string {
	metadata := metadataMap(raw)
	metadata["auto_approved"] = true
	return jsonValue(metadata)
}

func sourceAutoApproved(source DocumentSource) bool {
	value, ok := metadataMap(source.Metadata)["auto_approved"].(bool)
	return ok && value
}

// syncChunkKnowledgeTx applies a chunk edit to the knowledge entry made from
// it, for auto-approved documents, so what the assistant says always matches
// the chunk the merchant sees. Changed text goes back to pending embedding.
func (s *Service) syncChunkKnowledgeTx(ctx context.Context, tx *gorm.DB, organizationID uuid.UUID, chunk DocumentChunk, chunkUpdates map[string]any) error {
	if chunk.KnowledgeEntryID == nil {
		return nil
	}
	var source DocumentSource
	if err := tx.Where("organization_id = ? AND id = ?", organizationID, chunk.DocumentSourceID).First(&source).Error; err != nil {
		return mapNotFound(err, "Document source not found")
	}
	if !sourceAutoApproved(source) {
		return nil
	}
	var entry KnowledgeEntry
	if err := tx.Where("organization_id = ? AND id = ?", organizationID, *chunk.KnowledgeEntryID).First(&entry).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil
		}
		return err
	}
	updates := map[string]any{}
	if content, ok := chunkUpdates["content"].(string); ok && content != entry.Answer {
		updates["answer"] = content
	}
	if title, ok := chunkUpdates["title"].(string); ok && title != entry.Title {
		updates["title"] = title
	}
	if status, ok := chunkUpdates["status"].(string); ok {
		switch status {
		case DocumentChunkStatusArchived:
			if entry.Status != "archived" {
				updates["status"] = "archived"
			}
		case DocumentChunkStatusApproved:
			if entry.Status != core.StatusActive {
				updates["status"] = core.StatusActive
			}
		}
	}
	if len(updates) == 0 {
		return nil
	}
	applyKnowledgeEmbeddingUpdates(s.embeddingsEnabled, entry, updates)
	updates["updated_at"] = s.now()
	if err := tx.Model(&entry).Updates(updates).Error; err != nil {
		return err
	}
	if status, _ := updates["embedding_status"].(string); status == KnowledgeEmbeddingStatusPending {
		return s.enqueueKnowledgeEmbeddingBatchTx(ctx, tx, organizationID)
	}
	return nil
}
