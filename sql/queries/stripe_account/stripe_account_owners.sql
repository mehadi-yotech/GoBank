-- =============================================================================
-- QUERIES: stripe_account_owners table
-- Source: global/Model/Stripe/StripeAccountModel.js (connectAccountOwnerSchema)
--
-- `address` and `relationship` are JSONB columns because the source document
-- nests both as objects. They are passed in and out as JSON, so a role added to
-- Stripe does not need a migration.
-- =============================================================================

-- name: GetOwnerByID :one
-- Maps: finding a specific owner by ID
SELECT * FROM stripe_account_owners WHERE id = $1;

-- name: GetOwnerByStripePersonID :one
-- Maps: finding owner by their Stripe person ID
SELECT * FROM stripe_account_owners WHERE stripe_person_id = $1;

-- name: InsertOwner :one
-- Maps: adding an owner to an account
INSERT INTO stripe_account_owners (
    stripe_account_id,
    fname, lname, email, phone, dob,
    address, percentage, is_main_owner,
    stripe_person_id, source_temp_user_id_flag,
    relationship
) VALUES (
             $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12
         ) RETURNING *;

-- name: UpdateOwner :one
-- Maps: updating owner details
UPDATE stripe_account_owners SET
                                 fname = COALESCE($2, fname),
                                 lname = COALESCE($3, lname),
                                 email = COALESCE($4, email),
                                 phone = COALESCE($5, phone),
                                 dob = COALESCE($6, dob),
                                 address = COALESCE($7, address),
                                 percentage = COALESCE($8, percentage),
                                 stripe_person_id = COALESCE($9, stripe_person_id),
                                 relationship = COALESCE($10, relationship),
                                 updated_at = NOW()
WHERE id = $1
    RETURNING *;

-- name: DeleteOwnerByID :one
-- Maps: removing an owner
DELETE FROM stripe_account_owners WHERE id = $1 RETURNING *;

-- name: DeleteOwnersByAccountID :exec
-- Delete all owners for an account
DELETE FROM stripe_account_owners WHERE stripe_account_id = $1;

-- name: CountOwnersByAccountID :one
-- Checks how many owners an account has
SELECT COUNT(*) FROM stripe_account_owners WHERE stripe_account_id = $1;

-- name: GetOwnersByAccountID :many
-- Maps: getStripeAccount response — owners are part of account response.
-- Main owner first, then oldest, so the primary owner is stable regardless of
-- insertion order.
SELECT * FROM stripe_account_owners WHERE stripe_account_id = $1 ORDER BY is_main_owner DESC, created_at ASC;
