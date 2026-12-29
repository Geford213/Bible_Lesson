# Global PostgreSQL Migration Version Registry

This registry coordinates the single global six-digit migration sequence used by
`db/migrate`, `db/migrations/`, and `public.tele_arch_schema_migrations`.

A reservation does not mean that a migration has been applied. The Migration
Engine history table is authoritative for applied versions.

| Version | Owner | Filename | Purpose | Dependency | Status |
|---:|---|---|---|---|---|
| 000001 | Platform | `000001_platform_security_foundation.up.sql` | Create service schemas and owner roles, protected HMAC key storage/verifier, registered system-operation table, Platform audit ledger and controlled function grants | C0 PostgreSQL bootstrap and Migration Engine | C2 integrated into foundation; PostgreSQL 18 application not verified |
| 000002 | Auth | `000002_auth_domain_schema.up.sql` | Create Auth-owned credentials, authorization, sessions, MFA, local security events and transactional audit outbox | Platform security foundation 000001 | Reserved by Auth; PostgreSQL 18 application not verified |
| 000003 | Platform | `000003_platform_context_key_type_scoping.up.sql` | Restrict HMAC key IDs to explicit context types; legacy User key excludes `actor`, while a separate Auth key may sign only Auth actor contexts | Platform 000001 | Reserved by TASK 2 security hardening; PostgreSQL 18 application not verified |
| 020000 | User | `020000_user_domain_schema.up.sql` | Create User-owned students, curator assignments, staff profiles/read projection, read-only Auth compatibility views, referrals, conversations, deliveries, Telegram receipts, local staff audit and audit outbox | Platform 000001 and C2 security foundation | Reserved by User; PostgreSQL 18 application not verified |
| 020001 | User | `020001_user_curator_rls.up.sql` | Enforce live Auth authorization revision and User curator assignment isolation in student, conversation, message, read and delivery RLS policies | User 020000 domain schema | Reserved by User; PostgreSQL 18 application not verified |
| 020002 | User | `020002_user_conversation_graph_integrity.up.sql` | Enforce same-conversation message/delivery and response-wait/delivery relationships using composite foreign keys and a SECURITY INVOKER guard trigger | User 020000 domain schema | Reserved by User; PostgreSQL 18 application not verified |
| 020003 | User | `020003_user_staff_projection_rls_hardening.up.sql` | Scope Auth authorization projection reads to the current actor, restrict writes to signed service context, and remove indirect assignment-policy recursion | User 020001 RLS policies | Reserved by User; PostgreSQL 18 application not verified |
| 020004 | User | `020004_user_staff_profile_and_student_crud_hardening.up.sql` | Split staff-profile and Student CRUD policies; restrict staff directory visibility to own profile, assigned curator profile or current administrator; prevent curator hard-delete of Student rows | User 020001 and 020003 RLS policies | Reserved by TASK 2; PostgreSQL 18 application not verified |

## Allocation rules

1. Reserve every version here before committing a migration.
2. Versions are globally unique across Platform, Auth, User, and Lessons.
3. Do not infer permanent service-specific version ranges from filename prefixes.
4. Filenames use the owner prefix and exact six-digit reserved version.
5. The migration file is immutable after its version is recorded in PostgreSQL.
6. If a reservation is abandoned before application, update the registry in a reviewed commit; never reassign an already-applied version.
7. Check this registry and `db/migrations/` before adding any migration.

## C2 and Platform security hardening

- Base integration branch: `integration/postgresql-foundation`.
- C2 migration: `000001_platform_security_foundation.up.sql`.
- TASK 2 adds `000003_platform_context_key_type_scoping.up.sql`.
- The new Platform key-provisioner bootstrap creates the NOLOGIN owner/verifier/audit roles and grants the dedicated Migration Engine role only the membership/DDL delegation needed to perform controlled owner transfers.
- Status: migration files and deployment bootstrap are committed on the security-hardening branch. No successful PostgreSQL 18 execution is claimed.

## Auth reservation

- Branch: `implementation/postgresql-auth`.
- Migration: `db/migrations/000002_auth_domain_schema.up.sql`.
- Status: Auth implementation and the Auth-only actor-context signer are committed on the Auth feature branch. PostgreSQL 18 application is not verified.

## User reservations

- Branch: `implementation/postgresql-user`.
- Migrations: `020000`, `020001`, `020002`, `020003`, and `020004`.
- Status: User implementation and RLS hardening are committed on the User feature branch. PostgreSQL 18 application is not verified.

## Known cross-workstream allocation conflict

The separate Lessons implementation branch also reserves `000002` for
`000002_lessons_persistence.up.sql`, while Auth reserves `000002` for
`000002_auth_domain_schema.up.sql`. This TASK 2 validation scope is Auth + User
and does not include applying Lessons migrations. The global registry therefore
still has a cross-service version collision; do not renumber either migration
until the applied-history state of every target database is established.
