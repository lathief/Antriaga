package mysql

import (
	"context"
	"database/sql"

	"github.com/lathief/Antriaga/internal/application/ports"
)

// AdminUnitOfWork runs client and API key mutations inside a READ COMMITTED MySQL transaction.
type AdminUnitOfWork struct {
	db *sql.DB
}

// NewAdminUnitOfWork creates an AdminUnitOfWork backed by db.
func NewAdminUnitOfWork(db *sql.DB) *AdminUnitOfWork {
	return &AdminUnitOfWork{db: db}
}

func (u *AdminUnitOfWork) WithinTx(
	ctx context.Context,
	fn func(ctx context.Context, clients ports.ClientRepository, keys ports.APIKeyRepository) error,
) (retErr error) {
	tx, err := u.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return err
	}
	defer func() {
		if p := recover(); p != nil {
			_ = tx.Rollback()
			panic(p)
		}
		if retErr != nil {
			_ = tx.Rollback()
		}
	}()

	if err := fn(ctx, NewClientRepository(tx), NewAPIKeyRepository(tx)); err != nil {
		return err
	}
	return tx.Commit()
}
