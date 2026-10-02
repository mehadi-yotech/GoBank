-- =============================================================================
-- QUERIES: stripe_account_owners table
-- Source: global/Model/Stripe/StripeAccountModel.js (connectAccountOwnerSchema)
-- =============================================================================

-- name: GetOwnersByAccountID :many
-- Maps: getStripeAccount response — owners are part of account response
SELECT * FROM stripe_account_owners WHERE stripe_account_id = $1 ORDER BY created_at DESC;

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
    address_line1, address_line2, address_city,
    address_state, address_postal_code, address_country,
    percentage, is_main_owner, stripe_person_id, source_temp_user_id_flag,
    relationship_director, relationship_representative,
    relationship_owner, relationship_executive,
    relationship_title, relationship_percent_ownership
) VALUES (
             $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22
         ) RETURNING *;

-- name: UpdateOwner :one
-- Maps: updating owner details
UPDATE stripe_account_owners SET
                                 fname = COALESCE($2, fname),
                                 lname = COALESCE($3, lname),
                                 email = COALESCE($4, email),
                                 phone = COALESCE($5, phone),
                                 dob = COALESCE($6, dob),
                                 address_line1 = COALESCE($7, address_line1),
                                 address_line2 = COALESCE($8, address_line2),
                                 address_city = COALESCE($9, address_city),
                                 address_state = COALESCE($10, address_state),
                                 address_postal_code = COALESCE($11, address_postal_code),
                                 address_country = COALESCE($12, address_country),
                                 percentage = COALESCE($13, percentage),
                                 is_main_owner = COALESCE($14, is_main_owner),
                                 stripe_person_id = COALESCE($15, stripe_person_id),
                                 relationship_director = COALESCE($16, relationship_director),
                                 relationship_representative = COALESCE($17, relationship_representative),
                                 relationship_owner = COALESCE($18, relationship_owner),
                                 relationship_executive = COALESCE($19, relationship_executive),
                                 relationship_title = COALESCE($20, relationship_title),
                                 relationship_percent_ownership = COALESCE($21, relationship_percent_ownership),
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
