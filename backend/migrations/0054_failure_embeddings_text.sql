-- Owned by triage (QĐ-20 week 6, ADR-002 §2.1): the failure document's
-- words next to its vector, for the full-text half of hybrid retrieval
-- (vector + full-text, fused by reciprocal rank). The 'simple' parser: no
-- stemming and no stop words — error text is code and identifiers in any
-- language, and "checkout-btn" must stay findable as written.
--
-- Only where 0053 created the table (pgvector). Rows written before this
-- migration get an empty document and rank last on text until re-embedded.
DO $$
BEGIN
    IF to_regclass('failure_embeddings') IS NULL THEN
        RETURN;
    END IF;
    ALTER TABLE failure_embeddings ADD COLUMN doc_tsv tsvector NOT NULL DEFAULT ''::tsvector;
    CREATE INDEX failure_embeddings_doc_tsv ON failure_embeddings USING gin (doc_tsv);
END
$$;
