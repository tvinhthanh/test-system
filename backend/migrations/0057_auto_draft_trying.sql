-- Owned by autotest: drafts are shown while they are being tried.
--
-- trying: the model's drafts are written (drafts is set, each draft's
-- "trial" filled in as its one run on the site ends); the request is not
-- finished. Before, the drafts appeared only after every try — tens of
-- minutes with a local model on a CPU.
ALTER TABLE auto_drafts
    DROP CONSTRAINT auto_drafts_status_check,
    DROP CONSTRAINT auto_drafts_check,
    DROP CONSTRAINT auto_drafts_check1,
    ADD CONSTRAINT auto_drafts_status_check CHECK (status IN ('queued', 'trying', 'done', 'error')),
    ADD CONSTRAINT auto_drafts_drafts_set CHECK ((status IN ('trying', 'done')) = (drafts IS NOT NULL)),
    ADD CONSTRAINT auto_drafts_finished CHECK ((status IN ('queued', 'trying')) = (finished_at IS NULL));
