-- Owned by triage (QĐ-20, docs/adr-002-ai-engine.md §2.1–2.2): one vector
-- per failed result and embedding model, for "this failure looks like
-- those" by meaning rather than by identical error text.
--
-- Only where Postgres has pgvector (deploy/postgres builds it into the
-- compose image). Elsewhere — a developer's own Postgres — the table is not
-- created, EMBED=on refuses to start, and everything else works as before.
-- Like pg_trgm (0004), the extension lives in public and is always named
-- with its schema, because tests pin search_path to a schema of their own.
--
-- No ANN index yet: a query reads one project's vectors of one model (the
-- btree below), an exact scan. HNSW comes when a measurement on a real
-- project says the scan is too slow — and then per model, since an index
-- needs a fixed dimension and the column does not have one.
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_available_extensions WHERE name = 'vector') THEN
        RAISE NOTICE 'pgvector is not installed: failure_embeddings not created (EMBED=on will refuse to start)';
        RETURN;
    END IF;
    CREATE EXTENSION IF NOT EXISTS vector WITH SCHEMA public;
    CREATE TABLE failure_embeddings (
        project_id     uuid NOT NULL,
        test_result_id uuid NOT NULL,
        model          text NOT NULL CHECK (length(model) BETWEEN 1 AND 200),
        dim            integer NOT NULL CHECK (dim BETWEEN 1 AND 4096),
        doc_sha256     text NOT NULL CHECK (length(doc_sha256) = 64),
        embedding      public.vector NOT NULL CHECK (public.vector_dims(embedding) = dim),
        created_at     timestamptz NOT NULL DEFAULT now(),
        PRIMARY KEY (project_id, test_result_id, model)
    );
    CREATE INDEX failure_embeddings_project_model ON failure_embeddings (project_id, model, dim);
END
$$;
