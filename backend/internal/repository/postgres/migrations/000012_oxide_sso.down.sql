-- Reverts 000012. Dropping the column loses the SSO link only; the local
-- accounts themselves are untouched.
DROP INDEX IF EXISTS idx_users_oxide_id;
ALTER TABLE users DROP COLUMN IF EXISTS oxide_id;
