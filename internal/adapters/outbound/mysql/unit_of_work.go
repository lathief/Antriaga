package mysql

import (
	"context"
	"database/sql"
	"time"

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

// CreateJobUnitOfWork runs CreateJob steps in a READ COMMITTED MySQL transaction (§9.1, §28.2).
type CreateJobUnitOfWork struct {
	db *sql.DB
}

// NewCreateJobUnitOfWork creates a CreateJobUnitOfWork backed by db.
func NewCreateJobUnitOfWork(db *sql.DB) *CreateJobUnitOfWork {
	return &CreateJobUnitOfWork{db: db}
}

func (u *CreateJobUnitOfWork) WithinTx(
	ctx context.Context,
	fn func(ctx context.Context, tx ports.CreateJobTxRepos) error,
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

	repos := ports.CreateJobTxRepos{
		Clients: NewClientRepository(tx),
		Jobs:    NewJobRepository(tx),
		Outbox:  NewOutboxRepository(tx),
		DBNow: func(qCtx context.Context) (time.Time, error) {
			return QueryUTCNow(qCtx, tx)
		},
	}
	if err := fn(ctx, repos); err != nil {
		return err
	}
	return tx.Commit()
}
