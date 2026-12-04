package ai

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/bot"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/jobs"
	"gorm.io/gorm"
)

type EmbeddingProvider interface {
	Name() string
	Model() string
	Embed(ctx context.Context, input string) ([]float32, error)
}

type EmbeddingOptions struct {
	Enabled               bool
	VectorSearchEnabled   bool
	Model                 string
	Dimensions            int
	VectorSearchThreshold float64
}

type disabledEmbeddingProvider struct{}

func (disabledEmbeddingProvider) Name() string  { return "disabled" }
func (disabledEmbeddingProvider) Model() string { return "" }
func (disabledEmbeddingProvider) Embed(context.Context, string) ([]float32, error) {
	return nil, errors.New("embeddings are disabled")
}

type HashEmbeddingProvider struct {
	model      string
	dimensions int
}

func NewHashEmbeddingProvider(model string, dimensions int) HashEmbeddingProvider {
	if dimensions <= 0 {
		dimensions = 1536
	}
	if strings.TrimSpace(model) == "" {
		model = "local_hash"
	}
	return HashEmbeddingProvider{model: model, dimensions: dimensions}
}

func (p HashEmbeddingProvider) Name() string  { return "local_hash" }
func (p HashEmbeddingProvider) Model() string { return p.model }
func (p HashEmbeddingProvider) Embed(_ context.Context, input string) ([]float32, error) {
	vector := make([]float32, p.dimensions)
	for _, token := range strings.Fields(normalizeAIText(input)) {
		sum := sha256.Sum256([]byte(token))
		idx := int(sum[0]) % p.dimensions
		weight := float32(1)
		if len(token) > 8 {
			weight = 1.5
		}
		vector[idx] += weight
	}
	return vector, nil
}

type knowledgeEmbeddingJobPayload struct {
	KnowledgeEntryID string `json:"knowledge_entry_id"`
}

func normalizeEmbeddingOptions(options EmbeddingOptions) EmbeddingOptions {
	if options.Dimensions <= 0 {
		options.Dimensions = 1536
	}
	if options.VectorSearchThreshold <= 0 || options.VectorSearchThreshold > 1 {
		options.VectorSearchThreshold = 0.72
	}
	return options
}

func (s *Service) ConfigureEmbeddings(provider EmbeddingProvider, options EmbeddingOptions) {
	options = normalizeEmbeddingOptions(options)
	if provider == nil {
		provider = disabledEmbeddingProvider{}
	}
	s.embeddingProvider = provider
	s.embeddingOptions = options
}

func (s *Service) ProcessKnowledgeEmbeddingJob(ctx context.Context, job jobs.Job) error {
	var payload knowledgeEmbeddingJobPayload
	if err := json.Unmarshal([]byte(job.Payload), &payload); err != nil {
		return jobs.PermanentError{Err: err}
	}
	entryID, err := uuid.Parse(payload.KnowledgeEntryID)
	if err != nil {
		return jobs.PermanentError{Err: err}
	}
	if job.OrganizationID != nil {
		return s.RefreshKnowledgeEmbeddingForOrganization(ctx, *job.OrganizationID, entryID)
	}
	return s.RefreshKnowledgeEmbedding(ctx, entryID)
}

func (s *Service) RefreshKnowledgeEmbedding(ctx context.Context, entryID uuid.UUID) error {
	return s.refreshKnowledgeEmbedding(ctx, uuid.Nil, entryID)
}

func (s *Service) RefreshKnowledgeEmbeddingForOrganization(ctx context.Context, organizationID uuid.UUID, entryID uuid.UUID) error {
	return s.refreshKnowledgeEmbedding(ctx, organizationID, entryID)
}

func (s *Service) refreshKnowledgeEmbedding(ctx context.Context, organizationID uuid.UUID, entryID uuid.UUID) error {
	query := s.db.WithContext(ctx).Model(&bot.KnowledgeEntry{}).Where("id = ?", entryID)
	if organizationID != uuid.Nil {
		query = query.Where("organization_id = ?", organizationID)
	}
	if !s.embeddingOptions.Enabled || s.embeddingProvider == nil {
		return query.Updates(map[string]any{"embedding_status": bot.KnowledgeEmbeddingStatusDisabled, "embedding_error": "", "embedded_at": nil, "embedding": nil}).Error
	}
	var entry bot.KnowledgeEntry
	find := s.db.WithContext(ctx).Where("id = ?", entryID)
	if organizationID != uuid.Nil {
		find = find.Where("organization_id = ?", organizationID)
	}
	if err := find.First(&entry).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return jobs.PermanentError{Err: err}
		}
		return err
	}
	if entry.Status != "active" {
		return s.db.WithContext(ctx).Model(&entry).Updates(map[string]any{"embedding_status": bot.KnowledgeEmbeddingStatusDisabled, "embedding_error": "", "embedded_at": nil, "embedding": nil}).Error
	}
	sourceText := bot.KnowledgeEmbeddingSourceText(entry)
	hash := bot.KnowledgeEmbeddingHash(entry)
	vector, err := s.embeddingProvider.Embed(ctx, sourceText)
	if err != nil {
		return s.db.WithContext(ctx).Model(&entry).Updates(map[string]any{
			"embedding_status":       bot.KnowledgeEmbeddingStatusFailed,
			"embedding_error":        truncateEmbeddingError(err),
			"embedding_content_hash": hash,
			"updated_at":             time.Now().UTC(),
		}).Error
	}
	if len(vector) == 0 {
		err := errors.New("embedding provider returned an empty vector")
		return s.db.WithContext(ctx).Model(&entry).Updates(map[string]any{
			"embedding_status":       bot.KnowledgeEmbeddingStatusFailed,
			"embedding_error":        truncateEmbeddingError(err),
			"embedding_content_hash": hash,
			"updated_at":             time.Now().UTC(),
		}).Error
	}
	now := time.Now().UTC()
	serialized := serializeEmbeddingVector(vector)
	return s.db.WithContext(ctx).Model(&entry).Updates(map[string]any{
		"embedding":              serialized,
		"embedding_status":       bot.KnowledgeEmbeddingStatusReady,
		"embedding_model":        firstNonEmpty(s.embeddingOptions.Model, s.embeddingProvider.Model()),
		"embedding_content_hash": hash,
		"embedding_error":        "",
		"embedded_at":            &now,
		"updated_at":             now,
	}).Error
}

func (s *Service) RefreshStaleKnowledgeEmbeddings(ctx context.Context, limit int) (int, error) {
	if limit <= 0 {
		limit = 25
	}
	// Page through every active entry: staleness is a content-hash comparison
	// that cannot be expressed in SQL, and a fixed window of the oldest rows
	// would stop reaching newer stale entries once the old ones are ready.
	const pageSize = 200
	processed := 0
	for offset := 0; processed < limit; offset += pageSize {
		var entries []bot.KnowledgeEntry
		if err := s.db.WithContext(ctx).
			Where("status = ?", "active").
			Order("updated_at ASC, id ASC").
			Offset(offset).
			Limit(pageSize).
			Find(&entries).Error; err != nil {
			return processed, err
		}
		for _, entry := range entries {
			if processed >= limit {
				break
			}
			if entry.EmbeddingStatus == bot.KnowledgeEmbeddingStatusReady && entry.EmbeddingContentHash == bot.KnowledgeEmbeddingHash(entry) {
				continue
			}
			if err := s.RefreshKnowledgeEmbedding(ctx, entry.ID); err != nil {
				return processed, err
			}
			processed++
		}
		if len(entries) < pageSize {
			break
		}
	}
	return processed, nil
}

// knowledgeEmbeddingBatchSize is how many entries one batch job embeds. It keeps
// each job to a few seconds so outbound WhatsApp sends, which share the worker,
// are never held up behind a large document.
const knowledgeEmbeddingBatchSize = 32

type knowledgeEmbeddingBatchPayload struct {
	OrganizationID string `json:"organization_id"`
}

// ProcessKnowledgeEmbeddingBatchJob embeds up to knowledgeEmbeddingBatchSize
// pending entries of one organization and re-enqueues itself while more remain.
func (s *Service) ProcessKnowledgeEmbeddingBatchJob(ctx context.Context, job jobs.Job) error {
	organizationID := uuid.Nil
	if job.OrganizationID != nil {
		organizationID = *job.OrganizationID
	} else {
		var payload knowledgeEmbeddingBatchPayload
		if err := json.Unmarshal([]byte(job.Payload), &payload); err != nil {
			return jobs.PermanentError{Err: err}
		}
		parsed, err := uuid.Parse(payload.OrganizationID)
		if err != nil {
			return jobs.PermanentError{Err: err}
		}
		organizationID = parsed
	}
	if !s.embeddingOptions.Enabled || s.embeddingProvider == nil {
		return nil
	}
	var entries []bot.KnowledgeEntry
	if err := s.db.WithContext(ctx).
		Where("organization_id = ? AND status = ? AND embedding_status = ?", organizationID, "active", bot.KnowledgeEmbeddingStatusPending).
		Order("updated_at ASC, id ASC").
		Limit(knowledgeEmbeddingBatchSize).
		Find(&entries).Error; err != nil {
		return err
	}
	if len(entries) == 0 {
		return nil
	}
	texts := make([]string, len(entries))
	for i, entry := range entries {
		texts[i] = bot.KnowledgeEmbeddingSourceText(entry)
	}
	vectors, err := s.embedDocuments(ctx, texts)
	if err != nil {
		var mismatch ErrEmbeddingDimensionMismatch
		if errors.As(err, &mismatch) {
			// Configuration error: mark the batch failed so the admin shows it,
			// and stop retrying until someone fixes the settings and reindexes.
			ids := make([]uuid.UUID, len(entries))
			for i, entry := range entries {
				ids[i] = entry.ID
			}
			if markErr := s.db.WithContext(ctx).Model(&bot.KnowledgeEntry{}).
				Where("organization_id = ? AND id IN ?", organizationID, ids).
				Updates(map[string]any{"embedding_status": bot.KnowledgeEmbeddingStatusFailed, "embedding_error": truncateEmbeddingError(err)}).Error; markErr != nil {
				return markErr
			}
			return jobs.PermanentError{Err: err}
		}
		// Provider unavailable: entries stay pending, the job retries with
		// backoff, and the periodic backfill picks them up again later.
		return err
	}
	for i, entry := range entries {
		if err := s.saveKnowledgeEmbedding(ctx, entry, vectors[i]); err != nil {
			return err
		}
	}
	if len(entries) < knowledgeEmbeddingBatchSize {
		return nil
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return bot.EnqueueKnowledgeEmbeddingBatchTx(ctx, tx, organizationID, time.Now().UTC())
	})
}

func (s *Service) embedDocuments(ctx context.Context, texts []string) ([][]float32, error) {
	if batcher, ok := s.embeddingProvider.(BatchEmbedder); ok {
		return batcher.EmbedBatch(ctx, texts)
	}
	vectors := make([][]float32, len(texts))
	for i, text := range texts {
		vector, err := s.embeddingProvider.Embed(ctx, text)
		if err != nil {
			return nil, err
		}
		if len(vector) == 0 {
			return nil, errors.New("embedding provider returned an empty vector")
		}
		vectors[i] = vector
	}
	return vectors, nil
}

// saveKnowledgeEmbedding stores a vector only if the entry has not changed
// since it was loaded; an edit in the meantime leaves it pending for the next run.
func (s *Service) saveKnowledgeEmbedding(ctx context.Context, entry bot.KnowledgeEntry, vector []float32) error {
	now := time.Now().UTC()
	return s.db.WithContext(ctx).Model(&bot.KnowledgeEntry{}).
		Where("id = ? AND organization_id = ? AND embedding_status = ? AND embedding_content_hash = ?", entry.ID, entry.OrganizationID, bot.KnowledgeEmbeddingStatusPending, entry.EmbeddingContentHash).
		Updates(map[string]any{
			"embedding":              serializeEmbeddingVector(vector),
			"embedding_status":       bot.KnowledgeEmbeddingStatusReady,
			"embedding_model":        firstNonEmpty(s.embeddingOptions.Model, s.embeddingProvider.Model()),
			"embedding_content_hash": bot.KnowledgeEmbeddingHash(entry),
			"embedding_error":        "",
			"embedded_at":            &now,
			"updated_at":             now,
		}).Error
}

// EnqueuePendingKnowledgeEmbeddings is the backfill. It marks active entries
// that have never been embedded with the current model as pending, then queues
// one batch job per organization with pending work. Failed entries are left
// alone until a merchant reindexes them, so a bad entry cannot loop forever.
func (s *Service) EnqueuePendingKnowledgeEmbeddings(ctx context.Context) (int, error) {
	if !s.embeddingOptions.Enabled || s.embeddingProvider == nil {
		return 0, nil
	}
	model := firstNonEmpty(s.embeddingOptions.Model, s.embeddingProvider.Model())
	if err := s.db.WithContext(ctx).Model(&bot.KnowledgeEntry{}).
		Where("status = ? AND (embedding_status = ? OR (embedding_status = ? AND embedding_model <> ?))", "active", bot.KnowledgeEmbeddingStatusDisabled, bot.KnowledgeEmbeddingStatusReady, model).
		Updates(map[string]any{"embedding_status": bot.KnowledgeEmbeddingStatusPending, "embedding_error": ""}).Error; err != nil {
		return 0, err
	}
	var organizationIDs []uuid.UUID
	if err := s.db.WithContext(ctx).Model(&bot.KnowledgeEntry{}).
		Where("status = ? AND embedding_status = ?", "active", bot.KnowledgeEmbeddingStatusPending).
		Distinct("organization_id").
		Pluck("organization_id", &organizationIDs).Error; err != nil {
		return 0, err
	}
	now := time.Now().UTC()
	for _, organizationID := range organizationIDs {
		if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			return bot.EnqueueKnowledgeEmbeddingBatchTx(ctx, tx, organizationID, now)
		}); err != nil {
			return 0, err
		}
	}
	return len(organizationIDs), nil
}

// StartKnowledgeEmbeddingBackfill runs the backfill now and every interval.
func (s *Service) StartKnowledgeEmbeddingBackfill(ctx context.Context, interval time.Duration, log func(msg string, args ...any)) {
	if !s.embeddingOptions.Enabled {
		return
	}
	run := func() {
		organizations, err := s.EnqueuePendingKnowledgeEmbeddings(ctx)
		if err != nil {
			log("knowledge embedding backfill failed", "error", err)
			return
		}
		if organizations > 0 {
			log("knowledge embedding backfill queued", "organizations", organizations)
		}
	}
	go func() {
		run()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				run()
			}
		}
	}()
}

const (
	VectorModeSQL    = "sql"
	VectorModeMemory = "memory"
)

// DetectVectorSearchMode decides between pgvector SQL search and in-memory
// cosine scoring. pgvector is used only when the column really is
// vector(<configured dimensions>); otherwise every SQL query would fail.
func (s *Service) DetectVectorSearchMode(ctx context.Context) (string, string) {
	if s.db.Dialector.Name() != "postgres" {
		s.vectorMode = VectorModeMemory
		return s.vectorMode, "database is not PostgreSQL"
	}
	var columnType string
	err := s.db.WithContext(ctx).Raw(`
		SELECT format_type(a.atttypid, a.atttypmod)
		FROM pg_attribute a
		JOIN pg_class c ON c.oid = a.attrelid
		WHERE c.relname = 'merchant_knowledge_entries' AND a.attname = 'embedding' AND NOT a.attisdropped
		LIMIT 1`).Scan(&columnType).Error
	if err != nil {
		s.vectorMode = VectorModeMemory
		return s.vectorMode, "could not inspect embedding column: " + err.Error()
	}
	want := fmt.Sprintf("vector(%d)", normalizeEmbeddingOptions(s.embeddingOptions).Dimensions)
	if columnType == want {
		s.vectorMode = VectorModeSQL
		return s.vectorMode, "pgvector column " + columnType
	}
	s.vectorMode = VectorModeMemory
	if strings.HasPrefix(columnType, "vector") {
		return s.vectorMode, fmt.Sprintf("embedding column is %s but AI_EMBEDDING_DIMENSIONS expects %s", columnType, want)
	}
	return s.vectorMode, "pgvector is not installed (embedding column is " + firstNonEmpty(columnType, "missing") + ")"
}

func serializeEmbeddingVector(vector []float32) string {
	parts := make([]string, 0, len(vector))
	for _, value := range vector {
		parts = append(parts, strconv.FormatFloat(float64(value), 'f', -1, 32))
	}
	return "[" + strings.Join(parts, ",") + "]"
}

func parseEmbeddingVector(raw string) ([]float32, bool) {
	raw = strings.TrimSpace(raw)
	raw = strings.TrimPrefix(strings.TrimSuffix(raw, "]"), "[")
	if raw == "" {
		return nil, false
	}
	parts := strings.Split(raw, ",")
	vector := make([]float32, 0, len(parts))
	for _, part := range parts {
		value, err := strconv.ParseFloat(strings.TrimSpace(part), 32)
		if err != nil {
			return nil, false
		}
		vector = append(vector, float32(value))
	}
	return vector, len(vector) > 0
}

func cosineSimilarity(a, b []float32) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, normA, normB float64
	for i := range a {
		av := float64(a[i])
		bv := float64(b[i])
		dot += av * bv
		normA += av * av
		normB += bv * bv
	}
	if normA == 0 || normB == 0 {
		return 0
	}
	return dot / (math.Sqrt(normA) * math.Sqrt(normB))
}

func truncateEmbeddingError(err error) string {
	if err == nil {
		return ""
	}
	message := err.Error()
	if len(message) > 500 {
		return message[:500]
	}
	return message
}

func embeddingVectorLiteral(vector []float32) string {
	return serializeEmbeddingVector(vector)
}

func embeddingDebug(reason string) KnowledgeMatchDebug {
	return KnowledgeMatchDebug{Source: "merchant_knowledge_embeddings", Score: 0, Selected: false, SkippedReason: reason}
}

func embeddingMatchField(score float64) string {
	return fmt.Sprintf("vector:%.3f", score)
}
