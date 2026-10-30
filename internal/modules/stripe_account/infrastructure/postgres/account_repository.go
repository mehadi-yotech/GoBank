package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"GoBank/internal/modules/stripe_account/domain"
	"GoBank/internal/modules/stripe_account/infrastructure/postgres/sqlc"
)

// AccountRepository implements domain.AccountRepository over the sqlc-generated queries. It
// takes a DBTX so the same code serves pooled and transactional callers.
type AccountRepository struct {
	db     sqlc.DBTX
	q      *sqlc.Queries
	mapper *Mapper
}

var _ domain.AccountRepository = (*AccountRepository)(nil)

// NewAccountRepository builds a repository over any sqlc-compatible handle.
func NewAccountRepository(db sqlc.DBTX, c domain.CryptoPort) *AccountRepository {
	return &AccountRepository{
		db:     db,
		q:      sqlc.New(db),
		mapper: NewMapper(c),
	}
}

// isNoRows reports the pgx no-rows sentinel so callers can translate it into
// domain.ErrNotFound.
func isNoRows(err error) bool {
	return errors.Is(err, pgx.ErrNoRows)
}

func wrap(op string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("postgres: %s: %w", op, err)
}

// Create inserts a new account.
func (r *AccountRepository) Create(ctx context.Context, account *domain.Account) error {
	params, err := r.mapper.AccountToParams(account)
	if err != nil {
		return err
	}

	row, err := r.q.InsertStripeAccount(ctx, params)
	if err != nil {
		return wrap("insert stripe account", err)
	}

	// Adopt the persisted row so callers see stored defaults (timestamps, id).
	persisted, err := r.mapper.AccountFromRow(row)
	if err != nil {
		return err
	}
	*account = *persisted
	return nil
}

// AddOwner inserts an owner.
func (r *AccountRepository) AddOwner(ctx context.Context, owner *domain.Owner) error {
	params, err := r.mapper.OwnerToInsertParams(owner)
	if err != nil {
		return err
	}

	row, err := r.q.InsertOwner(ctx, params)
	if err != nil {
		return wrap("insert owner", err)
	}

	persisted, err := r.mapper.OwnerFromRow(row)
	if err != nil {
		return err
	}
	*owner = *persisted
	return nil
}

// CreateBankDetail inserts a bank detail. It must run after the account row
// exists: stripe_bank_details references stripe_accounts.
func (r *AccountRepository) CreateBankDetail(ctx context.Context, detail *domain.BankDetail) error {
	params, err := r.mapper.BankDetailToInsertParams(detail)
	if err != nil {
		return err
	}

	row, err := r.q.InsertBankDetail(ctx, params)
	if err != nil {
		return wrap("insert bank detail", err)
	}

	persisted, err := r.mapper.BankDetailFromRow(row)
	if err != nil {
		return err
	}
	*detail = *persisted
	return nil
}

// AppendActivityLog appends one entry to the account's activity_logs array.
// A missing account is reported as an error: logging against nothing means the
// caller's model of the account is wrong.
func (r *AccountRepository) AppendActivityLog(ctx context.Context, connectAccountID string, entry *domain.ActivityLogEntry) error {
	encoded, err := json.Marshal(entry)
	if err != nil {
		return fmt.Errorf("postgres: marshal activity log: %w", err)
	}

	_, err = r.q.AppendActivityLog(ctx, sqlc.AppendActivityLogParams{
		AccountID: connectAccountID,
		Column2:   encoded,
	})
	if err != nil {
		if isNoRows(err) {
			return wrap("append activity log", domain.ErrNotFound)
		}
		return wrap("append activity log", err)
	}
	return nil
}

// FindAccountWithOwners retrieves the persisted account and its owner list.
func (r *AccountRepository) FindAccountWithOwners(ctx context.Context, accountID string) (*domain.Account, []domain.Owner, error) {
	row, err := r.q.GetStripeAccountByAccountID(ctx, accountID)
	if err != nil {
		if isNoRows(err) {
			return nil, nil, wrap("get stripe account", domain.ErrNotFound)
		}
		return nil, nil, wrap("get stripe account", err)
	}

	account, err := r.mapper.AccountFromRow(row)
	if err != nil {
		return nil, nil, err
	}

	ownerRows, err := r.q.GetOwnersByAccountID(ctx, accountID)
	if err != nil && !isNoRows(err) {
		return nil, nil, wrap("get owners", err)
	}

	owners := make([]domain.Owner, 0, len(ownerRows))
	for _, or := range ownerRows {
		o, err := r.mapper.OwnerFromRow(or)
		if err != nil {
			return nil, nil, err
		}
		owners = append(owners, *o)
	}

	return account, owners, nil
}

// Ping verifies the connection is alive. It issues a real round-trip: a pooled
// connection can be dead while the pool still looks healthy.
func (r *AccountRepository) Ping(ctx context.Context) error {
	var one int
	err := r.db.QueryRow(ctx, "SELECT 1").Scan(&one)
	if err != nil {
		return wrap("ping", err)
	}
	return nil
}
