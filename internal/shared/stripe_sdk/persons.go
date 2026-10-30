package stripe_sdk

import (
	"context"

	"github.com/stripe/stripe-go/v87"
)

// CreatePerson creates a person on a Connected account. The accountID is
// injected into the request path; callers must not set params.Account.
func (c *Client) CreatePerson(ctx context.Context, accountID string, params *stripe.PersonCreateParams) (*stripe.Person, error) {
	if params == nil {
		params = &stripe.PersonCreateParams{}
	}
	params.Account = stripe.String(accountID)
	person, err := c.sc.V1Persons.Create(ctx, params)
	return person, mapError(err)
}

// UpdatePerson updates a person on a Connected account. The accountID is
// injected into the request path; callers must not set params.Account.
func (c *Client) UpdatePerson(ctx context.Context, accountID, personID string, params *stripe.PersonUpdateParams) (*stripe.Person, error) {
	if params == nil {
		params = &stripe.PersonUpdateParams{}
	}
	params.Account = stripe.String(accountID)
	person, err := c.sc.V1Persons.Update(ctx, personID, params)
	return person, mapError(err)
}
