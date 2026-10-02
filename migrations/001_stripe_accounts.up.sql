-- =============================================================================
-- MIGRATION 001: Stripe Accounts Module
-- Tables: stripe_accounts, stripe_bank_details, stripe_account_owners
-- Source: global/Model/Stripe/StripeAccountModel.js
-- =============================================================================

-- ==========================================================================
-- TABLE 1: stripe_accounts (main table)
-- Maps: StripeConnectAccountSchema (line 310)
-- Collection: stripe_account
-- ==========================================================================
CREATE TABLE stripe_accounts (
    -- ---- Identifiers (lines 312-317) ----
                                 id                          TEXT PRIMARY KEY,                -- _id in MongoDB (Stripe account ID like acct_xxx)
                                 account_id                  TEXT UNIQUE NOT NULL,            -- account_id (indexed)
                                 rid                         TEXT,                            -- rid (business/restaurant ID, indexed)
                                 user_id                     TEXT,
                                 wallet_id                   TEXT,

    -- ---- Stripe V2 Data (line 320) ----
    -- stripeData: StripeAccountV2Schema → entire nested blob as JSONB
                                 stripe_data                 JSONB DEFAULT '{}',

    -- ---- Application-specific settings & flags (lines 323-336) ----
                                 account_type                TEXT,                            -- encrypted account_holder_type
                                 app_charge                  TEXT,
                                 app_charge_type             TEXT,
                                 app_percentage              TEXT,
                                 app_sms_price               TEXT,
                                 charity_account             JSONB DEFAULT '[]',              -- Array → JSONB
                                 multiseller_account         JSONB DEFAULT '[]',              -- Array → JSONB
                                 is_charity_enable           TEXT,
                                 pay_interval                TEXT,
                                 use_points                  TEXT,
                                 sms_confirmation            TEXT,
                                 secret_key                  TEXT,
                                 publish_key                 TEXT,
                                 invoice_account_number      TEXT,
                                 deleted                     BOOLEAN DEFAULT FALSE,

    -- ---- Business settings (lines 340-356) ----
                                 mcc                         TEXT,
                                 b_address                   TEXT,
                                 b_city                      TEXT,
                                 b_email                     TEXT,
                                 b_phone                     TEXT,
                                 b_postcode                  TEXT,
                                 b_state                     TEXT,
                                 b_url                       TEXT,
                                 business_name               TEXT,
                                 legal_business_name         TEXT,
                                 business_tax_id             TEXT,
                                 business_vat_id             TEXT,
                                 short_desc                  TEXT,
                                 business_url                TEXT,
                                 support_email               TEXT,
                                 support_phone               TEXT,
                                 business_type               TEXT,

    -- ---- Company settings (lines 358-367) ----
                                 company_number              TEXT,
                                 connect_acc_type            TEXT,
                                 country                     TEXT,
                                 created_date                TEXT,
                                 delay_days                  TEXT,
                                 full_desc                   TEXT,
                                 id_document                 TEXT,
                                 monthly_anchor              TEXT,
                                 vat_number                  TEXT,
                                 vat_tax                     TEXT,

    -- ---- Personal/individual settings (lines 373-383) ----
    -- owners → separate table stripe_account_owners
                                 dob                         TEXT,                            -- encrypted
                                 first_name                  TEXT,
                                 last_name                   TEXT,
                                 is_personal_id_verify       TEXT,
                                 p_address                   TEXT,
                                 p_city                      TEXT,
                                 p_postcode                  TEXT,
                                 p_state                     TEXT,
                                 personal_id                 TEXT,
                                 stripe_personal_file_id     TEXT,
                                 weekly_anchor               TEXT,

    -- ---- User provided bank details (lines 385-390) ----
    -- stripe_bank_details → separate table stripe_bank_details
                                 iban_number                 TEXT,
                                 swift_code                  TEXT,

    -- ---- Core Stripe fields (lines 391-401) ----
                                 type                        TEXT,                            -- "custom"
                                 name                        TEXT,
                                 legal_entity                JSONB DEFAULT '{}',              -- Object → JSONB
                                 ip                          TEXT,
                                 date                        BIGINT,                          -- Number → BIGINT (unix timestamp)

    -- ---- Stripe sync unpacked keys (lines 397-401) ----
                                 transfers                   TEXT,
                                 card_payments               TEXT,
                                 rejected                    TEXT,
                                 status                      TEXT,                            -- 'active', 'pending', 'rejected'
                                 updated_date                TEXT,

    -- ---- Tracking & Logging (lines 406-408) ----
                                 webhook_events_logs         JSONB DEFAULT '[]',              -- Array → JSONB
                                 connect_account_persons     JSONB DEFAULT '[]',              -- Array → JSONB
                                 activity_logs               JSONB DEFAULT '[]',              -- Array → JSONB

    -- ---- UI/UX Helper Fields (lines 411-418) ----
                                 formatted_requirements      JSONB DEFAULT '[]',              -- [{stripe_field, local_field, field_type, label, description, group}]

    -- ---- Statement & onboarding (lines 419-429) ----
                                 statement_descriptor        TEXT DEFAULT '',
                                 onboarding_source           TEXT DEFAULT NULL,

    -- ---- Post-activation automation state machine (lines 432-435) ----
                                 post_activation_setup       JSONB DEFAULT '{}',

    -- ---- Timestamps (line 438) ----
                                 created_at                  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
                                 updated_at                  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- ---- Indexes (lines 442-462) ----
-- Index on account_id (line 313)
CREATE INDEX idx_stripe_accounts_account_id ON stripe_accounts (account_id);

-- Index on rid (line 314)
CREATE INDEX idx_stripe_accounts_rid ON stripe_accounts (rid);

-- Composite index for webhook handling (lines 446-449)
CREATE INDEX idx_stripe_accounts_webhook_event
    ON stripe_accounts USING GIN (webhook_events_logs);

-- Index on id field (line 462)
CREATE INDEX idx_stripe_accounts_stripe_id ON stripe_accounts (id);

-- Status index for filtering
CREATE INDEX idx_stripe_accounts_status ON stripe_accounts (status);

-- GIN index on legal_entity for JSONB queries
CREATE INDEX idx_stripe_accounts_legal_entity
    ON stripe_accounts USING GIN (legal_entity);

-- ==========================================================================
-- TABLE 2: stripe_bank_details (child of stripe_accounts)
-- Maps: bankDetailsSubSchema (line 212) embedded in stripe_bank_details array
-- ==========================================================================
CREATE TABLE stripe_bank_details (
                                     id                          BIGSERIAL PRIMARY KEY,
                                     stripe_account_id           TEXT NOT NULL REFERENCES stripe_accounts(account_id) ON DELETE CASCADE,

    -- ---- Bank fields (lines 213-226) ----
                                     rid                         TEXT,
                                     bank_sort_code              TEXT,                            -- encrypted
                                     bank_account_number         TEXT,                            -- encrypted
                                     account_holder_name         TEXT,                            -- encrypted
                                     user_id                     TEXT,                            -- ObjectId in Mongo → TEXT in Postgres
                                     acc_country                 TEXT NOT NULL,
                                     acc_currency                TEXT NOT NULL DEFAULT 'GBP',
                                     stripe_bank_account_id      TEXT,                            -- Stripe external account ID
                                     is_default                  BOOLEAN DEFAULT FALSE,
                                     date_added                  TEXT,
                                     status                      TEXT,
                                     metadata                    JSONB DEFAULT '{}',              -- Mixed → JSONB
                                     available_payout_methods    JSONB DEFAULT '[]',              -- Array → JSONB
                                     bank_name                   TEXT,

    -- ---- Timestamps ----
                                     created_at                  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
                                     updated_at                  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- ---- Indexes ----
-- Composite index matching Mongo: account_id + stripe_bank_account_id (lines 457-460)
CREATE UNIQUE INDEX idx_bank_details_account_stripe_id
    ON stripe_bank_details (stripe_account_id, stripe_bank_account_id);

-- Index on stripe_bank_account_id for lookups by Stripe ID
CREATE INDEX idx_bank_details_stripe_id
    ON stripe_bank_details (stripe_bank_account_id);

-- ==========================================================================
-- TABLE 3: stripe_account_owners (child of stripe_accounts)
-- Maps: connectAccountOwnerSchema (line 232) embedded in owners array
-- ==========================================================================
CREATE TABLE stripe_account_owners (
                                       id                          BIGSERIAL PRIMARY KEY,
                                       stripe_account_id           TEXT NOT NULL REFERENCES stripe_accounts(account_id) ON DELETE CASCADE,

    -- ---- Personal info (lines 233-237) ----
                                       fname                       TEXT DEFAULT '',
                                       lname                       TEXT DEFAULT '',
                                       email                       TEXT DEFAULT '',
                                       phone                       TEXT DEFAULT '',
                                       dob                         TEXT DEFAULT '',                 -- encrypted

    -- ---- Address (lines 238-245) ----
                                       address_line1               TEXT DEFAULT '',
                                       address_line2               TEXT DEFAULT '',
                                       address_city                TEXT DEFAULT '',
                                       address_state               TEXT DEFAULT '',
                                       address_postal_code         TEXT DEFAULT '',
                                       address_country             TEXT DEFAULT '',

    -- ---- Ownership info (lines 246-249) ----
                                       percentage                  TEXT DEFAULT '',
                                       is_main_owner               BOOLEAN DEFAULT FALSE,
                                       stripe_person_id            TEXT DEFAULT '',
                                       source_temp_user_id_flag    TEXT DEFAULT '',

    -- ---- Relationship (lines 250-257) ----
                                       relationship_director       BOOLEAN DEFAULT FALSE,
                                       relationship_representative BOOLEAN DEFAULT FALSE,
                                       relationship_owner          BOOLEAN DEFAULT FALSE,
                                       relationship_executive      BOOLEAN DEFAULT FALSE,
                                       relationship_title          TEXT DEFAULT '',
                                       relationship_percent_ownership TEXT DEFAULT '',

    -- ---- Timestamps ----
                                       created_at                  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
                                       updated_at                  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- ---- Indexes ----
-- Index on stripe_account_id for fast lookups
CREATE INDEX idx_owners_account_id
    ON stripe_account_owners (stripe_account_id);

-- Index on stripe_person_id for Stripe person lookups
CREATE INDEX idx_owners_stripe_person_id
    ON stripe_account_owners (stripe_person_id);

-- Composite index to prevent duplicate persons (lines 452-454)
CREATE UNIQUE INDEX idx_owners_account_person
    ON stripe_account_owners (stripe_account_id, stripe_person_id)
    WHERE stripe_person_id != '';
