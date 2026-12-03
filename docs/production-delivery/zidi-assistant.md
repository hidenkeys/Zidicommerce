# Zidi assistant — Phases 1–4 backend

The assistant is registered by `cmd/api` on the authenticated `/v1` router. The authenticated `CurrentUser.OrganizationID` is the tenant; no organization ID from request JSON is trusted. Sessions and their messages are private to their creator. Proposals are visible to their creator and organization administrators in the same tenant, allowing an administrator to review a store manager's draft. All successful API responses use a `{ "data": ... }` envelope; the table below describes its contents. All successful responses currently use HTTP 200.

## Architecture and permissions

`internal/assistant` contains the service, JSON models, handler, capability registry, draft validation/conversion, and bounded file extraction. Model messages contain up to 20 recent persisted messages and role-filtered function tools. Tool calls have a four-round ceiling, with at most three calls per round. Tools receive no arbitrary SQL or mutation executor. Source files and tool responses are untrusted data. Only the dedicated apply endpoint can execute a write.

| Tool | Permission | Mode | Risk |
| --- | --- | --- | --- |
| `draft_catalogue_import` | `catalogue.manage` | write (proposal only) | low |
| `list_catalogue` | `catalogue.view` | read | low |
| `list_stores` | `stores.view` | read | low |

No high-risk tools are registered. A viewer gets read tools only. Store reads reuse the commerce service and store-user assignment filtering. Shared catalogue reads expose categories, products, descriptions, variants and prices, without private metadata or inventory. Store-scoped roles can prepare catalogue import drafts, but an organization administrator must apply imports. Product updates instead follow the existing catalogue update service and `catalogue.manage` permission, including store managers. Existing catalogue records have no store ownership. The assistant preserves the existing commerce service authorization rules. Inventory requires `inventory.adjust`; every referenced store must belong to the organization and be accessible to the actor. Permission and store access are checked again at application time.

A chat attachment, multiline/pasted text, or explicit import instruction starts schema-constrained extraction. Other text goes through the conversational model, which can invoke read tools or request a draft. The deterministic mock supports the Phase 3 routes described below without calling any provider. A proposal remains pending for 24 hours and then becomes expired on access/decision. Repeated apply/reject calls return 409; applied and rejected states are terminal. Only catalogue imports accept an edited replacement payload. Phase 3 mutation proposals use the immutable stored payload: omit `payload` or send null, otherwise receive 400 and request a new draft.

Application runs the existing `ImportMerchantConfiguration` validation, slug/SKU upserts and import-job recording through a restricted catalogue adapter. Categories/products use stable slugs derived from category/product names, and variants use stable product-plus-variant SKUs. Re-importing matching names updates records; renaming creates a new key. Inventory references resolve to existing stores without replacing store configuration. The catalogue import, proposal transition and existing `organization.AuditLog` applied/rejected record commit atomically. Concurrent decisions are serialized by organization/proposal row locks in PostgreSQL. SQLite tests use local serialization.

## HTTP contract

All routes require authentication and a nonempty organization tenant. UUID parameters must be valid. Common errors use the existing `{ "error": { "code": "…", "message": "…" } }` envelope. Permission failures return 403, missing/foreign-tenant resources 404, invalid input 400, terminal/expired decisions 409, budget limits 429, and provider/invalid model response failures 502. No provider diagnostics or credentials are returned.

| Method and path | Request | Response |
| --- | --- | --- |
| `GET /v1/assistant/capabilities` | none | `{role, tools:[{name,description,mode,risk,parameters}]}` |
| `POST /v1/assistant/sessions` | `{surface:"onboarding"\|"app"\|"flow_studio", page?:string}` | Session |
| `GET /v1/assistant/sessions/:id/messages` | none | Message array, chronological |
| `POST /v1/assistant/sessions/:id/messages` | `{text:string, page?:string, attachments?:[{name:string,data:string}]}` | `{messages:[userMessage,assistantMessage],proposal?:Proposal}` |
| `GET /v1/assistant/proposals/:id` | none | Proposal |
| `POST /v1/assistant/proposals/:id/apply` | `{payload?:Draft}` or empty body | `{proposal:Proposal,result:MerchantImportResult}` |
| `POST /v1/assistant/proposals/:id/reject` | empty body or `{}` | Proposal |
| `GET /v1/assistant/usage` | none | `{month_cost_usd:number,limit_usd:number,recent:Usage[]}` |

Session: `{id,surface,page,created_at,updated_at}`.

Message: `{id,role:"user"|"assistant",content,actions:[{label,href}],attachments:[{name,mime,bytes}],proposal_id:UUID|null,created_at}`. `actions` is an array (empty when there is no navigation action); only the server constructs actions. Only assistant messages introducing a proposal carry its ID. File bytes and base64 are never persisted in attachment metadata. Text entered into chat is persisted as message content. Raw source files exist only in request memory and provider requests.

Proposal: `{id,kind:"catalogue_import"|"inventory_adjust"|"product_update"|"store_hours_update",status:"pending"|"applied"|"rejected"|"expired",summary,permission:Permission,payload:Draft,result:MerchantImportResult|{kind,applied:true}|null,created_at,expires_at}`.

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

## Phase 3 tools, arguments and results

The capabilities endpoint exposes each tool's JSON Schema `parameters`. Runtime validates the same schema before execution, rejects unknown properties, nulls, incorrect types, fractional integers, excessive array sizes and invalid IDs, and performs semantic validation before preparing writes. `list_catalogue`, `list_stores` and `draft_catalogue_import` take `{}`. Tool arguments are never interpreted as SQL. All new writes are proposals, not direct chat mutations.

| Tool | Permission | Arguments | Result/limits |
| --- | --- | --- | --- |
| `find_orders` | `orders.view` | `{reference?,status?,store_id?,from?,to?,limit?}` | At most 20, newest first. Reference substring match; reference, status, latest payment status (unknown without a payment record), total_minor, currency, store/store_id, created_at and customer_first_name only. No email, phone, surname, address, metadata or checkout URL. |
| `sales_summary` | `orders.view` | `{period:"today"|"7d"|"30d"|"custom",store_id?,from?,to?}` | `from,to,current,previous_from,previous_to,previous,comparison,basis`. Each summary has `order_count,currencies`; each currency has `currency,order_count,paid_revenue_minor,average_order_value_minor,top_items_by_quantity,top_items_by_revenue`. Items have variant_id, product, variant, quantity, revenue_minor. Top five per ranking. |
| `low_stock` | `inventory.view` | `{threshold?,store_id?}` | `{levels:[{product,variant,store,store_id,on_hand,threshold}],limit:100}`. At/below per-level reorder threshold unless overridden. Explicit threshold is 0–10^9. |
| `unpaid_orders` | `orders.view` | `{minutes?,store_id?}` | Same trimmed order shape, maximum 20 awaiting_payment orders older than minutes (default 30, range 1–525600). |
| `help_answer` | Any authenticated tenant role | `{question:string}` | Up to two `{title,content,source}` article sections, deterministic keyword scoring with stable ties. No provider or external search. |
| `draft_inventory_adjust` | `inventory.adjust` | `{adjustments:[{store,product,variant,new_on_hand,reason}]}` | Inventory proposal; maximum 50 unique levels. Store/product/variant accept exact names or UUIDs; ambiguity is rejected. Reason required, at most 1000 bytes. Stock 0–10^9. |
| `draft_product_update` | `catalogue.manage` | `{changes:[{product,variant?,field,to}]}` | Product proposal; maximum 50 unique product-field/variant changes. `field` is name, description, status or price_minor. Variant required only for price_minor. |
| `draft_store_hours_update` | `stores.update` | `{store,hours:[{day_of_week,opens_at,closes_at,closed}]}` | Hours proposal; 1–7 unique days, Sunday=0, Saturday=6; HH:MM times, closing after opening for open days. Replaces the hours list, preserving store details and fulfilment modes. |

New reads have low risk; the three mutation draft tools have medium risk and write mode. Capabilities use `Role.HasPermission` exactly, with the explicit authenticated help exception. Viewers receive reads plus help; support agents receive find_orders, sales_summary, unpaid_orders and help; store staff receive reads allowed by their existing permissions. Store-scoped roles only see assigned stores' inventory and orders, including sales comparisons. Explicit unassigned store filters are rejected. Catalogue remains organization-wide.

Date filters accept ISO dates (`YYYY-MM-DD`, midnight UTC) or RFC3339 instants. Ranges are half-open `[from,to)`. Sales periods use UTC and order creation time: today is midnight through now; 7d/30d are rolling windows. Custom requires both endpoints and a positive duration. The previous window has equal duration immediately preceding the current one. Only paid/completed orders are included: paid, processing, ready, out_for_delivery and completed states. Cancelled/refunded and unpaid orders are excluded. This is stated in the tool output. Currencies are never summed together; average order value is integer minor units rounded down. Zero-order windows return an empty currencies array and zero count. `comparison` reports total order_count_change and per-currency order_count_change, paid_revenue_change_minor, paid_revenue_change_percent (null when previous revenue is zero) and average_order_value_change_minor.

### Phase 3 immutable proposal payloads

Inventory (`kind: "inventory_adjust"`, permission `inventory.adjust`):

```json
{"adjustments":[{"store_id":"UUID","store_name":"Lagos","variant_id":"UUID","product_name":"Rice","variant_name":"Regular","current_on_hand":3,"new_on_hand":20,"reason":"Restock"}]}
```

Product (`kind: "product_update"`, permission `catalogue.manage`):

```json
{"changes":[{"product_id":"UUID","product_name":"Rice","field":"name","from":"Rice","to":"Jollof rice"},{"product_id":"UUID","variant_id":"UUID","product_name":"Rice","field":"price_minor","from":250000,"to":350000}]}
```

`from/to` are strings for name, description and status; integers for price_minor. `variant_id` is present only for price_minor. Product status is restricted to draft/active/inactive. Product names are nonblank and at most 200 bytes, descriptions at most 10000 bytes (empty clears), price 0–10^12 minor units. The model supplies only requested new values. The server resolves names and captures all IDs, names and current values.

Store hours (`kind: "store_hours_update"`, permission `stores.update`):

```json
{"store_id":"UUID","store_name":"Lagos","hours":[{"day_of_week":1,"opens_at":"09:00","closes_at":"17:00","closed":false}]}
```

All proposals expire after 24 hours, share the existing proposal table and apply only through explicit `POST /v1/assistant/proposals/:id/apply`. Prepared, applied and rejected proposals are audited. Permission and store access are checked again at apply. Tenant/proposal/target row locks and a transaction protect the full mutation batch. Every commerce write calls UpdateInventory, UpdateProduct, UpdateVariant or UpdateStore; SQL in the assistant only reads/locks those targets. An inventory mismatch returns HTTP 409 with `Stock changed since this draft; ask Zidi for a fresh one`; product `from` mismatch likewise returns 409. Any failure rolls back the entire batch, audit and proposal transition. Inventory reasons and before/after quantities are recorded through the existing inventory audit path; this repository has no separate inventory adjustment ledger. Description clearing is supported by an internal optional value on the existing product update method. New mutation apply results are `{kind,applied:true}`.

### Page context, navigation and mock routing

Send the current route on each message, e.g. `{"text":"Show low stock","page":"/inventory"}`. `page` is optional and at most 200 bytes. A single session survives page changes; when omitted, the session page supplies the initial page context. The system prompt includes the current message page, role and accessible-store summary, currency formatting, grounding/tool rules, confirmation requirements and untrusted-data rules. Chat uses at most four provider completion/tool rounds; every completion uses the existing budget reservation/settlement path.

Message navigation shape:

```json
{"actions":[{"label":"Open orders","href":"/orders"}]}
```

Actions persist with messages; user and ordinary assistant messages have `actions: []`. The fixed exact href allow-list is `/orders`, `/settings/payments`, `/team`, `/settings/whatsapp`, `/journeys`, `/inventory`, `/catalogue`, `/setup`, `/stores`, `/conversations`, `/knowledge`. External URLs, query strings and arbitrary paths are rejected. Labels are 1–100 bytes, at most five actions. Requests for refunds/cancellations, payment settings, team/role changes or channel/Flow publishing/activation get a refusal and an appropriate navigation action. None of those executors is registered.

`AI_ASSISTANT_MOCK=true` has deterministic keyword routes: sales → sales_summary (7d), low stock → low_stock, unpaid → unpaid_orders, order → find_orders, how do i/how to → help_answer, set stock/restock → inventory_adjust draft, rename/price → product_update draft, hours → store_hours_update draft. Draft targets are the first accessible level/product/store in stable UUID order. Stock/price use the first integer in the message (default 10); mock rename appends ` (updated)`, and mock hours prepare Monday 09:00–17:00. These are demo values for review, never automatic execution. Explicit import/attachments retain catalogue extraction. High-risk refusal routes take priority; mock tools still check permissions and scope, record zero-cost usage and prepare no writes before Apply.

## Files and limits

Supported inputs: PDF, JPEG, PNG, WEBP, XLSX, CSV, DOCX. When files are present, use 1–5 files with canonical strict base64 `data` (no data URI prefix), totaling at most 10 MiB decoded. Names are required and limited to 255 bytes. Image/PDF/Office types are determined by magic bytes/Office ZIP members, not filename extensions. CSV requires `.csv`, valid UTF-8, no NULs and valid CSV syntax. Unsupported/malformed inputs return 400 before provider work.

The Fiber body limit is 15 MiB to fit 10 MiB of base64 uploads and JSON overhead. Chat text is limited to 30000 bytes, message page to 200 bytes (session creation retains its 500-byte metadata limit). Office archives have at most 2000 entries and 20 MiB total decompressed data; encrypted archives and duplicate entries are rejected. DOCX paragraphs/table cells and XLSX shared strings, inline strings, cached cell values and cell coordinates are extracted without executing macros or formulas. Extracted text is capped at 200000 bytes per file. Images become data-URI `image_url` parts; PDFs use `{type:"file",file:{data,media_type,filename}}` matching the existing gateway contract. Office text becomes text parts.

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

Live calls reserve up to $1 (or the service option `RequestReserveUSD`) of the remaining monthly budget per in-flight completion. Organization row locking serializes budget admission across workers. On success the reservation settles to the gateway's nonnegative numeric/string `usage.cost` USD value (including an explicitly free call); prompt/completion tokens are recorded. When cost is missing but token usage exists, static reference-model rates are used (`estimated`); unknown models use conservative estimates of $15/$75 per million input/output tokens, rounded up to a micro-dollar. Reference rates per million input/output tokens: Sonnet 5.5 $2/$10, Haiku 5.5 $0.10/$0.50, Gemini 3 Flash $0.50/$3. These are offline estimates, not verified current pricing. If both cost and tokens are unavailable, or provider failure leaves billing uncertain, the reservation is retained (`cost_unknown`/`failed`) rather than silently treating the call as free. Operators must reconcile these usage records against actual gateway billing; there is no reconciliation API in Phase 1. A crashed in-flight reservation likewise remains charged until operator reconciliation. Consequently usage may represent reserved rather than final billed spend. An individual in-flight completion can exceed the remaining budget: this is a request admission limit, not a provider-enforced hard billing cap. Provider-level spend caps remain necessary for a strict external billing ceiling.

Budget errors: HTTP 429 `ASSISTANT_HOURLY_LIMIT` / `ASSISTANT_MONTHLY_LIMIT`, with a readable message. Mock mode remains usable without credentials. No model-price discovery or other additional network service is required by this module.

## Storage and migrations

`migrations/000037_assistant_actions.sql` adds the non-null actions JSONB array and expands the proposal-kind constraint. `migrations/000036_assistant.sql` creates sessions, messages, proposals and usage, with tenant indexes and cascading organization FKs. Composite session/proposal references prevent cross-tenant message/proposal links. The migration runner discovers SQL files from disk; no embedded migration list exists. The existing organization-delete-plan generator includes the new tables automatically; `hard_delete_schema_generated.go` was regenerated from it. No migration was applied to a live database during implementation. PostgreSQL-only migration/locking acceptance requires a dedicated local test database and was not run in this sandbox.

## Deferred and operational limitations

- Product image storage/persistence, cropping/rendering and comprehensive PDF image extraction. Draft photo refs are metadata only; no product images are saved.
- Store-specific catalogue ownership: the existing catalogue is shared. Administrators apply catalogue imports; product updates use existing catalogue permissions.
- Persisted source attachments/replay. Later chat turns cannot re-open old files; attach again when a fresh extraction needs source bytes.
- Model pricing discovery, billing reconciliation UI/API, streaming, retrieval beyond 20 messages, pagination, malware scanning and background extraction jobs.
- High-risk execution: refunds, payment configuration, cancellation, team/role changes, channel/Flow publishing or activation and arbitrary mutations remain excluded. Zidi supplies navigation actions instead.
- Hosted gateway acceptance and real PostgreSQL migration/concurrency acceptance were not run: implementation/testing was offline. SQLite service tests cover the proposal/import transaction path; PostgreSQL-specific row locks/FKs follow existing repository patterns.

## Verification

From `apps/api`, run `go build ./...`, `go vet ./internal/assistant/...`, and `go test ./...`. Use `GOPROXY=off GOSUMDB=off` to prevent module downloads, and a writable `GOCACHE` if the default user cache is restricted. Tests use SQLite and in-process fake gateway transports, including mock chat → proposal → apply, repeat import, audit rollback, edited draft validation, roles/store scope, foreign tenant/owner isolation, budgets, expiry/rejection, upload signatures/limits, Office extraction and provider wire compatibility. Some existing repository tests use local HTTP test servers; no external gateway is needed.

Implementation verification (2026-12-02, Phase 3):

- `go build ./...`: PASS.
- `go vet ./internal/assistant/...`: PASS.
- Affected-package tests (`assistant`, `ai/provider`, `config`, `commerce/core`, `httpapi`, `migrations`): PASS. Phase 3 SQLite tests cover all read tools, currency totals/rankings/comparisons, PII trimming, tenant/store isolation, all new draft/apply kinds, stale inventory/product/price, atomic rollback, permission/store loss, expiry/audit failure, strict schemas, four budgeted rounds, help, mock routes and HTTP page/actions persistence.
- `go test ./...`: all other test packages pass, but the pre-existing Meta outbound, TikTok Login Kit and SMTP STARTTLS tests fail because this sandbox denies TCP listener binding (`bind: operation not permitted`). No tests were disabled. The required full-suite green acceptance remains blocked by this environment restriction.
- Generated organization delete order matches the generator output; `git diff --check`: PASS.

Changes were confined to the requested worktree. No `apps/admin` files were edited by this implementation, no commits were created, and no external services, deployments or live databases were contacted. Existing gateway tests were converted to an in-process HTTP transport so the affected provider package remains verifiable without sockets.

## Phase 4 — Flow Studio experience drafts

`draft_experience` and `draft_experience_edit` are medium-risk write tools requiring `bot.manage`. Neither creates records until explicit Apply. Store managers and viewers can read journeys/templates with `bot.view` but cannot draft or apply. Apply rechecks permission inside the existing proposal transaction. Migration `000038_assistant_experiences.sql` is necessary to extend the existing proposal-kind CHECK constraint; it adds no tables and does not change journey/provider storage.

`draft_experience` arguments are `{mode,name,purpose,description,entry_keyword?,connection_id?,template_id?}`. Mode is exactly `automated_commerce`, `guided_questions`, `whatsapp_flow` or `ai`. Name is nonblank, at most 120 bytes; purpose 1000, description nonblank and 6000. Optional keyword matches `[a-z0-9_]{2,30}`. Optional connection must be an organization-owned WhatsApp channel, checked before generation and again on apply. Specifying it configures only the draft; it never creates/updates a binding. Template IDs come from `list_journey_templates`. Without one, deterministic intent matching selects tracking, complaints, support, catalogue or ordering, then mode fallback (order for automated commerce, product enquiry for AI, otherwise custom).

Generation uses the canonical `bot.JourneyDefinition` PUT body, a JSON Schema derived from its DTO fields, the existing template and step library. Unknown fields/types are rejected or flagged; model output cannot switch mode, category, channel or connection. Draft creation also preserves the merchant's chosen name, purpose and keyword. Store/catalogue references use the editor's named live sources (`stores`, `categories`, `products`, `variants`, `fulfilment`, `orders`), with no cached prices or options for dynamic sources. This DTO does not support fixed store/product IDs or arbitrary catalogue filters; the assistant does not invent them. Runtime selectors resolve current tenant data through the existing commerce boundary.

The candidate runs `bot.ValidateJourney`, the graph validator used by the version-validation endpoint, without saving. Graph-to-record mappings remain exclusively generated by `SaveJourney`; apply then calls `ValidateJourneyVersion` to verify the persisted canonical mappings too. WhatsApp Flow candidates also run `CompileJourneyFlow`, including its warnings and errors. One repair round receives validator errors. A still-invalid candidate remains a flagged review proposal. Malformed JSON retains the last decodable graph (or starting template) and an explicit error. Graphs over 64 KiB are left for manual editor work. Each generation/repair completion goes through existing reserve/complete accounting as `experience_generation`, using the import/extraction provider/model, capped at 10,000 output tokens each (20,000 total). The surrounding normal tool-selection chat rounds retain their existing budget and token limits. No provider call occurs in mock mode.

AI mode follows the existing `product_enquiry` journey graph and grounded AI delegation/fallback; the current editor DTO has no separate greeting/knowledge/handoff settings object. Greeting messages and handoff steps are graph nodes. Approved knowledge and AI grounding remain configured through the existing knowledge/AI boundary, not injected as new metadata by this assistant.

### Exact proposal payload examples

A small valid example using the existing blank template (a greeting-only draft; a cake order interaction should instead start from `order`):

```json
{
  "mode":"guided_questions",
  "name":"Cake welcome",
  "purpose":"Greet cake shoppers",
  "entry_keyword":"cake",
  "connection_id":null,
  "template_id":"blank",
  "graph":{
    "name":"Cake welcome","purpose":"Greet cake shoppers","category":"custom",
    "mode":"guided_questions","channel":"whatsapp","trigger":"cake","start":"end","ttl_minutes":1440,
    "steps":[{"key":"end","kind":"end","title":"Finish","text":"Welcome to our cake shop.","help":"","required":false,"locked":false,"answer_type":"","presentation":"","source":"","options":null,"max_length":0,"retry_message":"","max_retries":0,"next":"","failure":"","analytics_label":""}]
  },
  "steps":[{"key":"end","type":"end","title":"Finish","summary":"Welcome to our cake shop."}],
  "validation":{"valid":true,"errors":[],"warnings":[]}
}
```

The above is `kind: "experience_draft"`. The graph is exactly the body accepted by `PUT /v1/journey-versions/:id`. Optional graph properties follow the DTO's `omitempty` serialization, including graph connection_id when absent. Proposal connection_id is always present, including null.

`draft_experience_edit` arguments are `{journey_id,instruction}` with a UUID and nonblank instruction up to 6000 bytes. It finds the most recent editable version (draft or validated). A published-only journey returns HTTP 409 instructing the merchant to create a **New draft**. Mode/category/channel/connection stay fixed. Example `kind: "experience_edit"` payload, changing that greeting:

```json
{
  "journey_id":"11111111-1111-4111-8111-111111111111",
  "version_id":"22222222-2222-4222-8222-222222222222",
  "base_updated_at":"2026-12-02T12:00:00Z",
  "graph":{
    "name":"Cake welcome","purpose":"Greet cake shoppers","category":"custom",
    "mode":"guided_questions","channel":"whatsapp","trigger":"cake","start":"end","ttl_minutes":1440,
    "steps":[{"key":"end","kind":"end","title":"Finish","text":"Welcome! Tell our team about your cake.","help":"","required":false,"locked":false,"answer_type":"","presentation":"","source":"","options":null,"max_length":0,"retry_message":"","max_retries":0,"next":"","failure":"","analytics_label":""}]
  },
  "steps":[{"key":"end","type":"end","title":"Finish","summary":"Welcome! Tell our team about your cake."}],
  "changes":["Updated step: Finish"],
  "validation":{"valid":true,"errors":[],"warnings":[]}
}
```

The example IDs/timestamp stand for the loaded journey/version and exact server `updated_at`, not model-supplied IDs. Apply locks the version and returns 409 if its timestamp or editable status changed. Changes are computed from actual graph differences. Both kinds share the existing 24-hour expiration, audit, explicit review and atomic apply lifecycle.

### Apply, reviewer edits and navigation

Create apply calls `CreateJourney`, then `SaveJourney`, then `ValidateJourneyVersion` through a transaction-scoped bot service. Edit apply calls the same save/validate paths against the locked version. Validated is an editable draft state, not a publication. Invalid-but-saveable graphs remain drafts with errors; structural input errors rejected by the editor's save path return 400 and roll back the complete apply. An invalid graph proposal is therefore reviewable even when it requires a fresh Zidi edit before it can be saved.

Reviewer payloads may be partial or contain the original full payload. For creation, `name`, `purpose` and `entry_keyword` may change. For either kind, `steps` may omit optional, unlocked, non-start nodes by their original key; surviving outlines must match exactly. No new keys, changed graph content, IDs, base timestamps, modes, connections or templates can be injected. Removing nodes does not silently rewrite routes; remaining references are revalidated and reported. Editor changes requiring new routing should be requested as a new edit proposal. Apply always runs validation again.

Both apply results have this exact shape (within the existing `{data:{proposal,result}}` HTTP response):

```json
{"journey_id":"11111111-1111-4111-8111-111111111111","version_id":"22222222-2222-4222-8222-222222222222","valid":true,"errors":[],"warnings":[],"editor_href":"/journeys/11111111-1111-4111-8111-111111111111","actions":[{"label":"Open in Flow Studio","href":"/journeys/11111111-1111-4111-8111-111111111111"}]}
```

Errors and warnings are `{step_key?,message}`. `list_experiences` returns `{journey_id,name,mode,status,active_binding,last_edited}` rows; binding is null or the existing active binding object (connection, keyword/trigger, presentation and paused state). `list_journey_templates` returns existing `{id,name,description}` templates. Both take `{}` and require `bot.view`.

Actions now allow canonical nonzero UUID `/journeys/<uuid>` paths in addition to `/journeys`. Queries, suffix routes, external URLs and invalid IDs remain rejected. Publishing, activation, binding, provider uploads and channel-default changes are refused with a Flow Studio action, targeting the current journey when known. No such executors are registered or called by apply.

Sessions with `surface:"flow_studio"` receive a bundled-help/mode addendum and the current `/journeys` or journey page context. Omitted message page falls back to the session's page; an explicit page continues to follow navigation. Mock experience/journey/flow requests select an existing template and mode deterministically; change/edit/rename on a journey page prepares an edit that renames a message title. Mock mode uses the same permissions, validation, proposal and accounting paths.

Phase 4 tests cover tool schemas, role checks, connection ownership, unknown types, repair/flagging with a fake provider, per-round budget accounting, nonpersisting generation, draft-only apply, stale/published-only conflicts, reviewer edit limits, navigation/refusal routes, mock routing and the HTTP create/message/apply contract. No frontend changes, provider acceptance, live model evaluation or production migration execution are part of this backend delivery.
