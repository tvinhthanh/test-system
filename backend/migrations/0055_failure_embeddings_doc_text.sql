-- Owned by triage (QĐ-20 week 7): the failure document itself next to its
-- vector and words, because a cross-encoder reranks text, not vectors. It
-- is the redacted document (triage.BuildFailureDocument: ≤ 2 KB, secrets
-- and emails already replaced), the same data the vector and doc_tsv were
-- made from. Purged with the vector.
--
-- Only where 0053 created the table (pgvector). Older rows get '' and are
-- left out of reranking until re-embedded.
DO $$
BEGIN
    IF to_regclass('failure_embeddings') IS NULL THEN
        RETURN;
    END IF;
    ALTER TABLE failure_embeddings ADD COLUMN doc_text text NOT NULL DEFAULT '' CHECK (octet_length(doc_text) <= 4096);
END
$$;
