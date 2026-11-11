package mongo

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	mongodriver "go.mongodb.org/mongo-driver/v2/mongo"

	"GoBank/internal/modules/stripe_account/domain"
	sharedmongo "GoBank/internal/shared/mongo"
)

const collStripeAccounts = "stripe_account"

// AccountRepository stores account aggregates in MongoDB, matching the legacy
// document collection used by the Node service.
type AccountRepository struct {
	client *sharedmongo.Client
	crypto domain.CryptoPort
}

var _ domain.AccountRepository = (*AccountRepository)(nil)

func NewAccountRepository(client *sharedmongo.Client, crypto domain.CryptoPort) *AccountRepository {
	return &AccountRepository{client: client, crypto: crypto}
}

func (r *AccountRepository) Create(ctx context.Context, account *domain.Account) error {
	if len(account.StripeConnectPersons) == 0 && len(account.ConnectAccountPersons) > 0 {
		account.StripeConnectPersons = make([]domain.StripeConnectPerson, 0, len(account.ConnectAccountPersons))
		for _, person := range account.ConnectAccountPersons {
			account.StripeConnectPersons = append(account.StripeConnectPersons, domain.StripeConnectPerson{
				ID:        person.StripePersonID,
				Phone:     person.Phone,
				GivenName: person.FirstName,
				Surname:   person.LastName,
			})
		}
	}
	if account.ID == "" { account.ID = account.AccountID }
	if account.AccountID == "" { account.AccountID = account.ID }
	if account.CreatedAt.IsZero() { account.CreatedAt = account.UpdatedAt }
	if account.UpdatedAt.IsZero() { account.UpdatedAt = account.CreatedAt }
	if r.crypto != nil {
		var err error
		if account.Dob, err = r.crypto.EncryptIfPlaintext(account.Dob); err != nil { return fmt.Errorf("mongo: encrypt account dob: %w", err) }
		if account.AccountType, err = r.crypto.EncryptIfPlaintext(account.AccountType); err != nil { return fmt.Errorf("mongo: encrypt account type: %w", err) }
	}
	_, err := r.client.Collection(collStripeAccounts).InsertOne(ctx, account)
	if err != nil { return fmt.Errorf("mongo: insert stripe account: %w", err) }
	return nil
}

func (r *AccountRepository) AddOwner(ctx context.Context, owner *domain.Owner) error {
	if r.crypto != nil {
		var err error
		if owner.Dob, err = r.crypto.EncryptIfPlaintext(owner.Dob); err != nil { return fmt.Errorf("mongo: encrypt owner dob: %w", err) }
	}
	_, err := r.client.Collection(collStripeAccounts).UpdateOne(ctx,
		bson.M{"_id": owner.StripeAccountID}, bson.M{"$push": bson.M{"owners": owner}})
	if err != nil { return fmt.Errorf("mongo: add account owner: %w", err) }
	return nil
}

func (r *AccountRepository) CreateBankDetail(ctx context.Context, detail *domain.BankDetail) error {
	if r.crypto != nil {
		var err error
		if detail.SortCode, err = r.crypto.EncryptIfPlaintext(detail.SortCode); err != nil { return fmt.Errorf("mongo: encrypt sort code: %w", err) }
		if detail.AccountNumber, err = r.crypto.EncryptIfPlaintext(detail.AccountNumber); err != nil { return fmt.Errorf("mongo: encrypt account number: %w", err) }
		if detail.AccountHolderName, err = r.crypto.EncryptIfPlaintext(detail.AccountHolderName); err != nil { return fmt.Errorf("mongo: encrypt account holder: %w", err) }
	}
	_, err := r.client.Collection(collStripeAccounts).UpdateOne(ctx,
		bson.M{"_id": detail.StripeAccountID}, bson.M{"$push": bson.M{"bank_details": detail}})
	if err != nil { return fmt.Errorf("mongo: add bank detail: %w", err) }
	return nil
}

func (r *AccountRepository) AppendActivityLog(ctx context.Context, accountID string, entry *domain.ActivityLogEntry) error {
	res, err := r.client.Collection(collStripeAccounts).UpdateOne(ctx,
		bson.M{"_id": accountID}, bson.M{"$push": bson.M{"activity_logs": entry}})
	if err != nil { return fmt.Errorf("mongo: append activity log: %w", err) }
	if res.MatchedCount == 0 { return domain.ErrNotFound }
	return nil
}

func (r *AccountRepository) FindAccountWithOwners(ctx context.Context, accountID string) (*domain.Account, []domain.Owner, error) {
	var account domain.Account
	err := r.client.Collection(collStripeAccounts).FindOne(ctx, bson.M{"_id": accountID}).Decode(&account)
	if err != nil {
		if errors.Is(err, mongodriver.ErrNoDocuments) { return nil, nil, domain.ErrNotFound }
		return nil, nil, fmt.Errorf("mongo: find stripe account: %w", err)
	}
	if r.crypto != nil {
		account.Dob = r.crypto.DecryptIfCiphertext(account.Dob)
		account.AccountType = r.crypto.DecryptIfCiphertext(account.AccountType)
		for i := range account.Owners { account.Owners[i].Dob = r.crypto.DecryptIfCiphertext(account.Owners[i].Dob) }
		for i := range account.BankDetails {
			b := &account.BankDetails[i]
			b.SortCode = r.crypto.DecryptIfCiphertext(b.SortCode)
			b.AccountNumber = r.crypto.DecryptIfCiphertext(b.AccountNumber)
			b.AccountHolderName = r.crypto.DecryptIfCiphertext(b.AccountHolderName)
		}
	}
	if len(account.ConnectAccountPersons) == 0 && len(account.StripeConnectPersons) > 0 {
		account.ConnectAccountPersons = make([]domain.Owner, 0, len(account.StripeConnectPersons))
		for _, person := range account.StripeConnectPersons {
			account.ConnectAccountPersons = append(account.ConnectAccountPersons, domain.Owner{
				StripePersonID: person.ID,
				Phone:          person.Phone,
				FirstName:      person.GivenName,
				LastName:       person.Surname,
			})
		}
	}
	return &account, account.Owners, nil
}

func (r *AccountRepository) Ping(ctx context.Context) error { return r.client.Ping(ctx) }
