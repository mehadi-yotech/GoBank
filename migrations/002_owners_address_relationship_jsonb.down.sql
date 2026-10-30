-- =============================================================================
-- MIGRATION 002 ROLLBACK: Expand JSONB address/relationship back to columns
-- =============================================================================

ALTER TABLE stripe_account_owners
    ADD COLUMN IF NOT EXISTS address_line1 TEXT DEFAULT '',
    ADD COLUMN IF NOT EXISTS address_line2 TEXT DEFAULT '',
    ADD COLUMN IF NOT EXISTS address_city TEXT DEFAULT '',
    ADD COLUMN IF NOT EXISTS address_state TEXT DEFAULT '',
    ADD COLUMN IF NOT EXISTS address_postal_code TEXT DEFAULT '',
    ADD COLUMN IF NOT EXISTS address_country TEXT DEFAULT '',
    ADD COLUMN IF NOT EXISTS relationship_director BOOLEAN DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS relationship_representative BOOLEAN DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS relationship_owner BOOLEAN DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS relationship_executive BOOLEAN DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS relationship_title TEXT DEFAULT '',
    ADD COLUMN IF NOT EXISTS relationship_percent_ownership TEXT DEFAULT '';

UPDATE stripe_account_owners
SET
    address_line1 = COALESCE(address->>'line1', ''),
    address_line2 = COALESCE(address->>'line2', ''),
    address_city = COALESCE(address->>'city', ''),
    address_state = COALESCE(address->>'state', ''),
    address_postal_code = COALESCE(address->>'postal_code', ''),
    address_country = COALESCE(address->>'country', ''),
    relationship_director = COALESCE((relationship->>'director')::boolean, FALSE),
    relationship_representative = COALESCE((relationship->>'representative')::boolean, FALSE),
    relationship_owner = COALESCE((relationship->>'owner')::boolean, FALSE),
    relationship_executive = COALESCE((relationship->>'executive')::boolean, FALSE),
    relationship_title = COALESCE(relationship->>'title', ''),
    relationship_percent_ownership = COALESCE(relationship->>'percent_ownership', '');

ALTER TABLE stripe_account_owners
    DROP COLUMN IF EXISTS address,
    DROP COLUMN IF EXISTS relationship;
