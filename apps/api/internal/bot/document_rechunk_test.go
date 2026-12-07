package bot

import (
	"context"
	"testing"

	"github.com/hidenkeys/zidicommerce/apps/api/internal/commerce/core"
)

const rechunkHandbook = "Opening hours\n\nWe open Monday to Saturday, 9am to 9pm.\n\nDelivery\n\nWe deliver within Lagos mainland.\n\nRefunds\n\nTell us within 2 hours."

// oldStyleSource stores a document the way the previous chunker did: one chunk.
func oldStyleSource(t *testing.T, fx botFixture, approve bool) DocumentSource {
	t.Helper()
	ctx := context.Background()
	source, err := fx.service.CreateDocumentSource(ctx, fx.actor, DocumentSourceInput{Title: "Handbook", SourceType: DocumentSourcePastedText, RawText: rechunkHandbook})
	if err != nil {
		t.Fatal(err)
	}
	if err := fx.db.Where("document_source_id = ?", source.ID).Delete(&DocumentChunk{}).Error; err != nil {
		t.Fatal(err)
	}
	old := documentChunksFromDrafts(source.OrganizationID, source.ID, []documentChunkDraft{{Title: "Handbook", Content: rechunkHandbook}})
	if err := fx.db.Create(&old).Error; err != nil {
		t.Fatal(err)
	}
	if err := fx.db.Model(&DocumentSource{}).Where("id = ?", source.ID).Update("metadata", "{}").Error; err != nil {
		t.Fatal(err)
	}
	if approve {
		if _, err := fx.service.ApproveDocumentChunk(ctx, fx.actor, old[0].ID, DocumentChunkApprovalInput{}); err != nil {
			t.Fatal(err)
		}
	}
	return source
}

func activeEntries(t *testing.T, fx botFixture) []KnowledgeEntry {
	t.Helper()
	var entries []KnowledgeEntry
	if err := fx.db.Where("organization_id = ? AND status = ?", fx.actor.OrganizationID, core.StatusActive).Order("title").Find(&entries).Error; err != nil {
		t.Fatal(err)
	}
	return entries
}

func TestRechunkSplitsApprovedDocumentAndKeepsItLive(t *testing.T) {
	fx := newBotFixture(t)
	oldStyleSource(t, fx, true)
	if n := len(activeEntries(t, fx)); n != 1 {
		t.Fatalf("setup: want 1 active entry, got %d", n)
	}
	res, err := fx.service.RechunkDocumentSources(context.Background(), 0)
	if err != nil || res.Rechunked != 1 {
		t.Fatalf("rechunk: %+v %v", res, err)
	}
	entries := activeEntries(t, fx)
	if len(entries) != 3 || entries[0].Title != "Delivery" || entries[1].Title != "Opening hours" || entries[2].Title != "Refunds" {
		t.Fatalf("want 3 section entries, got %+v", entries)
	}
	var archived int64
	fx.db.Model(&KnowledgeEntry{}).Where("status = ?", "archived").Count(&archived)
	if archived != 1 {
		t.Fatalf("old entry should be archived, got %d archived", archived)
	}
	again, err := fx.service.RechunkDocumentSources(context.Background(), 0)
	if err != nil || again.Rechunked != 0 || len(activeEntries(t, fx)) != 3 {
		t.Fatalf("second run should do nothing: %+v %v", again, err)
	}
}

func TestRechunkLeavesMerchantEditsAlone(t *testing.T) {
	fx := newBotFixture(t)
	oldStyleSource(t, fx, true)
	if err := fx.db.Model(&KnowledgeEntry{}).Where("organization_id = ?", fx.actor.OrganizationID).Update("answer", "Edited by the merchant").Error; err != nil {
		t.Fatal(err)
	}
	res, err := fx.service.RechunkDocumentSources(context.Background(), 0)
	if err != nil || res.Rechunked != 0 || res.Skipped != 1 {
		t.Fatalf("edited source must be skipped: %+v %v", res, err)
	}
	if entries := activeEntries(t, fx); len(entries) != 1 || entries[0].Answer != "Edited by the merchant" {
		t.Fatalf("merchant edit lost: %+v", entries)
	}
}

func TestRechunkKeepsUnreviewedDocumentsInReview(t *testing.T) {
	fx := newBotFixture(t)
	source := oldStyleSource(t, fx, false)
	if _, err := fx.service.RechunkDocumentSources(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	var chunks []DocumentChunk
	fx.db.Where("document_source_id = ?", source.ID).Find(&chunks)
	if len(chunks) != 3 || len(activeEntries(t, fx)) != 0 {
		t.Fatalf("want 3 chunks awaiting review and no knowledge, got %d chunks", len(chunks))
	}
	for _, c := range chunks {
		if c.Status != DocumentChunkStatusReviewRequired {
			t.Fatalf("chunk %q should await review, got %s", c.Title, c.Status)
		}
	}
}

func TestEditingDocumentTextRetiresKnowledgeFromOldText(t *testing.T) {
	fx := newBotFixture(t)
	ctx := context.Background()
	source, err := fx.service.CreateDocumentSource(ctx, fx.actor, DocumentSourceInput{Title: "Delivery policy", RawText: "Delivery takes 48 hours.", AutoApprove: true})
	if err != nil {
		t.Fatal(err)
	}
	if entries := activeEntries(t, fx); len(entries) != 1 {
		t.Fatalf("setup: want 1 active entry, got %d", len(entries))
	}
	// Without approval the new text waits for review and the old answer is gone.
	if _, err := fx.service.UpdateDocumentSource(ctx, fx.actor, source.ID, DocumentSourceInput{RawText: "Delivery now takes 24 hours."}); err != nil {
		t.Fatal(err)
	}
	if entries := activeEntries(t, fx); len(entries) != 0 {
		t.Fatalf("old 48-hour answer still live: %+v", entries)
	}
	// With approval only the new text is live.
	if _, err := fx.service.UpdateDocumentSource(ctx, fx.actor, source.ID, DocumentSourceInput{RawText: "Delivery takes 12 hours.", AutoApprove: true}); err != nil {
		t.Fatal(err)
	}
	if entries := activeEntries(t, fx); len(entries) != 1 || entries[0].Answer != "Delivery takes 12 hours." {
		t.Fatalf("want only the new answer live, got %+v", entries)
	}
}
