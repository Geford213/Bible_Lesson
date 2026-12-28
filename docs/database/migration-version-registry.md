# Global PostgreSQL Migration Version Registry

This registry coordinates the single global six-digit migration sequence used by
`db/migrate`, `db/migrations/`, and `public.tele_arch_schema_migrations`.

A reservation does not mean that a migration has been applied. The Migration
Engine history table is authoritative for applied versions.

| Version | Owner | Filename | Purpose | Dependency | Status |
|---:|---|---|---|---|---|
| 000001 | Platform | `000001_platform_security_foundation.up.sql` | Create service schemas and owner roles, protected HMAC key storage/verifier, registered system-operation table, Platform audit ledger and controlled function grants | C0 PostgreSQL bootstrap and Migration Engine | Reserved for C2; merged through PR #24 and privilege-order fix PR #26; PostgreSQL execution validation pending |
| 000002 | Auth | `000002_auth_domain_schema.up.sql` | Create Auth-owned credentials, authorization, sessions, MFA, local security events and transactional audit outbox | Platform security foundation 000001 | Reserved for C3-A |

## Allocation rules

1. Reserve every version here before committing a migration.
2. Versions are globally unique across Platform, Auth, User, and Lessons.
3. Do not infer permanent service-specific version ranges from filename prefixes.
4. Filenames use the owner prefix and exact six-digit reserved version.
5. The migration file is immutable after its version is recorded in PostgreSQL.
6. If a reservation is abandoned before application, update the registry in a reviewed commit; never reassign an already-applied version.
7. Check this registry and `db/migrations/` before adding any migration.

## C2 reservation

- Branch: `infrastructure/postgresql-security-foundation`
- Base: `integration/postgresql-foundation`
- Base SHA: `f58ecf7cdd3f846212ef0b827b6fb56e6a8ee4f7`
- Merged into target by: `2a015aa5b549b64079c2950ca5e0da6f13f4c2b1`
- Reserved version: `000001`
- Migration: `db/migrations/000001_platform_security_foundation.up.sql`
- Follow-up: PR #26 merged the schema-grant-before-owner-transfer correction into `integration/postgresql-foundation`; target now includes commit `ed31df183dd797205951989cb48af4c1bfe7b19d`.
- Status: C2 is integrated, but successful application is not claimed. GitHub Actions attempts on the target failed before runner assignment (job steps/logs were not generated); reruns showed the same condition.

## C3-A reservation

- Branch: `implementation/postgresql-auth`
- Base: `integration/postgresql-foundation` at `a6b5baee526fe721c8d5fd651b4bfbb5a2da3ac2`
- Reserved version: `000002`
- Migration: `db/migrations/000002_auth_domain_schema.up.sql`
- Status: reserved before migration file creation; implementation is committed on `implementation/postgresql-auth`. It has not been applied to a live/disposable PostgreSQL instance because GitHub Actions has not assigned a runner; the Auth CI workflow remains available for execution when runner capacity is restored.
