package bootstrap

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/lathief/Antriaga/internal/adapters/outbound/mysql"
	"github.com/lathief/Antriaga/internal/adapters/outbound/system"
	"github.com/lathief/Antriaga/internal/application/administration"
	"github.com/lathief/Antriaga/internal/domain"
	"github.com/lathief/Antriaga/internal/platform/config"
	"github.com/lathief/Antriaga/internal/platform/credentials"
	"github.com/lathief/Antriaga/internal/platform/logger"
)

// RunAdmin executes the operator-only antriaga-admin CLI (§27.3).
func RunAdmin(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		printAdminUsage(stderr)
		return errors.New("missing command")
	}

	cfg, err := config.LoadAdminFromEnv()
	if err != nil {
		return err
	}

	log := logger.New(logger.Options{
		Service:         cfg.AppName,
		Component:       "admin",
		Environment:     cfg.AppEnv,
		Version:         cfg.Version,
		InstanceID:      newInstanceID(),
		Level:           cfg.LogLevel,
		MaxMessageBytes: cfg.LogMaxMessageBytes,
		Output:          stderr,
	})

	db, err := mysql.Open(ctx, mysql.PoolConfig{
		DSN:             cfg.MySQLDSN,
		MaxOpenConns:    5,
		MaxIdleConns:    2,
		ConnMaxLifetime: 5 * time.Minute,
	})
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	svc, err := administration.NewService(
		mysql.NewAdminUnitOfWork(db),
		mysql.NewClientRepository(db),
		mysql.NewAPIKeyRepository(db),
		credentials.Service{},
		system.UUIDv7Generator{},
		system.RealClock{},
		domain.NewCoreMVPRegistry(),
		log,
		administration.Config{
			Pepper:        cfg.AuthKeyPepper,
			PepperVersion: 1,
			Environment:   cfg.APIKeyEnvironment,
			DefaultExpiry: time.Duration(cfg.APIKeyDefaultExpiryDays) * 24 * time.Hour,
		},
	)
	if err != nil {
		return err
	}

	switch args[0] {
	case "clients":
		return runClientsCmd(ctx, svc, args[1:], stdout, stderr)
	case "keys":
		return runKeysCmd(ctx, svc, args[1:], stdout, stderr)
	case "seed":
		return runSeedCmd(ctx, cfg, svc, stdout)
	default:
		printAdminUsage(stderr)
		return fmt.Errorf("unknown command %q", args[0])
	}
}

func runClientsCmd(ctx context.Context, svc *administration.Service, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: antriaga-admin clients <create|list|disable>")
	}
	switch args[0] {
	case "create":
		fs := flag.NewFlagSet("clients create", flag.ContinueOnError)
		fs.SetOutput(stderr)
		code := fs.String("code", "", "unique client code")
		name := fs.String("name", "", "human-readable client name")
		allowed := fs.String("allowed-job-types", "", "comma-separated job types allowlist (omit for all)")
		denyAll := fs.Bool("deny-all-job-types", false, "set allowed_job_types to empty array []")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		var allowedTypes []string
		if *denyAll {
			allowedTypes = []string{}
		} else if strings.TrimSpace(*allowed) != "" {
			for _, part := range strings.Split(*allowed, ",") {
				if t := strings.TrimSpace(part); t != "" {
					allowedTypes = append(allowedTypes, t)
				}
			}
		}
		client, err := svc.CreateClient(ctx, administration.CreateClientInput{
			Code:            *code,
			Name:            *name,
			AllowedJobTypes: allowedTypes,
		})
		if err != nil {
			return err
		}
		_, _ = fmt.Fprintf(stdout, "client_id=%s code=%s status=%s\n", client.ID, client.Code, client.Status)
		return nil

	case "list":
		clients, err := svc.ListClients(ctx)
		if err != nil {
			return err
		}
		w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
		_, _ = fmt.Fprintln(w, "ID\tCODE\tNAME\tSTATUS\tALLOWED_JOB_TYPES")
		for _, c := range clients {
			allowed := "*"
			if c.AllowedJobTypes != nil {
				allowed = "[" + strings.Join(c.AllowedJobTypes, ",") + "]"
			}
			_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", c.ID, c.Code, c.Name, c.Status, allowed)
		}
		return w.Flush()

	case "disable":
		fs := flag.NewFlagSet("clients disable", flag.ContinueOnError)
		fs.SetOutput(stderr)
		code := fs.String("code", "", "client code")
		reason := fs.String("reason", "", "disable reason")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if err := svc.DisableClient(ctx, *code, *reason); err != nil {
			return err
		}
		_, _ = fmt.Fprintf(stdout, "disabled client=%s\n", *code)
		return nil

	default:
		return fmt.Errorf("unknown clients subcommand %q", args[0])
	}
}

func runKeysCmd(ctx context.Context, svc *administration.Service, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: antriaga-admin keys <create|list|rotate|revoke>")
	}
	switch args[0] {
	case "create":
		fs := flag.NewFlagSet("keys create", flag.ContinueOnError)
		fs.SetOutput(stderr)
		clientCode := fs.String("client", "", "client code")
		label := fs.String("label", "primary", "key label")
		scopesRaw := fs.String("scopes", "jobs:create,jobs:read", "comma-separated scopes")
		expiresIn := fs.String("expires-in", "", "duration e.g. 90d or 24h")
		outFile := fs.String("out-file", "", "optional path to write plaintext key with mode 0600")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		var expDur time.Duration
		if strings.TrimSpace(*expiresIn) != "" {
			d, err := parseDurationWithDays(*expiresIn)
			if err != nil {
				return err
			}
			expDur = d
		}
		var scopes []string
		for _, s := range strings.Split(*scopesRaw, ",") {
			if trimmed := strings.TrimSpace(s); trimmed != "" {
				scopes = append(scopes, trimmed)
			}
		}
		issued, err := svc.IssueAPIKey(ctx, administration.IssueAPIKeyInput{
			ClientCode: *clientCode,
			Label:      *label,
			Scopes:     scopes,
			ExpiresIn:  expDur,
		})
		if err != nil {
			return err
		}
		return emitIssuedKey(issued, *outFile, stdout)

	case "list":
		fs := flag.NewFlagSet("keys list", flag.ContinueOnError)
		fs.SetOutput(stderr)
		clientCode := fs.String("client", "", "client code")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		keys, err := svc.ListAPIKeys(ctx, *clientCode)
		if err != nil {
			return err
		}
		w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
		_, _ = fmt.Fprintln(w, "KEY_ID\tLABEL\tENV\tSTATUS\tSCOPES\tEXPIRES_AT")
		for _, k := range keys {
			exp := "-"
			if k.ExpiresAt != nil {
				exp = k.ExpiresAt.UTC().Format(time.RFC3339)
			}
			_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", k.ID, k.Label, k.Environment, k.Status, strings.Join(k.Scopes, ","), exp)
		}
		return w.Flush()

	case "rotate":
		fs := flag.NewFlagSet("keys rotate", flag.ContinueOnError)
		fs.SetOutput(stderr)
		keyID := fs.String("key-id", "", "existing key ID")
		overlapRaw := fs.String("overlap", "24h", "overlap duration before old key expires")
		outFile := fs.String("out-file", "", "optional path to write new plaintext key with mode 0600")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		overlap, err := parseDurationWithDays(*overlapRaw)
		if err != nil {
			return err
		}
		issued, err := svc.RotateAPIKey(ctx, *keyID, overlap)
		if err != nil {
			return err
		}
		return emitIssuedKey(issued, *outFile, stdout)

	case "revoke":
		fs := flag.NewFlagSet("keys revoke", flag.ContinueOnError)
		fs.SetOutput(stderr)
		keyID := fs.String("key-id", "", "key ID to revoke")
		reason := fs.String("reason", "", "revocation reason")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if err := svc.RevokeAPIKey(ctx, *keyID, *reason); err != nil {
			return err
		}
		_, _ = fmt.Fprintf(stdout, "revoked key_id=%s\n", *keyID)
		return nil

	default:
		return fmt.Errorf("unknown keys subcommand %q", args[0])
	}
}

// runSeedCmd provisions a local-only demo client and API key for quickstart (Task 4/5).
func runSeedCmd(ctx context.Context, cfg config.AdminConfig, svc *administration.Service, stdout io.Writer) error {
	if cfg.AppEnv != "local" {
		return errors.New("seed refused: APP_ENV must be 'local' (never use seed outside local development)")
	}
	const demoCode = "demo-local"
	_, err := svc.CreateClient(ctx, administration.CreateClientInput{
		Code: demoCode,
		Name: "Local Demo Client",
	})
	if err != nil && !errors.Is(err, domain.ErrClientCodeConflict) {
		return err
	}
	issued, err := svc.IssueAPIKey(ctx, administration.IssueAPIKeyInput{
		ClientCode: demoCode,
		Label:      "local-seed",
		Scopes:     []string{domain.ScopeJobsCreate, domain.ScopeJobsRead},
	})
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(stdout, "LOCAL DEV ONLY — store this key in your shell env (shown once):\n")
	_, _ = fmt.Fprintf(stdout, "ANTRIAGA_CLIENT=%s\nANTRIAGA_API_KEY_ID=%s\nANTRIAGA_API_KEY=%s\n", demoCode, issued.Key.ID, issued.Plaintext)
	return nil
}

func emitIssuedKey(issued administration.IssuedAPIKey, outFile string, stdout io.Writer) error {
	if strings.TrimSpace(outFile) != "" {
		if err := os.WriteFile(outFile, []byte(issued.Plaintext+"\n"), 0o600); err != nil {
			return err
		}
		_, _ = fmt.Fprintf(stdout, "key_id=%s written to %s (mode 0600); move to secret manager and delete file\n", issued.Key.ID, outFile)
		return nil
	}
	_, _ = fmt.Fprintf(stdout, "key_id=%s\napi_key=%s\n(WARNING: plaintext shown once; store in secret manager)\n", issued.Key.ID, issued.Plaintext)
	return nil
}

func parseDurationWithDays(raw string) (time.Duration, error) {
	s := strings.TrimSpace(raw)
	if strings.HasSuffix(s, "d") {
		days, err := strconv.Atoi(strings.TrimSuffix(s, "d"))
		if err != nil || days < 0 {
			return 0, fmt.Errorf("invalid duration %q", raw)
		}
		return time.Duration(days) * 24 * time.Hour, nil
	}
	return time.ParseDuration(s)
}

func printAdminUsage(w io.Writer) {
	_, _ = fmt.Fprintln(w, "usage: antriaga-admin <clients|keys|seed> [subcommand] [flags]")
}
