//go:build integration

package integration

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
	"github.com/golang-migrate/migrate/v4"
	migmysql "github.com/golang-migrate/migrate/v4/database/mysql"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/lathief/Antriaga/migrations"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	tcmysql "github.com/testcontainers/testcontainers-go/modules/mysql"
)

var (
	sharedMySQLHost string
	sharedMySQLPort string
	sharedRootDB    *sql.DB
	dbCounter       atomic.Int64
)

func TestMain(m *testing.M) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	container, err := tcmysql.Run(ctx,
		"mysql:8.4",
		tcmysql.WithDatabase("antriaga_base"),
		tcmysql.WithUsername("root"),
		tcmysql.WithPassword("root-test-password"),
		testcontainers.CustomizeRequestOption(func(req *testcontainers.GenericContainerRequest) error {
			req.Cmd = append(req.Cmd,
				"--default-time-zone=+00:00",
				"--transaction-isolation=READ-COMMITTED",
			)
			return nil
		}),
	)
	cancel()
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to start mysql:8.4 testcontainer: %v\n", err)
		os.Exit(1)
	}

	hostCtx, hostCancel := context.WithTimeout(context.Background(), 30*time.Second)
	host, err := container.Host(hostCtx)
	port, portErr := container.MappedPort(hostCtx, "3306/tcp")
	hostCancel()
	if err != nil || portErr != nil {
		fmt.Fprintf(os.Stderr, "failed to inspect mysql container endpoint: %v / %v\n", err, portErr)
		os.Exit(1)
	}

	sharedMySQLHost = host
	sharedMySQLPort = port.Port()

	// Root connection for isolated test database provisioning & performance_schema observation.
	rootDSN := fmt.Sprintf("root:root-test-password@tcp(%s:%s)/?parseTime=true&loc=UTC&multiStatements=true", sharedMySQLHost, sharedMySQLPort)
	rootDB, err := sql.Open("mysql", rootDSN)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to open root db: %v\n", err)
		os.Exit(1)
	}
	sharedRootDB = rootDB

	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if err := sharedRootDB.PingContext(context.Background()); err == nil {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	if err := sharedRootDB.PingContext(context.Background()); err != nil {
		fmt.Fprintf(os.Stderr, "root db ping failed: %v\n", err)
		os.Exit(1)
	}
	if _, err := sharedRootDB.ExecContext(context.Background(), "CREATE USER IF NOT EXISTS 'antriaga'@'%' IDENTIFIED BY 'test-password'"); err != nil {
		fmt.Fprintf(os.Stderr, "failed to create app user: %v\n", err)
		os.Exit(1)
	}

	code := m.Run()

	_ = sharedRootDB.Close()
	termCtx, termCancel := context.WithTimeout(context.Background(), 30*time.Second)
	_ = container.Terminate(termCtx)
	termCancel()

	os.Exit(code)
}

type mysqlTestEnv struct {
	DB     *sql.DB
	RootDB *sql.DB
	DSN    string
	DBName string
}

func newIsolatedMySQL(t *testing.T) *mysqlTestEnv {
	t.Helper()
	dbName := fmt.Sprintf("antriaga_t_%d", dbCounter.Add(1))
	_, err := sharedRootDB.ExecContext(context.Background(), "CREATE DATABASE `"+dbName+"`")
	require.NoError(t, err)
	_, err = sharedRootDB.ExecContext(context.Background(), "GRANT ALL PRIVILEGES ON `"+dbName+"`.* TO 'antriaga'@'%'")
	require.NoError(t, err)

	dsn := fmt.Sprintf("antriaga:test-password@tcp(%s:%s)/%s?parseTime=true&loc=UTC&multiStatements=true", sharedMySQLHost, sharedMySQLPort, dbName)
	db, err := sql.Open("mysql", dsn)
	require.NoError(t, err)
	db.SetMaxOpenConns(20)
	db.SetMaxIdleConns(10)
	require.NoError(t, db.PingContext(context.Background()))

	t.Cleanup(func() {
		_ = db.Close()
		_, _ = sharedRootDB.ExecContext(context.Background(), "DROP DATABASE IF EXISTS `"+dbName+"`")
	})

	return &mysqlTestEnv{
		DB:     db,
		RootDB: sharedRootDB,
		DSN:    dsn,
		DBName: dbName,
	}
}

func runMigrationsUp(t *testing.T, db *sql.DB) *migrate.Migrate {
	t.Helper()
	src, err := iofs.New(migrations.FS, ".")
	require.NoError(t, err)

	driver, err := migmysql.WithInstance(db, &migmysql.Config{})
	require.NoError(t, err)

	m, err := migrate.NewWithInstance("iofs", src, "mysql", driver)
	require.NoError(t, err)

	err = m.Up()
	if err != nil && !errors.Is(err, migrate.ErrNoChange) {
		require.NoError(t, err)
	}
	return m
}

func mustExec(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	_, err := db.ExecContext(context.Background(), query, args...)
	require.NoError(t, err)
}

func isDuplicateEntryErr(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(err.Error(), "Error 1062") || strings.Contains(strings.ToLower(err.Error()), "duplicate entry")
}
