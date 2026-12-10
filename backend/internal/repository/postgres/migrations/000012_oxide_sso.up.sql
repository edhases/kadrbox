-- Oxide SSO identity: the PocketBase `users.id` from auth.oxideteam.pp.ua.
--
-- Nullable because every pre-SSO account is unlinked; the partial unique index
-- keeps one PocketBase identity mapped to at most one local account while
-- allowing any number of unlinked rows.
ALTER TABLE users ADD COLUMN IF NOT EXISTS oxide_id TEXT;

CREATE UNIQUE INDEX IF NOT EXISTS idx_users_oxide_id
    ON users (oxide_id) WHERE oxide_id IS NOT NULL;
