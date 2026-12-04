-- Document knowledge with self-hosted embeddings (Ollama nomic-embed-text, 768
-- dimensions). Existing vectors were produced by a placeholder provider and
-- are discarded; the API backfill re-embeds every active entry.

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_available_extensions WHERE name = 'vector') THEN
        CREATE EXTENSION IF NOT EXISTS vector;
    END IF;
EXCEPTION
    WHEN undefined_file OR insufficient_privilege THEN
        RAISE NOTICE 'pgvector is not available; knowledge vectors stay in a TEXT column and are scored in the API';
END $$;

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'vector') THEN
        EXECUTE 'DROP INDEX IF EXISTS idx_merchant_knowledge_embedding_vector';
        EXECUTE 'ALTER TABLE merchant_knowledge_entries ALTER COLUMN embedding TYPE vector(768) USING NULL';
        EXECUTE $ddl$
            CREATE INDEX IF NOT EXISTS idx_merchant_knowledge_embedding_vector
                ON merchant_knowledge_entries
                USING hnsw (embedding vector_cosine_ops)
                WHERE status = 'active' AND embedding_status = 'ready' AND embedding IS NOT NULL
        $ddl$;
    ELSE
        UPDATE merchant_knowledge_entries SET embedding = NULL WHERE embedding IS NOT NULL;
    END IF;
END $$;

-- Re-embed with the real model. An empty hash marks "not embedded yet"; the
-- batch job stores the real hash when it saves the vector.
UPDATE merchant_knowledge_entries
SET embedding_content_hash = '',
    embedding_error = '',
    embedded_at = NULL,
    embedding_model = '',
    embedding_status = CASE WHEN embedding_status = 'disabled' THEN 'disabled' ELSE 'pending' END;

-- Duplicate-upload detection.
ALTER TABLE merchant_document_sources
    ADD COLUMN IF NOT EXISTS content_sha256 TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_document_sources_org_sha256
    ON merchant_document_sources(organization_id, content_sha256)
    WHERE content_sha256 <> '';

-- The batch embedding job selects pending entries per organization.
CREATE INDEX IF NOT EXISTS idx_merchant_knowledge_embedding_pending
    ON merchant_knowledge_entries(organization_id, updated_at)
    WHERE status = 'active' AND embedding_status = 'pending';
