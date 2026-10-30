-- =============================================================================
-- QUERIES: stripe_bank_details table
-- Source: global/Controllers/Stripe/StripeAccountController.js (createBankAccount inner fn)
-- =============================================================================

-- name: GetBankDetailsByAccountID :many
-- Maps: getStripeAccount response — bank details are part of account response
SELECT * FROM stripe_bank_details WHERE stripe_account_id = $1 ORDER BY created_at DESC;

-- name: GetBankDetailByStripeBankID :one
-- Maps: finding a specific bank detail by its Stripe external account ID
SELECT * FROM stripe_bank_details WHERE stripe_bank_account_id = $1;

-- name: GetDefaultBankDetail :one
-- Maps: finding the default bank for payouts
SELECT * FROM stripe_bank_details WHERE stripe_account_id = $1 AND is_default = true LIMIT 1;

-- name: InsertBankDetail :one
-- Maps: createNewStripeAccount (line 39-50) — creates bank detail after Stripe token creation
INSERT INTO stripe_bank_details (
    stripe_account_id, rid,
    "bankSortCode", "bankAccountNumber", account_holder_name,
    user_id, acc_country, acc_currency,
    stripe_bank_account_id, is_default, "dateAdded", status,
    metadata, available_payout_methods, bank_name
) VALUES (
             $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15
         ) RETURNING *;

-- name: UpdateBankDetail :one
-- Maps: updateStripeAccount bank edit (line 858-862)
UPDATE stripe_bank_details SET
                               "bankSortCode" = COALESCE($2, "bankSortCode"),
                               "bankAccountNumber" = COALESCE($3, "bankAccountNumber"),
                               account_holder_name = COALESCE($4, account_holder_name),
                               acc_country = COALESCE($5, acc_country),
                               acc_currency = COALESCE($6, acc_currency),
                               is_default = COALESCE($7, is_default),
                               status = COALESCE($8, status),
                               metadata = COALESCE($9, metadata),
                               bank_name = COALESCE($10, bank_name),
                               updated_at = NOW()
WHERE stripe_bank_account_id = $1
    RETURNING *;

-- name: SetAllBankDetailsNonDefault :exec
-- When setting one bank as default, unset all others first
UPDATE stripe_bank_details SET is_default = false WHERE stripe_account_id = $1;

-- name: DeleteBankDetailByStripeID :one
-- Maps: updateStripeAccount bank delete (line 856) — $pull by stripe_bank_account_id
DELETE FROM stripe_bank_details WHERE stripe_bank_account_id = $1 RETURNING *;

-- name: DeleteBankDetailsByAccountID :exec
-- Delete all bank details for an account (cascade handles this, but explicit for clarity)
DELETE FROM stripe_bank_details WHERE stripe_account_id = $1;

-- name: CountBankDetailsByAccountID :one
-- Checks how many bank accounts an account has
SELECT COUNT(*) FROM stripe_bank_details WHERE stripe_account_id = $1;

-- name: GetBankDetailByID :one
-- Maps: updating or fetching a bank detail by its primary key
SELECT * FROM stripe_bank_details WHERE id = $1;
