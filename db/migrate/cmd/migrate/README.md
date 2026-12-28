# migrate CLI

The production migration command is implemented in this package.

From the repository root:

```sh
go run ./db/migrate/cmd/migrate up
go run ./db/migrate/cmd/migrate status
go run ./db/migrate/cmd/migrate version
```

By default, SQL files are loaded from `db/migrations`. Use
`--migrations-dir PATH` to select another directory.

Credentials must be supplied through exactly one of
`TELE_ARCH_MIGRATOR_DATABASE_URL` or
`TELE_ARCH_MIGRATOR_DATABASE_URL_FILE`. The URL must authenticate as
`tele_arch_migrator` and select the `tele_arch` database. The effective
PostgreSQL session identity is checked again by the runner.

See [the migration engine README](../../README.md) for the full operating
contract and [database migration operations](../../../docs/database/migrations.md).
