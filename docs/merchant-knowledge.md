# Merchant Knowledge/RAG Foundation

Phase D adds structured, tenant-scoped merchant knowledge to the existing Zidi AI grounding path. Phase D4 adds an optional pgvector-ready embedding foundation. Phase D5 lets merchants upload documents (PDF, Word, text, Markdown) that are chunked, embedded with a self-hosted Ollama model and used by the assistant straight away. External URL crawling and stored original files are still out of scope.

## Architecture

The AI layer keeps commerce facts and merchant knowledge separate.

Commerce facts come from the commerce database tables and remain the source of truth for:

- products
- variants
- prices
- inventory
- stores
- orders

Merchant knowledge comes from tenant-scoped knowledge rows and is used for:

- policies
- FAQs
- business information
- delivery and shipping details
- returns and refunds
- warranty details
- location explanations
- payment information

The retrieval flow is:

```text
Customer message
  -> retrieval plan
  -> commerce retrieval when product/store/inventory/order facts are needed
  -> merchant knowledge retrieval when policy/FAQ/business info is needed
  -> GroundingContext
  -> deterministic fallback or grounded provider response
  -> deterministic validation
```

## Storage

Structured knowledge is stored in `merchant_knowledge_entries`.

Important columns:

- `organization_id`: tenant boundary. Retrieval always filters by this value.
- `kind`: one of `faq`, `policy`, `business_info`, `delivery`, `returns`, `warranty`, `location`, `payment_info`.
- `category`: a more specific category such as `delivery`, `returns`, `warranty`, or `opening_hours`.
- `title`: merchant-facing label.
- `question`: optional customer-facing question shape.
- `answer`: the authoritative answer the AI may use.
- `keywords`: JSON array used by lexical retrieval.
- `status`: only `active` rows are used by AI retrieval.
- `source_type`: currently `manual`; later phases can add document-derived sources.
- document-derived knowledge uses `source_type = document_chunk`.

Existing `bot_faqs` rows are still supported. The Phase D retriever reads both `merchant_knowledge_entries` and legacy `bot_faqs` so Phase C behavior remains compatible.

## Document Ingestion Lifecycle

Phase D3 introduces two tenant-scoped tables:

- `merchant_document_sources`: one pasted/manual source document per merchant.
- `merchant_document_chunks`: deterministic extracted chunks from that source.

The lifecycle is:

```text
Merchant pastes/manual-enters document text
  -> source row is created
  -> deterministic heading/paragraph chunking
  -> chunks are marked review_required
  -> merchant edits/reviews chunks
  -> approved chunk creates or updates merchant_knowledge_entries
  -> AI continues to retrieve only active structured knowledge
```

Unapproved chunks are never used by AI grounding. Draft, review-required, and archived document chunks remain review material only. The AI sees document-derived content only after a permitted user approves a chunk into an active `merchant_knowledge_entries` row.

Document ingestion intentionally avoids semantic document search, summarization jobs, and external crawlers. Pasted/manual text is chunked by headings and paragraphs with a maximum chunk size so humans can review each fact before activation.

Document source statuses:

- `draft`
- `processing`
- `extracted`
- `review_required`
- `active`
- `archived`
- `failed`

Document chunk statuses:

- `draft`
- `review_required`
- `approved`
- `archived`

Approving a chunk copies the chunk text into a structured knowledge entry. The approval form should choose the most specific `kind`, `category`, customer-facing `question`, and keywords. After approval, all existing structured retrieval/ranking rules apply.

## Document Upload And Auto-Use (Phase D5)

Merchants add documents on **Business knowledge → Documents**, either by uploading a file or by pasting text. Every new document is used by the assistant straight away; there is no per-chunk approval step. Merchants correct the assistant by editing or archiving a section.

```text
Merchant uploads a file (or pastes text)
  -> text is extracted (PDF, .docx, .txt, .md; up to 10 MB)
  -> heading/paragraph chunking, about 150 characters of overlap within a section
  -> each chunk is approved and linked to an active merchant_knowledge_entries row
     (source_type = document_chunk) in the same transaction
  -> one knowledge.embedding.batch job is queued for the organization
  -> the job embeds up to 32 pending entries per run and re-queues itself
  -> the Documents list shows "Indexing x/y", then "Ready"
```

Upload API: `POST /v1/document-sources/upload` (multipart: `file`, optional `title`, `source_label`). Errors:

| Status | Meaning |
|---|---|
| 400 | Unsupported file type |
| 409 | The same file (SHA-256) is already an active document in this workspace |
| 413 | Larger than 10 MB |
| 422 | No readable text (for example a scanned PDF), unreadable file, or more than 500 chunks |

Extraction rules:

- PDF: text layer only, read with a 20-second limit and panic recovery. Scanned PDFs return 422; OCR is not supported.
- Word: `word/document.xml` only, capped at 25 MB uncompressed. Heading and Title styles become `#` headings; each table row becomes one `cell | cell` line.
- Text and Markdown: UTF-8 only; a byte-order mark is removed.
- The original file is not stored. Only the extracted text, filename, type and hash are kept; replace a document by archiving it and uploading the new version.

Sources created this way carry `metadata.auto_approved = true`. For them:

- Editing a section updates its knowledge entry in the same transaction and queues it for re-embedding. Lexical matching uses the new text on the next turn.
- Archiving a section archives its knowledge entry.
- Archiving the document archives every linked knowledge entry; the assistant stops using it on the next turn.
- Replacing the raw text archives the old entries and creates new ones.
- `POST /v1/document-sources/{id}/reindex` re-queues embedding for the document, for example after a failed run.

Sources created before Phase D5 keep the manual review flow described below.

## Document-To-Knowledge Traceability

Phase D3.5 makes approved document knowledge traceable without changing the AI retrieval architecture.

Every knowledge entry created from an approved document chunk uses:

- `source_type = document_chunk`
- `merchant_document_chunks.knowledge_entry_id` as the relational link
- `merchant_knowledge_entries.metadata` for human-readable trace metadata

Trace metadata includes:

- source document ID
- source chunk ID
- source title
- source label
- chunk title and index
- approval timestamp
- approving user ID

Approving the same chunk again updates the existing linked knowledge entry instead of creating duplicate active knowledge. This keeps the chunk-to-knowledge relationship stable while allowing a reviewer to correct the type, category, question, keywords, or chunk text.

## Structured Retrieval And Ranking

Phase D2 uses deterministic lexical ranking. Phase D4 keeps lexical ranking as the default and primary path. Vector search is optional and disabled unless explicitly configured.

Retrieval still starts from PostgreSQL and always filters by:

- `organization_id`
- `status = active`

Draft and archived entries are never used by AI grounding.

For every customer policy/FAQ/business-info question, the retriever:

1. Normalizes the query.
2. Infers the likely knowledge category.
3. Scores active structured knowledge and active legacy FAQs.
4. Selects the highest ranked relevant entries.
5. Reports debug metadata for tests and development.

The score considers:

- exact title/question match
- title/question phrase match
- keyword match
- category/type route match
- answer/content term match
- updated time as a tie-breaker only

Category routing gives preference to entries that match the customer's intent:

| Customer asks about | Preferred knowledge |
|---|---|
| delivery, shipping, riders | `delivery` |
| returns, refunds, exchanges | `returns`, then `policy` |
| warranty or guarantee | `warranty` |
| opening hours, branches, locations | `location`, `business_info` |
| card, transfer, cash, POS | `payment_info` |

Generic wording is capped when the category is wrong. For example, "What is your warranty policy?" must not match "What is your return policy?" just because both questions contain "what is your policy".

## Embeddings And Vector Search

Embedding fields on `merchant_knowledge_entries`:

- `embedding`: the vector (pgvector `vector(768)`, or text when pgvector is unavailable).
- `embedding_status`: `disabled`, `pending`, `ready`, or `failed`.
- `embedding_model`: model used to generate the vector.
- `embedding_content_hash`: hash of the exact text that was embedded.
- `embedding_error`: last isolated embedding error, if generation failed.
- `embedded_at`: timestamp for the ready embedding.

Configuration:

```bash
AI_EMBEDDINGS_ENABLED=true
AI_VECTOR_SEARCH_ENABLED=true
AI_EMBEDDING_PROVIDER=ollama          # disabled | ollama | local_hash
AI_EMBEDDING_MODEL=nomic-embed-text
AI_EMBEDDING_DIMENSIONS=768
AI_EMBEDDING_BASE_URL=http://127.0.0.1:11434   # defaults to OLLAMA_BASE_URL
AI_VECTOR_SEARCH_THRESHOLD=0.55       # raw cosine similarity
```

- `ollama` calls `POST {base}/api/embed` in batches. For `nomic-embed-*` models, documents are prefixed with `search_document: ` and customer questions with `search_query: `, as the model requires. Inputs are capped at 6,000 characters. Requests time out after 30 seconds and are retried once on a 5xx or network error.
- `local_hash` is deterministic and only for development and tests.

Migration `000039_document_embeddings.sql` enables pgvector when the database offers it and sets the column to `vector(768)` with an HNSW cosine index. Otherwise the column stays text. All existing vectors are discarded and every active entry is set to `pending`, so the backfill re-embeds it with the real model.

At startup the API logs `knowledge embeddings enabled` with a `vector_mode`:

- `sql`: the column is `vector(<AI_EMBEDDING_DIMENSIONS>)`; similarity is computed in PostgreSQL.
- `memory`: pgvector is missing or the column type does not match; the API loads the organization's ready vectors and computes cosine similarity itself. Results are identical; only speed differs at large scale.

It also logs `embedding provider reachable`, or a warning if Ollama cannot be reached. Answers never depend on Ollama being up: query-embedding failures fall back to lexical retrieval.

Embedding lifecycle:

```text
Active knowledge created, edited or approved
  -> embedding_status = pending
  -> knowledge.embedding.batch job queued for the organization (one at a time)
  -> up to 32 pending entries embedded in one provider call
  -> saved only if the entry still has the text that was embedded
  -> embedding_status = ready; the job re-queues itself while work remains
```

- A dimension mismatch (wrong model for `AI_EMBEDDING_DIMENSIONS`) marks the batch `failed` and stops; fix the configuration, then use **Retry indexing**.
- A provider outage leaves entries `pending`; the job retries with backoff.
- Every 10 minutes (and at startup) a backfill queues work for `disabled` entries that are active and for ready entries embedded with a different model. `failed` entries wait for a manual retry.
- Batching keeps document indexing from delaying other jobs such as outbound WhatsApp sends.

When vector search is enabled, retrieval is hybrid: lexical and vector candidates are merged, exact lexical matches still win, and conflicts are checked before grounding.

### Choosing the threshold

`AI_VECTOR_SEARCH_THRESHOLD` is compared with raw cosine similarity. With `nomic-embed-text` on a six-section bakery policy, 20 paraphrased customer questions and 10 unrelated ones gave:

| Threshold | Correct section in top 3 | Unrelated questions matched |
|---|---|---|
| 0.50 | 19/20 | 2/10 |
| 0.55 | 19/20 | 0/10 |
| 0.60 | 17/20 | 0/10 |
| 0.65 | 12/20 | 0/10 |

Unrelated questions scored at most 0.53; real paraphrases started at 0.575. Use 0.55 unless your own evaluation says otherwise.

## Debug Metadata

The retrieval result includes development-only debug fields such as:

- score
- matched fields
- inferred category
- selected/skipped status
- skipped reason

This metadata is for tests and developer tooling. It is not included in customer-facing answers or prompt text.

## Conflict Handling

If multiple active entries from the same source strongly match the same customer question and have different answers, the retriever reports a conflict instead of silently choosing one.

When a conflict is detected:

- conflicting answers are withheld from authoritative grounding
- the grounding receives a `knowledge_conflict` unknown fact
- deterministic fallback tells the customer that the merchant has conflicting information

Current conflict detection is intentionally conservative. It focuses on strong duplicate or overlapping active entries with different answers, especially answers with different numbers such as "7 days" vs "30 days".

Document sections are treated differently, because neighbouring sections of a document normally say different things:

- Sections of the same document never conflict with each other.
- Sections of different documents conflict only when they have the same heading (for example two "Delivery" sections with different prices, such as an old and a new price list).
- A manual entry and a document section are checked like two manual entries.

Legacy `bot_faqs` and structured `merchant_knowledge_entries` can coexist during migration. Conflicts are not raised across those two sources yet; structured knowledge should gradually become the canonical surface.

## Grounding

Merchant knowledge is added to `GroundingContext.Knowledge`. For compatibility with the existing validator and deterministic fallback, matching knowledge rows are also represented as grounded FAQ-style policy facts.

The AI may answer a policy/FAQ/business-info question only from matched tenant knowledge. If no matching row exists, it must answer that the merchant has not provided that information yet.

### Document lookups

Questions that already use merchant knowledge (delivery, returns, payment and so on) search manual entries and document sections together. In addition, when vector search is on, documents are searched for:

- general questions outside the built-in vocabulary, for example "Can I bring my dog?";
- product, store or stock questions that the catalogue had nothing for, for example "Is there nuts in your cakes?" or "Where is your shop?" when no store is configured.

A document lookup only ever adds facts: when nothing matches, the conversation is exactly as before. When a document answers and the catalogue found nothing, the catalogue's "no product" and "no stock record" misses no longer force a refusal. A "no matching location" miss is only dropped when the matched text names the place the customer asked about, so "Do you deliver to Abuja?" is not answered from a Lagos-only document.

Answers grounded in documents always go through the model (they are never pasted). Validation then checks that:

- at least one of the retrieved sections is reflected in the answer;
- every price appears in the grounded facts;
- every number and every duration (such as "72 hours" or "two weeks") appears in the grounded facts or the customer's message.

If both attempts fail validation, the fallback answers with at most 300 characters of the best-matching section.

Commerce facts still override merchant knowledge text. For example, if a knowledge entry contains an old price note but the customer asks for the current price, the response must use the product variant price from the commerce database.

## Writing Good Entries

Merchants should write entries as direct facts the assistant may safely repeat.

Good entry shape:

- Use the most specific `kind`.
- Keep `category` short and predictable, such as `delivery`, `returns`, `warranty`, `opening_hours`, or `payment`.
- Put the customer wording in `question`.
- Put the exact approved response in `answer`.
- Add 2 to 6 keywords customers may use.
- Keep only one active answer for each policy question.
- Archive stale entries instead of leaving contradictory active entries.

Example:

- kind: `warranty`
- category: `warranty`
- title: `Warranty policy`
- question: `What is your warranty policy?`
- answer: `Sneakers have a 30-day warranty for verified manufacturing defects with receipt proof.`
- keywords: `warranty`, `guarantee`, `manufacturing defects`, `receipt`
- status: `active`

Updating the `answer`, `keywords`, or `status` takes effect on the next customer turn because lexical retrieval reads PostgreSQL directly. If embeddings are enabled, the row is marked `pending` for re-embedding, but missing or failed embeddings do not stop the current database-backed answer path.

For document-derived knowledge, edit either:

- the approved structured knowledge entry when the fact is already active, or
- the source/chunk and approve again when the document review text needs to become the new active fact.

## Archive Behavior

Archiving a document source always archives the source and its chunks. For documents added in Phase D5 or later (`auto_approved`), it also archives every linked knowledge entry; the rest of this section describes the older, manually reviewed sources.

For manually reviewed sources, by default archiving a document source does not archive structured knowledge entries that were previously approved from those chunks. This is deliberate: after approval, `merchant_knowledge_entries` is the AI-facing source of truth.

To remove approved document-derived facts from AI grounding, archive linked knowledge explicitly:

```http
DELETE /v1/document-sources/{id}?archive_linked_knowledge=true
```

Without `archive_linked_knowledge=true`:

- the document source becomes archived
- its chunks become archived
- linked active knowledge remains active
- AI can still use those approved facts

With `archive_linked_knowledge=true`:

- the document source becomes archived
- its chunks become archived
- linked non-archived knowledge entries become archived
- AI stops using those linked facts on the next turn

The admin UI exposes these as separate actions so active AI knowledge is not silently removed.

## Regression Coverage

Phase D tests live in `apps/api/internal/ai/phase_d_knowledge_test.go`, `apps/api/internal/ai/phase_d2_knowledge_ranking_test.go`, `apps/api/internal/ai/phase_d3_document_ingestion_test.go`, `apps/api/internal/ai/phase_d4_embeddings_test.go`, `apps/api/internal/bot/service_test.go`, and `apps/api/internal/bot/document_ingestion_test.go` and prove:

- merchant knowledge is tenant-scoped
- unknown policy questions refuse instead of hallucinating
- updates are reflected immediately
- commerce prices and inventory still come from commerce tables
- policy grounding stays separate from product/inventory grounding
- exact title/question matches beat weak content matches
- keyword matches beat generic answer text
- category routing prefers delivery, warranty, and payment-specific entries
- draft and archived entries are ignored
- conflicting active entries are detected
- document sources and chunks are tenant-scoped
- unapproved chunks are not grounded
- approved chunks can become active structured knowledge
- archived chunks are ignored
- chunking is deterministic
- document updates refresh extracted chunks
- approved knowledge records source/chunk trace metadata
- approving the same chunk twice does not create duplicate active knowledge
- source-only archive keeps linked knowledge active
- explicit linked archive archives linked knowledge
- linked archive remains tenant-scoped
- AI ignores archived linked knowledge
- embeddings are disabled by default
- only active knowledge is marked pending for embedding
- draft/archived knowledge is not embedded for retrieval
- stale ready embeddings can be refreshed
- embedding provider failures are isolated
- vector retrieval ignores cross-tenant candidates
- vector retrieval falls back to lexical retrieval on provider failure
- hybrid retrieval can improve a semantic query in deterministic mock tests
- conflict handling still applies to vector candidates

Phase D5 tests live in `apps/api/internal/ai/phase_d5_document_embeddings_test.go` and `apps/api/internal/bot/document_upload_test.go` and prove:

- PDF, Word, text and Markdown extraction, including headings, table rows and the Word size cap
- upload errors (type, size, duplicate, scanned PDF), permissions and tenant isolation
- uploads are used straight away with one batch embedding job; edits, archives, text replacement and reindex keep knowledge in sync
- the Ollama provider's prefixes, batching, retry and dimension check
- batch jobs re-queue, survive provider outages, stop on dimension mismatch, and skip entries edited mid-run
- document answers go through the model, use each excerpt once, and never leak another tenant's documents
- a document miss changes nothing; catalogue answers are not mixed with documents
- same-document sections never conflict; different documents conflict only on the same heading
- priced policy questions are not vetoed by the product lookup, and invented numbers or durations fail validation

Run:

```bash
cd apps/api
go test ./internal/bot -run Document
go test ./internal/ai -run 'TestPhaseD|TestPhaseD2|TestPhaseD3|TestPhaseD4|Document|Ollama|Knowledge'
```
