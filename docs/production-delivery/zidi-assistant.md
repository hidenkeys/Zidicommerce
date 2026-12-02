# Zidi assistant — Phase 1 backend

The assistant is registered by `cmd/api` on the authenticated `/v1` router. The authenticated `CurrentUser.OrganizationID` is the tenant; no organization ID from request JSON is trusted. Sessions and their messages are private to their creator. Proposals are visible to their creator and organization administrators in the same tenant, allowing an administrator to review a store manager's draft. API responses below are direct JSON, without a `data` wrapper. All successful responses currently use HTTP 200.

## Architecture and permissions

`internal/assistant` contains the service, JSON models, handler, capability registry, draft validation/conversion, and bounded file extraction. Model messages contain up to 20 recent persisted messages and role-filtered function tools. Tool calls have a three-round ceiling, with at most three calls per round. Tools receive no arbitrary SQL or mutation executor. Source files and tool responses are untrusted data. Only the dedicated apply endpoint can execute a write.

| Tool | Permission | Mode | Risk |
| --- | --- | --- | --- |
| `draft_catalogue_import` | `catalogue.manage` | write (proposal only) | low |
| `list_catalogue` | `catalogue.view` | read | low |
| `list_stores` | `stores.view` | read | low |

No high-risk tools are registered. A viewer gets read tools only. Store reads reuse the commerce service and store-user assignment filtering. Shared catalogue reads expose categories, products, descriptions, variants and prices, without private metadata or inventory. Store-scoped roles can prepare a draft but cannot apply changes to the organization-wide catalogue; an organization administrator must review and apply that proposal. Existing catalogue records have no store ownership. This restriction avoids broadening a store manager's authority through the assistant. Inventory requires `inventory.adjust`; every referenced store must belong to the organization and be accessible to the actor. Permission and store access are checked again at application time.

A chat attachment, multiline/pasted text, or explicit import instruction starts schema-constrained extraction. Other text goes through the conversational model, which can invoke read tools or request a draft. The deterministic mock supports import proposals and accessible-store reads without calling any provider. A proposal remains pending for 24 hours and then becomes expired on access/decision. Repeated apply/reject calls return 409; applied and rejected states are terminal. The apply payload replaces the entire draft, rather than patching it. Null or omitted payload uses the stored draft.

Application runs the existing `ImportMerchantConfiguration` validation, slug/SKU upserts and import-job recording through a restricted catalogue adapter. Categories/products use stable slugs derived from category/product names, and variants use stable product-plus-variant SKUs. Re-importing matching names updates records; renaming creates a new key. Inventory references resolve to existing stores without replacing store configuration. The catalogue import, proposal transition and existing `organization.AuditLog` applied/rejected record commit atomically. Concurrent decisions are serialized by organization/proposal row locks in PostgreSQL. SQLite tests use local serialization.

## HTTP contract

All routes require authentication and a nonempty organization tenant. UUID parameters must be valid. Common errors use the existing `{ "error": { "code": "…", "message": "…" } }` envelope. Permission failures return 403, missing/foreign-tenant resources 404, invalid input 400, terminal/expired decisions 409, budget limits 429, and provider/invalid model response failures 502. No provider diagnostics or credentials are returned.

| Method and path | Request | Response |
| --- | --- | --- |
| `GET /v1/assistant/capabilities` | none | `{role, tools:[{name,description,mode,risk}]}` |
| `POST /v1/assistant/sessions` | `{surface:"onboarding"\|"app"\|"flow_studio", page?:string}` | Session |
| `GET /v1/assistant/sessions/:id/messages` | none | Message array, chronological |
| `POST /v1/assistant/sessions/:id/messages` | `{text:string, attachments?:[{name:string,data:string}]}` | `{messages:[userMessage,assistantMessage],proposal?:Proposal}` |
| `GET /v1/assistant/proposals/:id` | none | Proposal |
| `POST /v1/assistant/proposals/:id/apply` | `{payload?:Draft}` or empty body | `{proposal:Proposal,result:MerchantImportResult}` |
| `POST /v1/assistant/proposals/:id/reject` | empty body or `{}` | Proposal |
| `GET /v1/assistant/usage` | none | `{month_cost_usd:number,limit_usd:number,recent:Usage[]}` |

Session: `{id,surface,page,created_at,updated_at}`.

Message: `{id,role:"user"|"assistant",content,attachments:[{name,mime,bytes}],proposal_id:UUID|null,created_at}`. Only assistant messages introducing a proposal carry its ID. File bytes and base64 are never persisted in attachment metadata. Text entered into chat is persisted as message content. Raw source files exist only in request memory and provider requests.

Proposal: `{id,kind:"catalogue_import",status:"pending"|"applied"|"rejected"|"expired",summary,permission:"catalogue.manage",payload:Draft,result:MerchantImportResult|null,created_at,expires_at}`.

Usage: `{id,feature:"chat"|"catalogue_import",model,input_tokens,output_tokens,cost_usd,status,created_at}`. The month total is organization-wide; administrators see the most recent 50 tenant events, other users see their own most recent 50 events. Status is `reserved`, `mock`, `ok`, `estimated`, `failed`, or `cost_unknown`. Each provider completion is a separate usage event.

MerchantImportResult: `{job_id,stores:{externalKey:UUID},categories:{externalKey:UUID},products:{externalKey:UUID},variants:{externalKey:UUID},channels:UUID[]|null}`. This module creates no stores or channels, so their collections are empty.

Draft example (prices are integer minor units):

```json
{
  "currency": "NGN",
  "categories": [{"key":"mains","name":"Mains"}],
  "products": [{
    "key":"jollof-rice",
    "category_key":"mains",
    "name":"Jollof rice",
    "description":"",
    "variants":[{"name":"Regular","price_minor":250000,"currency":"NGN"}],
    "confidence":"high",
    "note":""
  }],
  "inventory":[{
    "store_id":"00000000-0000-0000-0000-000000000001",
    "product_key":"jollof-rice",
    "variant_name":"Regular",
    "on_hand":10
  }]
}
```

`inventory` and each product's string `photo_ref` are optional. Currency defaults to the organization currency; a missing variant currency inherits the draft currency. Confidence is `high` or `low`; unknown prices may be `null` only in a low-confidence draft and must be corrected before apply. There are 1–100 categories, 1–1000 products, 1–50 variants per product and at most 5000 inventory rows. Duplicate keys, colliding stable slugs/SKUs, bad references, negative/out-of-range prices or stock, unknown draft properties and trailing JSON are rejected. Edits cannot introduce arbitrary photo refs. Low confidence does not prevent explicit approval of a valid price. Names: category/product 200 bytes, variant 100 bytes; descriptions 10000 bytes, notes 2000 bytes, refs 200 bytes. Prices are limited to 10^12 minor units, stock to 10^9.

## Files and limits

Supported inputs: PDF, JPEG, PNG, WEBP, XLSX, CSV, DOCX. When files are present, use 1–5 files with canonical strict base64 `data` (no data URI prefix), totaling at most 10 MiB decoded. Names are required and limited to 255 bytes. Image/PDF/Office types are determined by magic bytes/Office ZIP members, not filename extensions. CSV requires `.csv`, valid UTF-8, no NULs and valid CSV syntax. Unsupported/malformed inputs return 400 before provider work.

The Fiber body limit is 15 MiB to fit 10 MiB of base64 uploads and JSON overhead. Chat text is limited to 30000 bytes, page to 500 bytes. Office archives have at most 2000 entries and 20 MiB total decompressed data; encrypted archives and duplicate entries are rejected. DOCX paragraphs/table cells and XLSX shared strings, inline strings, cached cell values and cell coordinates are extracted without executing macros or formulas. Extracted text is capped at 200000 bytes per file. Images become data-URI `image_url` parts; PDFs use `{type:"file",file:{data,media_type,filename}}` matching the existing gateway contract. Office text becomes text parts.

Office embedded JPEG/PNG/WEBP source images are included as additional model parts with source refs. PDF JPEG byte streams are extracted opportunistically; other PDF imagery remains available to the gateway through the PDF file part. Images have a 4 MiB per-image and 20 MiB extracted-photo budget with bounded reference counts. Product `photo_ref` values survive review, but source images are not stored or persisted as product images.

## Configuration and budget

| Variable | Default |
| --- | --- |
| `AI_ASSISTANT_MODEL` | `AI_GATEWAY_MODEL` |
| `AI_ASSISTANT_IMPORT_MODEL` | `AI_ASSISTANT_MODEL` |
| `AI_ASSISTANT_MOCK` | `false` |
| `AI_ASSISTANT_MONTHLY_LIMIT_USD` | `20` |
| `AI_ASSISTANT_HOURLY_IMPORT_LIMIT` | `10` |

Live mode uses the existing `AI_GATEWAY_BASE_URL` and `AI_GATEWAY_API_KEY`. Mock mode calls neither provider and produces a deterministic NGN/organization-currency demo product explicitly labelled as demo. It records zero-cost `mock` usage and still obeys limits.

Limits are persisted and organization-wide. Each import attempt reserves a usage event under an organization row lock, and attempts in the preceding hour count toward the hourly limit, including failed/mock attempts. Monthly totals use UTC calendar months. A monthly limit of zero disables AI work. Configuration rejects invalid booleans, nonfinite/negative budgets and nonpositive hourly limits.

Live calls reserve all remaining monthly budget while in flight, serializing AI spending within a tenant across workers. On success the reservation settles to the gateway's nonnegative numeric/string `usage.cost` USD value (including an explicitly free call); prompt/completion tokens are recorded. When cost is missing but token usage exists, static reference-model rates are used (`estimated`); unknown models use conservative estimates of $15/$75 per million input/output tokens, rounded up to a micro-dollar. Reference rates per million input/output tokens: Sonnet 5.5 $2/$10, Haiku 5.5 $0.10/$0.50, Gemini 3 Flash $0.50/$3. These are offline estimates, not verified current pricing. If both cost and tokens are unavailable, or provider failure leaves billing uncertain, the reservation is retained (`cost_unknown`/`failed`) rather than silently treating the call as free. Operators must reconcile these usage records against actual gateway billing; there is no reconciliation API in Phase 1. A crashed in-flight reservation likewise remains charged until operator reconciliation. Consequently usage may represent reserved rather than final billed spend. An individual in-flight completion can exceed the remaining budget: this is a request admission limit, not a provider-enforced hard billing cap. Provider-level spend caps remain necessary for a strict external billing ceiling.

Budget errors: HTTP 429 `ASSISTANT_HOURLY_LIMIT` / `ASSISTANT_MONTHLY_LIMIT`, with a readable message. Mock mode remains usable without credentials. No model-price discovery or other additional network service is required by this module.

## Storage and migrations

`migrations/000036_assistant.sql` creates sessions, messages, proposals and usage, with tenant indexes and cascading organization FKs. Composite session/proposal references prevent cross-tenant message/proposal links. The migration runner discovers SQL files from disk; no embedded migration list exists. The existing organization-delete-plan generator includes the new tables automatically; `hard_delete_schema_generated.go` was regenerated from it. No migration was applied to a live database during implementation.

## Deferred and operational limitations

- Product image storage/persistence, cropping/rendering and comprehensive PDF image extraction. Draft photo refs are metadata only; no product images are saved.
- Store-specific catalogue ownership and scoped catalogue application; existing catalogue is shared, so administrators apply manager-prepared proposals.
- Persisted source attachments/replay. Later chat turns cannot re-open old files; attach again when a fresh extraction needs source bytes.
- Model pricing discovery, billing reconciliation UI/API, streaming, retrieval beyond 20 messages, pagination, malware scanning and background extraction jobs.
- High-risk tools, payments, deletions, staff/role changes and arbitrary mutations.
- Hosted gateway acceptance and real PostgreSQL migration/concurrency acceptance were not run: implementation/testing was offline. SQLite service tests cover the proposal/import transaction path; PostgreSQL-specific row locks/FKs follow existing repository patterns.

## Verification

From `apps/api`, run `go build ./...`, `go vet ./internal/assistant/...`, and `go test ./...`. Use `GOPROXY=off GOSUMDB=off` to prevent module downloads, and a writable `GOCACHE` if the default user cache is restricted. Tests use SQLite and in-process fake gateway transports, including mock chat → proposal → apply, repeat import, audit rollback, edited draft validation, roles/store scope, foreign tenant/owner isolation, budgets, expiry/rejection, upload signatures/limits, Office extraction and provider wire compatibility. Some existing repository tests use local HTTP test servers; no external gateway is needed.

Implementation verification (2026-12-02):

- `go build ./...`: PASS.
- `go vet ./internal/assistant/...`: PASS.
- Affected-package tests (`assistant`, `ai/provider`, `config`, `commerce/core`, `httpapi`, `migrations`): PASS.
- `go test ./...`: all other test packages pass, but the pre-existing Meta outbound, TikTok Login Kit and SMTP STARTTLS tests fail because this sandbox denies TCP listener binding (`bind: operation not permitted`). No tests were disabled. The required full-suite green acceptance remains blocked by this environment restriction.
- Generated organization delete order matches the generator output; `git diff --check`: PASS.

Changes were confined to the requested worktree. No `apps/admin` files were edited by this implementation, no commits were created, and no external services, deployments or live databases were contacted. Existing gateway tests were converted to an in-process HTTP transport so the affected provider package remains verifiable without sockets.
