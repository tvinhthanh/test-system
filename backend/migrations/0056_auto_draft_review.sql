-- Owned by autotest: what an AI draft request could not offer, and whether
-- each draft is tried once on the site before it is shown.
--
-- rejected: [{title, reason}] — cases the model wrote that cannot run (a
-- step that is not well formed, an element not on the page read, no check),
-- after one more turn in which the model was told why. Shown to the tester
-- so fewer drafts than asked for is explained. Model output about an
-- untrusted page: text only.
-- try_drafts: asked for by the tester; each draft's "trial" in drafts then
-- says how its one run went.
ALTER TABLE auto_drafts
    ADD COLUMN rejected   jsonb   NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(rejected) = 'array' AND octet_length(rejected::text) <= 65536),
    ADD COLUMN try_drafts boolean NOT NULL DEFAULT false;
