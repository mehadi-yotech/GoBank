-- =============================================================================
-- QUERIES: stripe_accounts table
-- Source: global/Controllers/Stripe/StripeAccountController.js
-- =============================================================================

-- name: GetStripeAccountByAccountID :one
-- Maps: getStripeAccount (line 449) — StripeAccount.findOne({ account_id })
SELECT * FROM stripe_accounts WHERE account_id = $1;

-- name: GetStripeAccountByID :one
-- Maps: getStripeAccount (line 449) — also used when ID is MongoDB _id
SELECT * FROM stripe_accounts WHERE id = $1;

-- name: GetStripeAccounts :many
-- Maps: getStripeAccounts (line 398) — StripeAccount.find({}).sort({_id:-1})
-- When query is empty: returns all. When query provided: searches account_id, business_name, rid
SELECT * FROM stripe_accounts
WHERE ($1::text = ''
    OR account_id ILIKE '%' || $1 || '%'
    OR business_name ILIKE '%' || $1 || '%'
    OR rid ILIKE '%' || $1 || '%')
ORDER BY created_at DESC
    LIMIT $2 OFFSET $3;

-- name: GetStripeAccountsCount :one
-- Maps: getStripeAccounts (line 398) — total count for pagination
SELECT COUNT(*) FROM stripe_accounts
WHERE ($1::text = ''
    OR account_id ILIKE '%' || $1 || '%'
    OR business_name ILIKE '%' || $1 || '%'
    OR rid ILIKE '%' || $1 || '%');

-- name: GetStripeAccountsByRID :many
-- Maps: getStripeAccountByRid (line 566) — StripeAccount.find({ rid })
SELECT * FROM stripe_accounts WHERE rid = $1 ORDER BY created_at DESC;

-- name: GetActiveStripeAccountByRID :one
-- Maps: getActiveStripeAccount (line 523) — looks up business by rid, then finds active account
-- NOTE: This query assumes a businesses table exists with sn and stripe_account_id columns.
-- If businesses table is not yet migrated, this query can be split into two calls in the service layer.
SELECT sa.*
FROM stripe_accounts sa
WHERE sa.account_id = $1 AND sa.status = 'active';

-- name: SearchStripeAccountsByQuery :many
-- Maps: getStripeAccountByQuery (line 710) — StripeAccount.find(req.body)
-- Dynamic query: builds WHERE from a JSONB filter object
-- The JSONB object has keys matching column names with values to match
SELECT * FROM stripe_accounts
WHERE ($1::jsonb IS NULL OR stripe_accounts @> $1::jsonb)
ORDER BY created_at DESC;

-- name: InsertStripeAccount :one
-- Maps: createNewStripeAccount (line 115) — new StripeAccount(details).save()
-- Also maps: saveStripeAccount (line 380)
INSERT INTO stripe_accounts (
    id, account_id, rid, user_id, wallet_id,
    account_type, app_charge, app_charge_type, app_percentage, app_sms_price,
    charity_account, multiseller_account, is_charity_enable,
    pay_interval, use_points, sms_confirmation,
    secret_key, publish_key, invoice_account_number, deleted,
    mcc, b_address, b_city, b_email, b_phone, b_postcode, b_state, b_url,
    business_name, legal_business_name, business_tax_id, business_vat_id,
    short_desc, business_url, support_email, support_phone, business_type,
    company_number, connect_acc_type, country, created_date, delay_days,
    full_desc, id_document, monthly_anchor, vat_number, vat_tax,
    dob, first_name, last_name, is_personal_id_verify,
    p_address, p_city, p_postcode, p_state, personal_id,
    stripe_personal_file_id, weekly_anchor,
    iban_number, swift_code,
    type, name, legal_entity, ip, date,
    transfers, card_payments, rejected, status, updated_date,
    webhook_events_logs, connect_account_persons, activity_logs,
    formatted_requirements, statement_descriptor, onboarding_source,
    post_activation_setup, stripe_data
) VALUES (
             $1, $2, $3, $4, $5,
             $6, $7, $8, $9, $10,
             $11, $12, $13,
             $14, $15, $16,
             $17, $18, $19, $20,
             $21, $22, $23, $24, $25, $26, $27, $28,
             $29, $30, $31, $32,
             $33, $34, $35, $36, $37,
             $38, $39, $40, $41, $42,
             $43, $44, $45, $46, $47,
             $48, $49, $50, $51,
             $52, $53, $54, $55, $56,
             $57, $58,
             $59, $60,
             $61, $62, $63, $64, $65,
             $66, $67, $68, $69, $70,
             $71, $72, $73,
             $74, $75, $76,
             $77, $78
         ) RETURNING *;

-- name: UpdateStripeAccount :one
-- Maps: updateStripeAccount (line 849) — StripeAccount.findOneAndUpdate(query, updateObj)
-- Updates non-null fields on the account
UPDATE stripe_accounts SET
                           account_type = COALESCE($2, account_type),
                           app_charge = COALESCE($3, app_charge),
                           app_charge_type = COALESCE($4, app_charge_type),
                           app_percentage = COALESCE($5, app_percentage),
                           app_sms_price = COALESCE($6, app_sms_price),
                           is_charity_enable = COALESCE($7, is_charity_enable),
                           pay_interval = COALESCE($8, pay_interval),
                           use_points = COALESCE($9, use_points),
                           sms_confirmation = COALESCE($10, sms_confirmation),
                           secret_key = COALESCE($11, secret_key),
                           publish_key = COALESCE($12, publish_key),
                           invoice_account_number = COALESCE($13, invoice_account_number),
                           deleted = COALESCE($14, deleted),
                           mcc = COALESCE($15, mcc),
                           b_address = COALESCE($16, b_address),
                           b_city = COALESCE($17, b_city),
                           b_email = COALESCE($18, b_email),
                           b_phone = COALESCE($19, b_phone),
                           b_postcode = COALESCE($20, b_postcode),
                           b_state = COALESCE($21, b_state),
                           b_url = COALESCE($22, b_url),
                           business_name = COALESCE($23, business_name),
                           legal_business_name = COALESCE($24, legal_business_name),
                           business_tax_id = COALESCE($25, business_tax_id),
                           business_vat_id = COALESCE($26, business_vat_id),
                           short_desc = COALESCE($27, short_desc),
                           business_url = COALESCE($28, business_url),
                           support_email = COALESCE($29, support_email),
                           support_phone = COALESCE($30, support_phone),
                           business_type = COALESCE($31, business_type),
                           company_number = COALESCE($32, company_number),
                           connect_acc_type = COALESCE($33, connect_acc_type),
                           country = COALESCE($34, country),
                           delay_days = COALESCE($35, delay_days),
                           full_desc = COALESCE($36, full_desc),
                           id_document = COALESCE($37, id_document),
                           monthly_anchor = COALESCE($38, monthly_anchor),
                           vat_number = COALESCE($39, vat_number),
                           vat_tax = COALESCE($40, vat_tax),
                           dob = COALESCE($41, dob),
                           first_name = COALESCE($42, first_name),
                           last_name = COALESCE($43, last_name),
                           is_personal_id_verify = COALESCE($44, is_personal_id_verify),
                           p_address = COALESCE($45, p_address),
                           p_city = COALESCE($46, p_city),
                           p_postcode = COALESCE($47, p_postcode),
                           p_state = COALESCE($48, p_state),
                           personal_id = COALESCE($49, personal_id),
                           stripe_personal_file_id = COALESCE($50, stripe_personal_file_id),
                           weekly_anchor = COALESCE($51, weekly_anchor),
                           iban_number = COALESCE($52, iban_number),
                           swift_code = COALESCE($53, swift_code),
                           type = COALESCE($54, type),
                           name = COALESCE($55, name),
                           legal_entity = COALESCE($56, legal_entity),
                           ip = COALESCE($57, ip),
                           date = COALESCE($58, date),
                           transfers = COALESCE($59, transfers),
                           card_payments = COALESCE($60, card_payments),
                           rejected = COALESCE($61, rejected),
                           status = COALESCE($62, status),
                           updated_date = COALESCE($63, updated_date),
                           statement_descriptor = COALESCE($64, statement_descriptor),
                           onboarding_source = COALESCE($65, onboarding_source),
                           updated_at = NOW()
WHERE id = $1
    RETURNING *;

-- name: UpdateStripeAccountStatus :one
-- Maps: webhook handler updates — status changes from Stripe webhooks
UPDATE stripe_accounts SET
                           status = $2,
                           updated_at = NOW()
WHERE account_id = $1
    RETURNING *;

-- name: AppendWebhookEventLog :one
-- Maps: webhook processing — appends to webhook_events_logs JSONB array
--
-- Idempotent by event id: Stripe retries a webhook until it gets a 2xx, so the
-- same event arrives repeatedly. Appending unconditionally duplicated entries
-- and re-ran the side effects each time. The NOT EXISTS guard makes a repeat
-- delivery a no-op.
--
-- The log is trimmed to the newest 250 entries. It previously grew without
-- bound, and because the whole array is rewritten on every append the column
-- got slower to update until it became a practical denial of service.
--
-- `updated_at` is only touched when an entry is actually added, so a retried
-- webhook no longer makes the row look freshly modified.
UPDATE stripe_accounts SET
                           webhook_events_logs = (
                               SELECT CASE
                                          -- Keep the newest 250 entries, in arrival order.
                                          WHEN jsonb_array_length(combined) <= 250 THEN combined
                                          ELSE (
                                              SELECT jsonb_agg(value ORDER BY ord)
                                              FROM jsonb_array_elements(combined) WITH ORDINALITY AS t(value, ord)
                                              WHERE ord > jsonb_array_length(combined) - 250
                                          )
                                      END
                               FROM (
                                   SELECT COALESCE(webhook_events_logs, '[]'::jsonb)
                                          || jsonb_build_array($2::jsonb) AS combined
                               ) AS staged
                           ),
                           updated_at = NOW()
WHERE account_id = $1
    -- Skip the update entirely for a duplicate delivery.
    AND NOT EXISTS (
        SELECT 1
        FROM jsonb_array_elements(COALESCE(webhook_events_logs, '[]'::jsonb)) AS elem
        WHERE elem->>'event_id' = $2::jsonb->>'event_id'
    )
    RETURNING *;

-- name: AppendActivityLog :one
-- Maps: various operations that log activity
UPDATE stripe_accounts SET
                           activity_logs = CASE
                                               WHEN activity_logs IS NULL THEN jsonb_build_array($2::jsonb)
                                               ELSE activity_logs || jsonb_build_array($2::jsonb)
                               END,
                           updated_at = NOW()
WHERE account_id = $1
    RETURNING *;

-- name: AppendConnectAccountPerson :one
-- Maps: person tracking — appends to connect_account_persons JSONB array
UPDATE stripe_accounts SET
                           connect_account_persons = CASE
                                                         WHEN connect_account_persons IS NULL THEN jsonb_build_array($2::jsonb)
                                                         ELSE connect_account_persons || jsonb_build_array($2::jsonb)
                               END,
                           updated_at = NOW()
WHERE account_id = $1
    RETURNING *;

-- name: UpdatePostActivationSetup :one
-- Maps: post-activation state machine updates
UPDATE stripe_accounts SET
    post_activation_setup = $2::jsonb,
    updated_at = NOW()
WHERE account_id = $1
    RETURNING *;

-- name: UpdateStripeData :one
-- Maps: webhook sync — updates the stripeData JSONB column
UPDATE stripe_accounts SET
    stripe_data = $2::jsonb,
    updated_at = NOW()
WHERE account_id = $1
    RETURNING *;

-- name: DeleteStripeAccountByAccountID :one
-- Maps: deleteStripeAccount (line 981) — StripeAccount.findOneAndDelete({ account_id })
DELETE FROM stripe_accounts WHERE account_id = $1 RETURNING *;

-- name: CountStripeAccountsByRID :one
-- Counts accounts for a given rid
SELECT COUNT(*) FROM stripe_accounts WHERE rid = $1;

-- name: GetAccountsByStatus :many
-- Gets all accounts with a specific status (used for background jobs)
SELECT * FROM stripe_accounts WHERE status = $1 ORDER BY created_at DESC LIMIT $2 OFFSET $3;

-- name: AccountExistsByAccountID :one
-- Exact-match existence check used to make account creation idempotent.
--
-- GetStripeAccountsCount cannot serve this: it performs an ILIKE '%' || $1 || '%'
-- search, so "acct_1" would also match "acct_10" and report a false positive.
SELECT EXISTS (
    SELECT 1 FROM stripe_accounts WHERE account_id = $1
);

-- name: GetStripeAccountByRid :one
-- Maps: looking up an account by the legacy rid (request id) during onboarding.
--
-- Deliberately filters on `deleted = false` rather than a status value. The
-- pre-existing GetActiveStripeAccountByRID checks `status = 'active'`, but
-- "active" is not a Stripe account status: the column holds values such as
-- complete, restricted or details_submitted. Deletion is tracked separately by
-- the `deleted` flag, so that predicate could only ever match a manually
-- corrupted row.
SELECT * FROM stripe_accounts
WHERE rid = $1
  AND COALESCE(deleted, FALSE) = FALSE
LIMIT 1;
