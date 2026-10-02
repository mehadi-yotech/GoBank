-- =============================================================================
-- MIGRATION 001 ROLLBACK: Stripe Accounts Module
-- Drop order: children first, then parent
-- =============================================================================

-- Drop child tables first (they reference stripe_accounts)
DROP TABLE IF EXISTS stripe_account_owners;
DROP TABLE IF EXISTS stripe_bank_details;

-- Drop main table
DROP TABLE IF EXISTS stripe_accounts;
