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
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	tcmysql "github.com/testcontainers/testcontainers-go/modules/mysql"
	"github.com/testcontainers/testcontainers-go/wait"
)

var (
	sharedMySQLHost string
	sharedMySQLPort string
	sharedRootDB    *sql.DB
	sharedRedisAddr string
	dbCounter       atomic.Int64
	redisCounter    atomic.Int64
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

	redisCtx, redisCancel := context.WithTimeout(context.Background(), 2*time.Minute)
	redisContainer, err := testcontainers.GenericContainer(redisCtx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        "redis:7-alpine",
			ExposedPorts: []string{"6379/tcp"},
			Cmd:          []string{"redis-server", "--appendonly", "yes", "--maxmemory", "128mb", "--maxmemory-policy", "noeviction"},
			WaitingFor:   wait.ForListeningPort("6379/tcp").WithStartupTimeout(30 * time.Second),
		},
		Started: true,
	})
	redisCancel()
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to start redis:7-alpine testcontainer: %v\n", err)
		os.Exit(1)
	}
	rHostCtx, rHostCancel := context.WithTimeout(context.Background(), 15*time.Second)
	rHost, rHostErr := redisContainer.Host(rHostCtx)
	rPort, rPortErr := redisContainer.MappedPort(rHostCtx, "6379/tcp")
	rHostCancel()
	if rHostErr != nil || rPortErr != nil {
		fmt.Fprintf(os.Stderr, "failed to inspect redis container endpoint: %v / %v\n", rHostErr, rPortErr)
		os.Exit(1)
	}
	sharedRedisAddr = fmt.Sprintf("%s:%s", rHost, rPort.Port())

	code := m.Run()

	_ = sharedRootDB.Close()
	termCtx, termCancel := context.WithTimeout(context.Background(), 30*time.Second)
	_ = redisContainer.Terminate(termCtx)
	_ = container.Terminate(termCtx)
	termCancel()

	os.Exit(code)
}

type redisTestEnv struct {
	Client       *redis.Client
	Addr         string
	StreamPrefix string
	Group        string
}

func newIsolatedRedis(t *testing.T) *redisTestEnv {
	t.Helper()
	seq := redisCounter.Add(1)
	prefix := fmt.Sprintf("antriaga:t%d:queue:", seq)
	group := fmt.Sprintf("antriaga-workers-t%d", seq)
	rdb := redis.NewClient(&redis.Options{Addr: sharedRedisAddr})
	require.NoError(t, rdb.Ping(context.Background()).Err())

	t.Cleanup(func() {
		ctx := context.Background()
		keys, _ := rdb.Keys(ctx, prefix+"*").Result()
		if len(keys) > 0 {
			_ = rdb.Del(ctx, keys...).Err()
		}
		_ = rdb.Close()
	})

	return &redisTestEnv{
		Client:       rdb,
		Addr:         sharedRedisAddr,
		StreamPrefix: prefix,
		Group:        group,
	}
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
