# TASK 1 — Repository Inventory and Baseline Build Audit

Date: 2026-12-27  
Repository: `Quantum103/Tele_arch`

## Scope and Git baseline

The audit started from `migration/integration-fixes` at:

- Baseline integration SHA: `98b292d98410ca93baeeafb6145ff56f17e66a24`
- `migration/integration`: `71cba49b999ea235bc788098292027d812c5a203`
- `main`: `bae95d3a7868ab60f6f4f0269d0dd3423a55deaa`

Comparisons confirmed that `migration/integration-fixes` is 183 commits ahead of `migration/integration` and 247 commits ahead of `main`, with no commits behind either base. The nine feature migration branch heads below are all ancestors of `migration/integration` (the merge base for each comparison equals the listed source head):

| Migration branch | Verified source head |
| --- | --- |
| `migration/auth-persistence` | `2cd7bdbeb098bcc368fa7814b56e1c536769f480` |
| `migration/user-service` | `6e22744c7a14e935c1cf6720b8c4cfd5e49f8802` |
| `migration/lessons` | `1c20e4b15228a8a8002b4b7fee72d8d2501e880f` |
| `migration/lessons-bot` | `ee8689973b75870c2ad45516014a2fbbf50bb156` |
| `migration/notifications-bot` | `cab4454e4363576be3e6eb4bce8fd649433d1ad6` |
| `migration/import-docx` | `3ba7fe861f305098bb769c8b1b30818ed1d2eb4f` |
| `migration/frontend` | `2964cea40aecd6c8eaf5d5175641eca1cfd6b89f` |
| `migration/gateway` | `f5d828d60d34516b0fb2667146c703ca859706c9` |
| `migration/deployment` | `e0f750d61441355ee81e9b4b667acc26a10f1de7` |

No changes were made to `main` or to the migration source branches.

## Repository inventory

The recursive Git tree contains 516 entries: 419 files and 97 directory entries.

Top-level components:

- `auth-service`
- `user-service`
- `lessons`
- `lessons_bot`
- `notifications_bot`
- `importDOCX`
- `gateway`
- `shared`
- `deploy`
- `nginx`
- `web`
- root `docker-compose.yml`, `.env.example`, `go.work`, and GitHub Actions workflows.

The repository has nine independent Go modules:

1. `auth-service`
2. `user-service`
3. `lessons`
4. `lessons_bot`
5. `notifications_bot`
6. `importDOCX`
7. `gateway`
8. `shared`
9. `deploy/healthcheck`

The frontend is a separate npm workspace under `web`; the root does not contain a standalone `go.mod`.

## Go module baseline

All nine `go.mod` files declare `go 1.27.0`. The seven application modules that depend on the shared transport/runtime module use the local replacement `github.com/Quantum103/Tele_arch/shared => ../shared`. `deploy/healthcheck` is a standalone utility module without external dependencies.

`user-service/go.mod` additionally declares `toolchain go1.27.5`. This is a more specific toolchain pin than the `go 1.27.0` minimum declared by all modules; it is recorded for consistency review, not changed speculatively.

### Workspace correction

The root `go.work` originally listed eight modules and omitted `deploy/healthcheck`, despite the latter being a repository Go module and a CI build matrix entry. The workspace now includes `./deploy/healthcheck`, so local workspace membership covers all nine Go modules. CI continues to use `GOWORK=off` for independent module builds.

## Existing CI configuration and observed results

The repository defines three relevant workflows:

- `.github/workflows/go-modules.yml`: independently runs `go mod download`, `go test ./...`, `go vet ./...`, and `go build ./...` for all nine Go modules with `GOWORK=off` and `CGO_ENABLED=0`.
- `.github/workflows/frontend-build.yml`: installs the locked npm dependencies, runs TypeScript typecheck, and runs the production Vite build using Node.js 24.22.3.
- `.github/workflows/container-validation.yml`: validates Compose topology and Nginx template, then builds all service images and the frontend image when present.

For baseline SHA `98b292d98410ca93baeeafb6145ff56f17e66a24`, the latest available reruns of all three workflows concluded `failure`:

| Workflow | Run ID | Attempt | Result |
| --- | ---: | ---: | --- |
| Go modules | `52140297803` | 3 | failure |
| Frontend build | `52140297800` | 4 | failure |
| Container validation | `52140297818` | 4 | failure |

The GitHub Actions jobs returned empty step lists and completed very quickly (approximately 7–20 seconds after starting). The GitHub Actions job-log endpoint returned `BlobNotFound` for these jobs, so the actual runner error and failing command could not be retrieved. Therefore these failures do **not** establish that the source code failed to compile or test; they establish only that the CI checks are red and that build/test success is currently unverified.

A local clone was also attempted, but the execution environment could not resolve `github.com` (DNS failure). Consequently, local Go, npm, Docker, and Nginx commands could not be run in this environment.

## Findings and disposition

| Finding | Severity | Disposition |
| --- | --- | --- |
| Root workspace omitted the standalone `deploy/healthcheck` Go module | Low | Fixed in this commit |
| `user-service` pins toolchain `go1.27.5` while module `go` directives are `1.27.0` | Informational | Recorded; requires toolchain consistency review |
| All three CI workflows remain red on the baseline SHA, but logs/steps are unavailable | Blocking verification gap | Not masked or attributed to source without evidence; re-run with working job logs is required |
| README contains a release-blocker inventory that must be revalidated against current handlers and configuration | Follow-up | Deferred to the focused contract, API, and deployment audits |

## Final status

- Repository and branch inventory: completed.
- Nine migration branch heads: verified as integrated into `migration/integration`.
- Module inventory: completed.
- Root Go workspace coverage: corrected to include all nine Go modules.
- Independent Go tests/builds: not verified because the available CI jobs failed before exposing steps and job logs were unavailable; local execution was blocked by DNS.
- Frontend build: not verified for the same CI/log-access limitation.
- Docker/Compose/Nginx validation: not verified for the same CI/log-access limitation.
- Production readiness: **not established** by this baseline task.

Audit branch: `audit/task-1-baseline`.  
Baseline parent: `98b292d98410ca93baeeafb6145ff56f17e66a24`.

## CI trigger coverage for audit branches

The three workflows originally triggered pushes only for `main` and `migration/**`, so commits on the dedicated `audit/**` branches would not receive automatic validation. This task adds `audit/**` to the push filters of the Go modules, frontend build, and container validation workflows. The workflow run for this commit will therefore validate the audit branch itself.
