package stripe_sdk

import (
	"context"

	"github.com/stripe/stripe-go/v87"
)

// CreateAccount creates a v1 Connected account.
//
// Params are the raw stripe-go parameters; the caller is responsible for
// populating them (controller, capabilities, business profile, etc.).
func (c *Client) CreateAccount(ctx context.Context, params *stripe.AccountCreateParams) (*stripe.Account, error) {
	account, err := c.sc.V1Accounts.Create(ctx, params)
	return account, mapError(err)
}

// UpdateAccount updates an existing v1 Connected account.
func (c *Client) UpdateAccount(ctx context.Context, accountID string, params *stripe.AccountUpdateParams) (*stripe.Account, error) {
	if params == nil {
		params = &stripe.AccountUpdateParams{}
	}
	account, err := c.sc.V1Accounts.Update(ctx, accountID, params)
	return account, mapError(err)
}

// RetrieveAccount fetches a v1 Connected account by ID.
func (c *Client) RetrieveAccount(ctx context.Context, accountID string, params *stripe.AccountRetrieveParams) (*stripe.Account, error) {
	if params == nil {
		params = &stripe.AccountRetrieveParams{}
	}
	account, err := c.sc.V1Accounts.GetByID(ctx, accountID, params)
	return account, mapError(err)
}
