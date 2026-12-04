package ai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/bot"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/commerce/core"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/jobs"
	"github.com/hidenkeys/zidicommerce/apps/api/internal/runtime"
)

func TestOllamaEmbeddingProviderPrefixesBatchesAndValidates(t *testing.T) {
	var calls int32
	var lastInputs []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&calls, 1)
		if r.URL.Path != "/api/embed" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		var req ollamaEmbedRequest
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &req)
		lastInputs = req.Input
		if n == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":"model loading"}`))
			return
		}
		vectors := make([][]float32, len(req.Input))
		for i := range vectors {
			vectors[i] = []float32{1, 0, 0}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"embeddings": vectors})
	}))
	defer server.Close()

	provider := NewOllamaEmbeddingProvider(server.URL+"/", "nomic-embed-text", 3)
	vector, err := provider.EmbedQuery(context.Background(), "delivery fee?")
	if err != nil {
		t.Fatalf("expected a retry after 503 to succeed: %v", err)
	}
	if len(vector) != 3 || lastInputs[0] != "search_query: delivery fee?" {
		t.Fatalf("expected query prefix, got %v %q", vector, lastInputs)
	}
	vectors, err := provider.EmbedBatch(context.Background(), []string{"a", "b"})
	if err != nil || len(vectors) != 2 || lastInputs[1] != "search_document: b" {
		t.Fatalf("expected batched document embeddings, got %v %v %q", vectors, err, lastInputs)
	}

	wrongDims := NewOllamaEmbeddingProvider(server.URL, "nomic-embed-text", 768)
	if _, err := wrongDims.Embed(context.Background(), "x"); err == nil {
		t.Fatal("expected a dimension mismatch error")
	} else if _, ok := err.(ErrEmbeddingDimensionMismatch); !ok {
		t.Fatalf("expected ErrEmbeddingDimensionMismatch, got %T %v", err, err)
	}
}

func withJobsTable(t *testing.T, f aiRegressionFixture) {
	t.Helper()
	if err := f.db.AutoMigrate(&jobs.Job{}); err != nil {
		t.Fatal(err)
	}
}

func seedPendingKnowledge(t *testing.T, f aiRegressionFixture, orgID uuid.UUID, count int) {
	t.Helper()
	now := time.Now().UTC()
	for i := 0; i < count; i++ {
		entry := bot.KnowledgeEntry{
			ID: uuid.New(), OrganizationID: orgID, Kind: bot.KnowledgeKindPolicy, Category: "policy",
			Title: "Policy " + uuid.NewString()[:8], Answer: "Answer text " + uuid.NewString()[:8], Keywords: "[]",
			SourceType: bot.KnowledgeSourceDocumentChunk, Status: core.StatusActive, Metadata: "{}",
			EmbeddingStatus: bot.KnowledgeEmbeddingStatusPending, CreatedAt: now, UpdatedAt: now.Add(time.Duration(i) * time.Millisecond),
		}
		entry.EmbeddingContentHash = bot.KnowledgeEmbeddingHash(entry)
		if err := f.db.Create(&entry).Error; err != nil {
			t.Fatal(err)
		}
	}
}

func countKnowledgeByEmbeddingStatus(t *testing.T, f aiRegressionFixture, orgID uuid.UUID, status string) int64 {
	t.Helper()
	var count int64
	if err := f.db.Model(&bot.KnowledgeEntry{}).Where("organization_id = ? AND embedding_status = ?", orgID, status).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	return count
}

func TestKnowledgeEmbeddingBatchJobEmbedsInBatchesAndRequeues(t *testing.T) {
	f := newAIRegressionFixture(t, &staticRegressionProvider{})
	withJobsTable(t, f)
	provider := &mockEmbeddingProvider{vector: []float32{1, 0, 0}, model: "mock-v1"}
	f.service.ConfigureEmbeddings(provider, EmbeddingOptions{Enabled: true, Model: "mock-v1", Dimensions: 3})
	seedPendingKnowledge(t, f, f.orgA.orgID, knowledgeEmbeddingBatchSize+8)
	seedPendingKnowledge(t, f, f.orgB.orgID, 2)

	job := jobs.Job{ID: uuid.New(), OrganizationID: &f.orgA.orgID, JobType: jobs.JobTypeKnowledgeEmbeddingBatch, Payload: `{}`}
	if err := f.service.ProcessKnowledgeEmbeddingBatchJob(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	if ready := countKnowledgeByEmbeddingStatus(t, f, f.orgA.orgID, bot.KnowledgeEmbeddingStatusReady); ready != knowledgeEmbeddingBatchSize {
		t.Fatalf("expected one batch of %d to be embedded, got %d", knowledgeEmbeddingBatchSize, ready)
	}
	var queued int64
	f.db.Model(&jobs.Job{}).Where("job_type = ? AND correlation_id = ? AND status = ?", jobs.JobTypeKnowledgeEmbeddingBatch, f.orgA.orgID.String(), jobs.StatusQueued).Count(&queued)
	if queued != 1 {
		t.Fatalf("expected the job to re-enqueue itself for the remaining entries, got %d", queued)
	}
	if err := f.service.ProcessKnowledgeEmbeddingBatchJob(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	if pending := countKnowledgeByEmbeddingStatus(t, f, f.orgA.orgID, bot.KnowledgeEmbeddingStatusPending); pending != 0 {
		t.Fatalf("expected all of org A embedded, %d pending", pending)
	}
	if pending := countKnowledgeByEmbeddingStatus(t, f, f.orgB.orgID, bot.KnowledgeEmbeddingStatusPending); pending != 2 {
		t.Fatalf("expected org B untouched, %d pending", pending)
	}
}

func TestKnowledgeEmbeddingBatchJobKeepsEntriesPendingWhenProviderIsDown(t *testing.T) {
	f := newAIRegressionFixture(t, &staticRegressionProvider{})
	withJobsTable(t, f)
	f.service.ConfigureEmbeddings(&mockEmbeddingProvider{err: context.DeadlineExceeded}, EmbeddingOptions{Enabled: true, Dimensions: 3})
	seedPendingKnowledge(t, f, f.orgA.orgID, 3)
	job := jobs.Job{ID: uuid.New(), OrganizationID: &f.orgA.orgID, JobType: jobs.JobTypeKnowledgeEmbeddingBatch, Payload: `{}`}
	if err := f.service.ProcessKnowledgeEmbeddingBatchJob(context.Background(), job); err == nil {
		t.Fatal("expected a retryable error")
	}
	if pending := countKnowledgeByEmbeddingStatus(t, f, f.orgA.orgID, bot.KnowledgeEmbeddingStatusPending); pending != 3 {
		t.Fatalf("expected entries to stay pending for the retry, got %d", pending)
	}

	f.service.ConfigureEmbeddings(&mockEmbeddingProvider{vector: []float32{1, 0}}, EmbeddingOptions{Enabled: true, Dimensions: 3})
	f.service.embeddingProvider = dimensionCheckingProvider{inner: &mockEmbeddingProvider{vector: []float32{1, 0}}, want: 3}
	err := f.service.ProcessKnowledgeEmbeddingBatchJob(context.Background(), job)
	if _, ok := err.(jobs.PermanentError); !ok {
		t.Fatalf("expected a permanent error for a dimension mismatch, got %T %v", err, err)
	}
	if failed := countKnowledgeByEmbeddingStatus(t, f, f.orgA.orgID, bot.KnowledgeEmbeddingStatusFailed); failed != 3 {
		t.Fatalf("expected the batch to be marked failed, got %d", failed)
	}
}

type dimensionCheckingProvider struct {
	inner EmbeddingProvider
	want  int
}

func (p dimensionCheckingProvider) Name() string  { return p.inner.Name() }
func (p dimensionCheckingProvider) Model() string { return p.inner.Model() }
func (p dimensionCheckingProvider) Embed(ctx context.Context, input string) ([]float32, error) {
	vector, err := p.inner.Embed(ctx, input)
	if err == nil && len(vector) != p.want {
		return nil, ErrEmbeddingDimensionMismatch{Got: len(vector), Want: p.want}
	}
	return vector, err
}

func TestKnowledgeEmbeddingBatchSkipsEntriesEditedMidRun(t *testing.T) {
	f := newAIRegressionFixture(t, &staticRegressionProvider{})
	withJobsTable(t, f)
	f.service.ConfigureEmbeddings(&mockEmbeddingProvider{vector: []float32{1, 0, 0}}, EmbeddingOptions{Enabled: true, Dimensions: 3})
	seedPendingKnowledge(t, f, f.orgA.orgID, 1)
	var entry bot.KnowledgeEntry
	f.db.Where("organization_id = ?", f.orgA.orgID).First(&entry)
	// The entry changes after it was loaded: the stale vector must not be saved.
	edited := entry
	edited.EmbeddingContentHash = "edited-hash"
	f.db.Model(&bot.KnowledgeEntry{}).Where("id = ?", entry.ID).Update("embedding_content_hash", "edited-hash")
	if err := f.service.saveKnowledgeEmbedding(context.Background(), entry, []float32{1, 0, 0}); err != nil {
		t.Fatal(err)
	}
	if ready := countKnowledgeByEmbeddingStatus(t, f, f.orgA.orgID, bot.KnowledgeEmbeddingStatusReady); ready != 0 {
		t.Fatal("expected an entry edited mid-run to stay pending")
	}
	_ = edited
}

func TestEnqueuePendingKnowledgeEmbeddingsBackfill(t *testing.T) {
	f := newAIRegressionFixture(t, &staticRegressionProvider{})
	withJobsTable(t, f)
	f.service.ConfigureEmbeddings(&mockEmbeddingProvider{vector: []float32{1, 0, 0}, model: "nomic-embed-text"}, EmbeddingOptions{Enabled: true, Model: "nomic-embed-text", Dimensions: 3})
	disabledID := seedMerchantKnowledgeWithStatus(t, f, f.orgA, bot.KnowledgeKindPolicy, "policy", "Old", "", "Created while embeddings were off.", nil, core.StatusActive)
	f.db.Model(&bot.KnowledgeEntry{}).Where("id = ?", disabledID).Update("embedding_status", bot.KnowledgeEmbeddingStatusDisabled)
	staleModelID := seedMerchantKnowledgeWithStatus(t, f, f.orgB, bot.KnowledgeKindPolicy, "policy", "Hashed", "", "Embedded by the placeholder model.", nil, core.StatusActive)
	f.db.Model(&bot.KnowledgeEntry{}).Where("id = ?", staleModelID).Updates(map[string]any{"embedding_status": bot.KnowledgeEmbeddingStatusReady, "embedding_model": "local_hash"})
	failedID := seedMerchantKnowledgeWithStatus(t, f, f.orgA, bot.KnowledgeKindPolicy, "policy", "Broken", "", "Failed before.", nil, core.StatusActive)
	f.db.Model(&bot.KnowledgeEntry{}).Where("id = ?", failedID).Update("embedding_status", bot.KnowledgeEmbeddingStatusFailed)

	organizations, err := f.service.EnqueuePendingKnowledgeEmbeddings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if organizations != 2 {
		t.Fatalf("expected batch jobs for both organizations, got %d", organizations)
	}
	var entry bot.KnowledgeEntry
	f.db.First(&entry, "id = ?", failedID)
	if entry.EmbeddingStatus != bot.KnowledgeEmbeddingStatusFailed {
		t.Fatalf("failed entries wait for a reindex, got %s", entry.EmbeddingStatus)
	}
	var stale bot.KnowledgeEntry
	f.db.First(&stale, "id = ?", staleModelID)
	if stale.EmbeddingStatus != bot.KnowledgeEmbeddingStatusPending {
		t.Fatalf("entries embedded by another model must be re-embedded, got %s", stale.EmbeddingStatus)
	}
	// Running again while jobs wait adds nothing.
	if _, err := f.service.EnqueuePendingKnowledgeEmbeddings(context.Background()); err != nil {
		t.Fatal(err)
	}
	var jobsCount int64
	f.db.Model(&jobs.Job{}).Where("job_type = ?", jobs.JobTypeKnowledgeEmbeddingBatch).Count(&jobsCount)
	if jobsCount != 2 {
		t.Fatalf("expected one waiting job per organization, got %d", jobsCount)
	}
}

// keywordEmbeddingProvider maps text to a vector by keyword, so tests can
// model "semantic" matches that share no words with the stored text.
type keywordEmbeddingProvider struct {
	vectors  map[string][]float32
	fallback []float32
}

func (p keywordEmbeddingProvider) Name() string  { return "keyword" }
func (p keywordEmbeddingProvider) Model() string { return "keyword" }
func (p keywordEmbeddingProvider) Embed(_ context.Context, input string) ([]float32, error) {
	lower := strings.ToLower(input)
	for keyword, vector := range p.vectors {
		if strings.Contains(lower, keyword) {
			return vector, nil
		}
	}
	return p.fallback, nil
}

func seedDocumentChunkEntry(t *testing.T, f aiRegressionFixture, orgID, sourceID uuid.UUID, kind, title, answer string, vector []float32) uuid.UUID {
	t.Helper()
	now := time.Now().UTC()
	metadata, _ := json.Marshal(map[string]any{"document_source_id": sourceID.String()})
	entry := bot.KnowledgeEntry{
		ID: uuid.New(), OrganizationID: orgID, Kind: kind, Category: kind, Title: title, Answer: answer, Keywords: "[]",
		SourceType: bot.KnowledgeSourceDocumentChunk, Status: core.StatusActive, Metadata: string(metadata), CreatedAt: now, UpdatedAt: now,
	}
	if err := f.db.Create(&entry).Error; err != nil {
		t.Fatal(err)
	}
	setKnowledgeEmbeddingForD4(t, f, orgID, entry.ID, vector)
	return entry.ID
}

func documentTestService(f aiRegressionFixture) {
	f.service.ConfigureEmbeddings(keywordEmbeddingProvider{
		vectors:  map[string][]float32{"dog": {1, 0, 0}, "pet": {1, 0, 0}, "corkage": {0, 1, 0}, "own wine": {0, 1, 0}},
		fallback: []float32{0, 0, 1},
	}, EmbeddingOptions{Enabled: true, VectorSearchEnabled: true, Dimensions: 3, VectorSearchThreshold: 0.6})
}

func TestDocumentKnowledgeAnswersGeneralQuestionsThroughTheModel(t *testing.T) {
	chat := &staticRegressionProvider{response: "Yes, well-behaved pets are welcome on our patio."}
	f := newAIRegressionFixture(t, chat)
	documentTestService(f)
	sourceID := uuid.New()
	chunk := "Pets: well-behaved pets are welcome on the patio but not inside the dining room. " + strings.Repeat("Further house rules follow in this section. ", 20)
	seedDocumentChunkEntry(t, f, f.orgA.orgID, sourceID, bot.KnowledgeKindPolicy, "House rules", chunk, []float32{1, 0, 0})
	seedDocumentChunkEntry(t, f, f.orgB.orgID, uuid.New(), bot.KnowledgeKindPolicy, "Other tenant", "Other tenant pets policy must never appear.", []float32{1, 0, 0})

	question := "Can I come with my dog?"
	if plan := planRetrieval(normalizeAIText(question), AIConversationState{}, SecurityDecision{}); plan.Intent != IntentGeneral || plan.FAQ {
		t.Fatalf("test question should be outside the built-in vocabulary, got %+v", plan)
	}
	sessionID := f.startSession(t, f.orgA)
	response := f.send(t, f.orgA, sessionID, question)
	if response.Message.Body != chat.response {
		t.Fatalf("expected the model's short answer, not a pasted excerpt; got %q", response.Message.Body)
	}
	if len(chat.requests) == 0 {
		t.Fatal("expected the model to be called for a document answer")
	}
	prompt := chat.requests[len(chat.requests)-1].Messages[1].Content
	if !strings.Contains(prompt, "Merchant document excerpt (House rules)") || strings.Count(prompt, "well-behaved pets") != 1 {
		t.Fatalf("expected the excerpt once in the prompt, got:\n%s", prompt)
	}
	if strings.Contains(prompt, "Other tenant") {
		t.Fatal("another tenant's document leaked into the prompt")
	}
}

func TestDocumentLookupMissLeavesConversationUnchanged(t *testing.T) {
	f := newAIRegressionFixture(t, &staticRegressionProvider{})
	documentTestService(f)
	seedDocumentChunkEntry(t, f, f.orgA.orgID, uuid.New(), bot.KnowledgeKindPolicy, "House rules", "Pets are welcome on the patio.", []float32{1, 0, 0})
	engine := newRetrievalEngineWithKnowledge(f.db, core.NewService(f.db, core.SafeTestProvider{}), f.service.knowledgeRetriever())
	if !engine.documentSearch {
		t.Fatal("expected document search when vector search is enabled")
	}
	session := runtime.ConversationSession{OrganizationID: f.orgA.orgID}
	grounding, _, err := engine.BuildGrounding(context.Background(), session, "Good evening, how are you?", AIConversationState{}, SecurityDecision{})
	if err != nil {
		t.Fatal(err)
	}
	if len(grounding.FAQs) != 0 || len(grounding.Unknowns) != 0 {
		t.Fatalf("a document miss must add nothing, got faqs=%+v unknowns=%+v", grounding.FAQs, grounding.Unknowns)
	}
}

func TestSameDocumentChunksNeverConflict(t *testing.T) {
	sourceID := uuid.New()
	metadata := `{"document_source_id":"` + sourceID.String() + `"}`
	first := bot.KnowledgeEntry{ID: uuid.New(), Kind: bot.KnowledgeKindDelivery, Category: "delivery", Title: "Delivery", Answer: "Lagos delivery costs NGN 2000 and takes 1 day.", SourceType: bot.KnowledgeSourceDocumentChunk, Status: core.StatusActive, Metadata: metadata, Keywords: "[]"}
	second := bot.KnowledgeEntry{ID: uuid.New(), Kind: bot.KnowledgeKindDelivery, Category: "delivery", Title: "Delivery", Answer: "Abuja delivery costs NGN 3500 and takes 3 days.", SourceType: bot.KnowledgeSourceDocumentChunk, Status: core.StatusActive, Metadata: metadata, Keywords: "[]"}
	scores := map[uuid.UUID]vectorKnowledgeMatch{first.ID: {Score: 0.95}, second.ID: {Score: 0.93}}
	req := KnowledgeRequest{MaxResults: 5}
	result := rankStructuredKnowledgeWithVector(req, []string{"how much is delivery"}, []bot.KnowledgeEntry{first, second}, nil, scores, nil)
	if len(result.Conflicts) != 0 || len(result.Matches) != 2 {
		t.Fatalf("expected both chunks of one document to be grounded, got %+v", result)
	}

	// The same two answers as separate manual entries still conflict.
	first.SourceType, second.SourceType = "manual", "manual"
	first.Metadata, second.Metadata = "{}", "{}"
	result = rankStructuredKnowledgeWithVector(req, []string{"how much is delivery"}, []bot.KnowledgeEntry{first, second}, nil, scores, nil)
	if len(result.Conflicts) == 0 {
		t.Fatalf("expected manual entries with different numbers to conflict, got %+v", result)
	}
}

func TestValidatorAndFallbackHandleDocumentKnowledge(t *testing.T) {
	long := "Corkage policy. " + strings.Repeat("Guests may bring their own wine on weekdays for a corkage fee of NGN 5,000 per bottle. ", 12)
	grounding := GroundingContext{
		Intent:    IntentFAQ,
		Requested: RequestedFacts{RawText: "Can I bring my own wine?", NeedsFAQ: true},
		FAQs: []GroundedFAQ{
			{ID: uuid.New(), Question: "Corkage", Answer: long, SourceType: bot.KnowledgeSourceDocumentChunk, Score: 0.9},
			{ID: uuid.New(), Question: "Dress code", Answer: "Smart casual dress code applies on Friday evenings for all guests.", SourceType: bot.KnowledgeSourceDocumentChunk, Score: 0.7},
		},
	}
	if canAnswerDeterministically(grounding) {
		t.Fatal("document knowledge must go to the model, not be pasted")
	}
	answer := "Yes, you can bring your own wine on weekdays; corkage is ₦5,000 per bottle."
	if result := validateCustomerResponse(answer, grounding); !result.Valid {
		t.Fatalf("expected an answer drawing on one excerpt with its documented price to be valid, got %v", result.Reasons)
	}
	if result := validateCustomerResponse("Corkage is ₦7,500 per bottle on weekdays for your own wine.", grounding); result.Valid {
		t.Fatal("expected an amount that is not in the merchant's knowledge to be rejected")
	}
	fallback := deterministicFallback(grounding)
	if n := len([]rune(fallback)); n > documentExcerptMaxRunes+1 || strings.Contains(fallback, "Dress code") {
		t.Fatalf("expected one short excerpt as the fallback, got %d runes: %q", n, fallback)
	}
}

func TestDetectVectorSearchModeUsesMemoryOutsidePostgres(t *testing.T) {
	f := newAIRegressionFixture(t, &staticRegressionProvider{})
	mode, reason := f.service.DetectVectorSearchMode(context.Background())
	if mode != VectorModeMemory || reason == "" {
		t.Fatalf("expected memory mode on SQLite, got %q (%s)", mode, reason)
	}
}

func TestPricedPolicyQuestionIsNotVetoedByProductLookup(t *testing.T) {
	f := newAIRegressionFixture(t, &staticRegressionProvider{})
	documentTestService(f)
	// Only the document answers delivery here.
	if err := f.db.Model(&bot.FAQ{}).Where("organization_id = ?", f.orgA.orgID).Update("status", "archived").Error; err != nil {
		t.Fatal(err)
	}
	if err := f.db.Model(&bot.KnowledgeEntry{}).Where("organization_id = ?", f.orgA.orgID).Update("status", "archived").Error; err != nil {
		t.Fatal(err)
	}
	seedDocumentChunkEntry(t, f, f.orgA.orgID, uuid.New(), bot.KnowledgeKindDelivery, "Delivery", "Mainland delivery costs ₦2,500 and Island delivery costs ₦4,000.", []float32{1, 0, 0})
	engine := newRetrievalEngineWithKnowledge(f.db, core.NewService(f.db, core.SafeTestProvider{}), f.service.knowledgeRetriever())
	session := runtime.ConversationSession{OrganizationID: f.orgA.orgID}
	grounding, _, err := engine.BuildGrounding(context.Background(), session, "how much is delivery to the island?", AIConversationState{}, SecurityDecision{})
	if err != nil {
		t.Fatal(err)
	}
	if len(grounding.FAQs) == 0 || hasUnknownKind(grounding, "product") {
		t.Fatalf("expected the delivery excerpt without a product unknown, got faqs=%+v unknowns=%+v", grounding.FAQs, grounding.Unknowns)
	}
	if result := validateCustomerResponse("Island delivery costs ₦4,000.", grounding); !result.Valid {
		t.Fatalf("expected a grounded delivery price to pass, got %v (faqs=%+v)", result.Reasons, grounding.FAQs)
	}
	if result := validateCustomerResponse("Island delivery costs ₦9,000.", grounding); result.Valid {
		t.Fatal("an invented delivery price must still fail validation")
	}
}

func TestDocumentsAnswerCatalogueQuestionsOnlyWhenTheCatalogueHasNothing(t *testing.T) {
	f := newAIRegressionFixture(t, &staticRegressionProvider{})
	documentTestService(f)
	seedDocumentChunkEntry(t, f, f.orgA.orgID, uuid.New(), bot.KnowledgeKindPolicy, "Pets", "Dog treats are sold at the counter for 500 naira.", []float32{1, 0, 0})
	engine := newRetrievalEngineWithKnowledge(f.db, core.NewService(f.db, core.SafeTestProvider{}), f.service.knowledgeRetriever())
	session := runtime.ConversationSession{OrganizationID: f.orgA.orgID}

	miss := "Do you sell dog treats?"
	if plan := planRetrieval(normalizeAIText(miss), AIConversationState{}, SecurityDecision{}); plan.Intent != IntentCommerce || plan.FAQ {
		t.Fatalf("test question should route to the catalogue, got %+v", plan)
	}
	grounding, _, err := engine.BuildGrounding(context.Background(), session, miss, AIConversationState{}, SecurityDecision{})
	if err != nil {
		t.Fatal(err)
	}
	if len(grounding.FAQs) != 1 || grounding.FAQs[0].Question != "Pets" || hasUnknownKind(grounding, "product") {
		t.Fatalf("expected the document to answer a catalogue miss, got faqs=%+v unknowns=%+v", grounding.FAQs, grounding.Unknowns)
	}

	hit := "Do you sell Urban Runner Sneakers for dog walking?"
	grounding, _, err = engine.BuildGrounding(context.Background(), session, hit, AIConversationState{}, SecurityDecision{})
	if err != nil {
		t.Fatal(err)
	}
	if len(grounding.Products) == 0 {
		t.Fatalf("expected the catalogue product, got %+v", grounding)
	}
	for _, faq := range grounding.FAQs {
		if faq.SourceType == bot.KnowledgeSourceDocumentChunk {
			t.Fatalf("documents must not be mixed into a catalogue answer, got %+v", grounding.FAQs)
		}
	}
}

func TestDocumentAnswersMayOnlyUseGroundedNumbers(t *testing.T) {
	grounding := GroundingContext{
		Requested: RequestedFacts{RawText: "can I get an eggless cake for 2 people?"},
		FAQs:      []GroundedFAQ{{Question: "Custom cakes", Answer: "Custom cakes need at least 72 hours notice and a 50% deposit. Delivery costs ₦4,000.00.", SourceType: bot.KnowledgeSourceDocumentChunk}},
	}
	for _, answer := range []string{
		"Custom cakes need 72 hours notice and a 50% deposit.",
		"Yes, for 2 people. Delivery is ₦4,000.",
	} {
		if hasReason(validateCustomerResponse(answer, grounding), "unsupported_number") {
			t.Fatalf("expected %q to pass the number check", answer)
		}
	}
	for _, answer := range []string{
		"Custom cakes need 24 hours notice and full payment.",
		"Please give at least one week of notice.",
	} {
		if !hasReason(validateCustomerResponse(answer, grounding), "unsupported_number") {
			t.Fatalf("an invented period must fail validation: %q", answer)
		}
	}
	wedding := GroundingContext{FAQs: []GroundedFAQ{{Question: "Custom cakes", Answer: "Wedding cakes need two weeks notice.", SourceType: bot.KnowledgeSourceDocumentChunk}}}
	if hasReason(validateCustomerResponse("Wedding cakes need 2 weeks notice.", wedding), "unsupported_number") {
		t.Fatal("a period restated in digits must pass")
	}
}

func hasReason(result ValidationResult, reason string) bool {
	for _, r := range result.Reasons {
		if r == reason {
			return true
		}
	}
	return false
}

func TestSectionsOfDifferentDocumentsConflictOnlyOnTheSameTopic(t *testing.T) {
	chunk := func(title, answer string) bot.KnowledgeEntry {
		return bot.KnowledgeEntry{ID: uuid.New(), Kind: bot.KnowledgeKindPolicy, Category: "policy", Title: title, Answer: answer, SourceType: bot.KnowledgeSourceDocumentChunk, Status: core.StatusActive, Metadata: `{"document_source_id":"` + uuid.NewString() + `"}`, Keywords: "[]"}
	}
	loyalty := chunk("Loyalty", "Every 10th cake is free and points expire after 6 months.")
	payment := chunk("Payment", "We accept bank transfer, card payments and USSD.")
	req := KnowledgeRequest{MaxResults: 5}
	scores := map[uuid.UUID]vectorKnowledgeMatch{loyalty.ID: {Score: 0.9}, payment.ID: {Score: 0.85}}
	if result := rankStructuredKnowledgeWithVector(req, []string{"do you have a loyalty card"}, []bot.KnowledgeEntry{loyalty, payment}, nil, scores, nil); len(result.Conflicts) != 0 {
		t.Fatalf("different topics in different documents must not conflict, got %+v", result.Conflicts)
	}

	oldPrices := chunk("Delivery", "Island delivery costs NGN 3000.")
	newPrices := chunk("Delivery", "Island delivery costs NGN 4000.")
	scores = map[uuid.UUID]vectorKnowledgeMatch{oldPrices.ID: {Score: 0.95}, newPrices.ID: {Score: 0.94}}
	if result := rankStructuredKnowledgeWithVector(req, []string{"how much is island delivery"}, []bot.KnowledgeEntry{oldPrices, newPrices}, nil, scores, nil); len(result.Conflicts) == 0 {
		t.Fatal("two documents with different delivery sections must still conflict")
	}
}

func TestCatalogueMissesAreDroppedOnlyWhenKnowledgeCoversThePlace(t *testing.T) {
	doc := GroundedFAQ{Question: "Delivery", Answer: "We deliver within Lagos Mainland and Lagos Island.", SourceType: bot.KnowledgeSourceDocumentChunk}
	misses := []UnknownFact{{Kind: "product"}, {Kind: "inventory"}, {Kind: "location"}}

	lagos := GroundingContext{Requested: RequestedFacts{RawText: "do you deliver to lagos island?"}, FAQs: []GroundedFAQ{doc}, Unknowns: append([]UnknownFact{}, misses...)}
	dropCatalogueMisses(&lagos)
	if len(lagos.Unknowns) != 0 {
		t.Fatalf("expected all catalogue misses dropped, got %+v", lagos.Unknowns)
	}

	abuja := GroundingContext{Requested: RequestedFacts{RawText: "do you deliver to abuja?"}, FAQs: []GroundedFAQ{doc}, Unknowns: append([]UnknownFact{}, misses...)}
	dropCatalogueMisses(&abuja)
	if !hasUnknownKind(abuja, "location") || hasUnknownKind(abuja, "product") {
		t.Fatalf("a place the document does not mention must stay unknown, got %+v", abuja.Unknowns)
	}

	withProducts := GroundingContext{Products: []GroundedProduct{{Name: "Cake"}}, FAQs: []GroundedFAQ{doc}, Unknowns: append([]UnknownFact{}, misses...)}
	dropCatalogueMisses(&withProducts)
	if len(withProducts.Unknowns) != len(misses) {
		t.Fatal("misses must be kept when the catalogue found something")
	}
}
