package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/Quantum103/Tele_arch/db/migrate/catalog"
	"github.com/Quantum103/Tele_arch/db/migrate/postgres"
	"github.com/jackc/pgx/v5"
)

const (
	exitOK      = 0
	exitFailure = 1
	exitUsage   = 2
	defaultDir  = "db/migrations"
)

type cliOptions struct {
	command       string
	migrationsDir string
	help          bool
}

type runnerFactory func(context.Context, *pgx.Conn, postgres.Config) (postgres.MigrationRunner, error)

type cliDependencies struct {
	lookupEnv envLookup
	readFile  fileReader
	connect   func(context.Context, string) (*pgx.Conn, error)
	newRunner runnerFactory
}

func systemDependencies() cliDependencies {
	return cliDependencies{
		lookupEnv: os.LookupEnv,
		readFile:  os.ReadFile,
		connect:   pgx.Connect,
		newRunner: func(ctx context.Context, conn *pgx.Conn, cfg postgres.Config) (postgres.MigrationRunner, error) {
			return postgres.NewRunner(ctx, conn, cfg)
		},
	}
}

func parseArguments(args []string) (cliOptions, error) {
	options := cliOptions{migrationsDir: defaultDir}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-h" || arg == "--help":
			options.help = true
		case arg == "--migrations-dir" || arg == "-migrations-dir":
			if i+1 >= len(args) || strings.TrimSpace(args[i+1]) == "" {
				return cliOptions{}, fmt.Errorf("flag %s requires a directory", arg)
			}
			i++
			options.migrationsDir = args[i]
		case strings.HasPrefix(arg, "--migrations-dir="):
			options.migrationsDir = strings.TrimPrefix(arg, "--migrations-dir=")
			if strings.TrimSpace(options.migrationsDir) == "" {
				return cliOptions{}, fmt.Errorf("flag --migrations-dir requires a directory")
			}
		case strings.HasPrefix(arg, "-migrations-dir="):
			options.migrationsDir = strings.TrimPrefix(arg, "-migrations-dir=")
			if strings.TrimSpace(options.migrationsDir) == "" {
				return cliOptions{}, fmt.Errorf("flag -migrations-dir requires a directory")
			}
		case strings.HasPrefix(arg, "-"):
			return cliOptions{}, fmt.Errorf("unknown option %q", arg)
		default:
			if options.command != "" {
				return cliOptions{}, fmt.Errorf("unexpected argument %q", arg)
			}
			options.command = arg
		}
	}
	if options.help {
		return options, nil
	}
	switch options.command {
	case "up", "status", "version":
		return options, nil
	case "":
		return cliOptions{}, errors.New("a command is required: up, status, or version")
	default:
		return cliOptions{}, fmt.Errorf("unknown command %q: expected up, status, or version", options.command)
	}
}

func runCLI(ctx context.Context, args []string, stdout, stderr io.Writer, deps cliDependencies) int {
	options, err := parseArguments(args)
	if err != nil {
		fmt.Fprintln(stderr, err)
		fmt.Fprintln(stderr, usage())
		return exitUsage
	}
	if options.help {
		fmt.Fprintln(stdout, usage())
		return exitOK
	}
	if deps.lookupEnv == nil || deps.readFile == nil || deps.connect == nil || deps.newRunner == nil {
		fmt.Fprintln(stderr, "migration CLI dependencies are not configured")
		return exitFailure
	}
	if err := ctx.Err(); err != nil {
		fmt.Fprintln(stderr, "migration command cancelled")
		return exitFailure
	}

	databaseURL, err := databaseURLFromEnvironment(deps.lookupEnv, deps.readFile)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return exitFailure
	}

	conn, err := deps.connect(ctx, databaseURL)
	if err != nil {
		// Do not print the driver error: connection errors may echo connection
		// parameters. The database URL and password must never reach logs.
		fmt.Fprintln(stderr, "could not connect to the migration database")
		return exitFailure
	}
	runner, err := deps.newRunner(ctx, conn, postgres.DefaultConfig())
	if err != nil {
		if conn != nil {
			closeCtx, cancel := cleanupContext()
			_ = conn.Close(closeCtx)
			cancel()
		}
		fmt.Fprintf(stderr, "could not initialize the migration runner: %v\n", err)
		return exitFailure
	}
	if runner == nil {
		if conn != nil {
			closeCtx, cancel := cleanupContext()
			_ = conn.Close(closeCtx)
			cancel()
		}
		fmt.Fprintln(stderr, "could not initialize the migration runner: empty runner")
		return exitFailure
	}
	return runWithRunner(ctx, options, runner, stdout, stderr)
}

func runWithRunner(ctx context.Context, options cliOptions, runner postgres.MigrationRunner, stdout, stderr io.Writer) (exitCode int) {
	defer func() {
		closeCtx, cancel := cleanupContext()
		defer cancel()
		if err := runner.Close(closeCtx); err != nil {
			fmt.Fprintf(stderr, "warning: could not close migration database connection: %v\n", err)
			if exitCode == exitOK {
				exitCode = exitFailure
			}
		}
	}()

	switch options.command {
	case "up":
		migrations, err := catalog.LoadDir(options.migrationsDir)
		if err != nil {
			fmt.Fprintf(stderr, "load migration catalog: %v\n", err)
			return exitFailure
		}
		if err := runner.Up(ctx, migrations); err != nil {
			fmt.Fprintf(stderr, "apply migrations: %v\n", err)
			return exitFailure
		}
		fmt.Fprintf(stdout, "Migration run completed. Catalog entries: %d.\n", len(migrations))
		return exitOK

	case "status":
		migrations, err := catalog.LoadDir(options.migrationsDir)
		if err != nil {
			fmt.Fprintf(stderr, "load migration catalog: %v\n", err)
			return exitFailure
		}
		statuses, err := runner.Status(ctx, migrations)
		if err != nil {
			fmt.Fprintf(stderr, "read migration status: %v\n", err)
			return exitFailure
		}
		if err := writeStatuses(stdout, statuses); err != nil {
			fmt.Fprintf(stderr, "write migration status: %v\n", err)
			return exitFailure
		}
		return exitOK

	case "version":
		version, found, err := runner.Version(ctx)
		if err != nil {
			fmt.Fprintf(stderr, "read current migration version: %v\n", err)
			return exitFailure
		}
		if !found {
			fmt.Fprintln(stdout, "No migrations have been applied yet.")
			return exitOK
		}
		fmt.Fprintf(stdout, "Current migration version: %06d\n", version)
		return exitOK
	default:
		fmt.Fprintf(stderr, "unknown command %q\n", options.command)
		return exitUsage
	}
}

func writeStatuses(output io.Writer, statuses []catalog.MigrationStatus) error {
	writer := tabwriter.NewWriter(output, 0, 4, 2, ' ', 0)
	fmt.Fprintln(writer, "VERSION\tNAME\tSTATUS\tAPPLIED AT\tEXECUTION")
	for _, status := range statuses {
		state := "PENDING"
		appliedAt := "-"
		duration := "-"
		if status.Applied {
			state = "APPLIED"
			if status.AppliedAt != nil {
				appliedAt = status.AppliedAt.UTC().Format(time.RFC3339)
			}
			duration = status.ExecutionDuration.String()
		}
		fmt.Fprintf(writer, "%06d\t%s\t%s\t%s\t%s\n", status.Version, status.Name, state, appliedAt, duration)
	}
	return writer.Flush()
}

func usage() string {
	return `Usage:
  migrate [--migrations-dir PATH] up
  migrate [--migrations-dir PATH] status
  migrate version

Database credentials:
  TELE_ARCH_MIGRATOR_DATABASE_URL
  TELE_ARCH_MIGRATOR_DATABASE_URL_FILE

The migration directory defaults to db/migrations.
`
}

func cleanupContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 5*time.Second)
}

// Keep the signal constants referenced here so this package documents the
// supported shutdown signals alongside the entrypoint.
var _ = syscall.SIGTERM
