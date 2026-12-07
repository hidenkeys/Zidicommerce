package bot

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/hidenkeys/zidicommerce/apps/api/internal/auth"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/commerce/core"
	"gorm.io/gorm"
)

// documentChunkerVersion is bumped when chunkDocumentText changes in a way
// that should re-split documents saved earlier.
const documentChunkerVersion = 2

// RechunkResult counts what RechunkDocumentSources did.
type RechunkResult struct {
	Rechunked int
	Skipped   int
}

// RechunkDocumentSources re-splits documents saved by an older chunker.
// A source is left alone when the new rules give no more sections, when it
// has no creator to attribute the change to, or when the merchant edited or
// archived knowledge made from it. Old knowledge is archived, never deleted;
// new sections are approved only if every old section was approved and live.
func (s *Service) RechunkDocumentSources(ctx context.Context, limit int) (RechunkResult, error) {
	result := RechunkResult{}
	var sources []DocumentSource
	if err := s.db.WithContext(ctx).
		Where("status <> ? AND raw_text <> ''", DocumentStatusArchived).
		Order("created_at ASC").Find(&sources).Error; err != nil {
		return result, err
	}
	for _, source := range sources {
		if limit > 0 && result.Rechunked >= limit {
			break
		}
		metadata := metadataMap(source.Metadata)
		if version, ok := metadata["chunker_version"].(float64); ok && int(version) >= documentChunkerVersion {
			continue
		}
		done, err := s.rechunkDocumentSource(ctx, source, metadata)
		if err != nil {
			return result, err
		}
		if done {
			result.Rechunked++
		} else {
			result.Skipped++
		}
	}
	return result, nil
}

func (s *Service) rechunkDocumentSource(ctx context.Context, source DocumentSource, metadata map[string]any) (bool, error) {
	markVersion := func(tx *gorm.DB) error {
		metadata["chunker_version"] = documentChunkerVersion
		return tx.Model(&DocumentSource{}).Where("id = ?", source.ID).Update("metadata", jsonValue(metadata)).Error
	}
	drafts := chunkDocumentText(source.Title, source.RawText, documentChunkMaxLength)
	var chunks []DocumentChunk
	if err := s.db.WithContext(ctx).Where("organization_id = ? AND document_source_id = ? AND status <> ?", source.OrganizationID, source.ID, DocumentChunkStatusArchived).Order("chunk_index ASC").Find(&chunks).Error; err != nil {
		return false, err
	}
	if len(drafts) <= len(chunks) || source.CreatedBy == nil {
		return false, markVersion(s.db.WithContext(ctx))
	}
	allLive := len(chunks) > 0
	var linked []KnowledgeEntry
	for _, chunk := range chunks {
		if chunk.Status != DocumentChunkStatusApproved || chunk.KnowledgeEntryID == nil {
			allLive = false
			if chunk.KnowledgeEntryID == nil {
				continue
			}
		}
		var entry KnowledgeEntry
		if err := s.db.WithContext(ctx).Where("organization_id = ? AND id = ?", source.OrganizationID, *chunk.KnowledgeEntryID).First(&entry).Error; err != nil {
			if err == gorm.ErrRecordNotFound {
				allLive = false
				continue
			}
			return false, err
		}
		// Respect the merchant's own edits and archive decisions.
		if strings.TrimSpace(entry.Answer) != strings.TrimSpace(chunk.Content) || entry.Status != core.StatusActive {
			return false, markVersion(s.db.WithContext(ctx))
		}
		linked = append(linked, entry)
	}
	if !allLive && len(linked) > 0 {
		// Partly reviewed: re-splitting would pull live knowledge back into review.
		return false, markVersion(s.db.WithContext(ctx))
	}
	actor := auth.CurrentUser{ID: *source.CreatedBy, OrganizationID: source.OrganizationID}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		now := s.now()
		for _, entry := range linked {
			if err := tx.Model(&KnowledgeEntry{}).Where("id = ?", entry.ID).Updates(map[string]any{"status": "archived", "embedding_status": KnowledgeEmbeddingStatusDisabled, "embedding": nil, "embedding_error": "", "updated_at": now}).Error; err != nil {
				return err
			}
		}
		if err := tx.Where("organization_id = ? AND document_source_id = ?", source.OrganizationID, source.ID).Delete(&DocumentChunk{}).Error; err != nil {
			return err
		}
		fresh := documentChunksFromDrafts(source.OrganizationID, source.ID, drafts)
		if err := tx.Create(&fresh).Error; err != nil {
			return err
		}
		if allLive {
			for _, chunk := range fresh {
				if _, err := s.approveDocumentChunkTx(ctx, tx, actor, chunk.ID, DocumentChunkApprovalInput{}, false); err != nil {
					return err
				}
			}
		} else if err := tx.Model(&DocumentSource{}).Where("id = ?", source.ID).Updates(map[string]any{"status": DocumentStatusReviewRequired, "updated_at": now}).Error; err != nil {
			return err
		}
		if err := markVersion(tx); err != nil {
			return err
		}
		audit, _ := json.Marshal(map[string]any{"previous_chunks": len(chunks), "chunks": len(fresh), "approved": allLive, "archived_knowledge": len(linked)})
		return auditTx(tx, source.OrganizationID, actor.ID, "merchant_document_source", source.ID, "document_source_rechunked", string(audit))
	})
	return err == nil, err
}
