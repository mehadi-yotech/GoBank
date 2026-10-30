-- =============================================================================
-- MIGRATION 002: Collapse flattened owner address/relationship into JSONB
--
-- Migration 001 was applied from an earlier draft that stored address and
-- relationship as individual columns. The Go repository + sqlc queries expect
-- nested JSONB objects matching the Mongo source document. Convert in place.
-- =============================================================================

ALTER TABLE stripe_account_owners
    ADD COLUMN IF NOT EXISTS address JSONB DEFAULT '{}'::jsonb,
    ADD COLUMN IF NOT EXISTS relationship JSONB DEFAULT '{}'::jsonb;

-- Copy existing flattened values into the JSONB shape the mapper reads/writes.
UPDATE stripe_account_owners
SET
    address = jsonb_strip_nulls(jsonb_build_object(
        'line1',       NULLIF(address_line1, ''),
        'line2',       NULLIF(address_line2, ''),
        'city',        NULLIF(address_city, ''),
        'state',       NULLIF(address_state, ''),
        'postal_code', NULLIF(address_postal_code, ''),
        'country',     NULLIF(address_country, '')
    )),
    relationship = jsonb_strip_nulls(jsonb_build_object(
        'director',           relationship_director,
        'representative',     relationship_representative,
        'owner',              relationship_owner,
        'executive',          relationship_executive,
        'title',              NULLIF(relationship_title, ''),
        'percent_ownership',  NULLIF(relationship_percent_ownership, '')
    ))
WHERE address = '{}'::jsonb OR relationship = '{}'::jsonb;

ALTER TABLE stripe_account_owners
    DROP COLUMN IF EXISTS address_line1,
    DROP COLUMN IF EXISTS address_line2,
    DROP COLUMN IF EXISTS address_city,
    DROP COLUMN IF EXISTS address_state,
    DROP COLUMN IF EXISTS address_postal_code,
    DROP COLUMN IF EXISTS address_country,
    DROP COLUMN IF EXISTS relationship_director,
    DROP COLUMN IF EXISTS relationship_representative,
    DROP COLUMN IF EXISTS relationship_owner,
    DROP COLUMN IF EXISTS relationship_executive,
    DROP COLUMN IF EXISTS relationship_title,
    DROP COLUMN IF EXISTS relationship_percent_ownership;
