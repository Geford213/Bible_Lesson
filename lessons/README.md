# Lessons Service

Lessons owns the educational domain and learner progress through published course content. It is an independent Go module (github.com/Quantum103/Tele_arch/lessons) and does not import implementation packages from User, Auth, Notifications, or Gateway services.

## Ownership

Lessons owns course categories, courses, lessons, immutable lesson versions, questions and question materials, saved answers and attempts, curator review records, course-enrollment snapshots, lesson enrollments, question navigation, learning progress, Bible chapter cache and learning analytics.

User Service owns student identity/profile state and current curator assignments. Auth Service owns staff and Mini App sessions. Registration, privacy and conversations remain outside Lessons. Notifications Service owns notification delivery. Lessons queries educational tables only; student identity, account status, course mode policy and curator assignment/access are obtained from User Service over authenticated internal HTTP.

## Public HTTP API

All routes are rooted under /api/v1.

| Methods | Route | Responsibility |
|---|---|---|
| GET | /courses, /courses/{courseID} | Published catalog/course |
| GET | /courses/{courseID}/lessons, /courses/{courseID}/lessons/{lessonID}, /lessons/{lessonID} | Published lessons |
| GET/POST | /staff/admin/course-categories | Admin categories |
| GET/POST | /staff/admin/courses | List / create draft courses |
| GET/POST | /staff/admin/courses/{courseID}/lessons | List / create draft lessons |
| POST | /staff/admin/courses/{courseID}/publish | Publish or extend course |
| GET | /staff/admin/lesson-versions/{versionID}/questions | List version questions |
| PUT | /staff/admin/lesson-versions/{versionID} | Update draft lesson version |
| POST | /staff/admin/lessons/{lessonID}/revisions | Create draft revision |
| POST/PUT | /staff/admin/lesson-versions/{versionID}/questions[/{questionID}] | Create/update question |
| POST | /staff/admin/lesson-versions/{versionID}/publish | Publish lesson version |
| GET | /staff/courses, /staff/courses/{courseID}/lessons | Staff course browser |
| GET | /staff/course-learning/review-queue, /staff/course-learning/students | Review queue / assigned students |
| GET | /staff/course-learning/students/{studentID}/courses/{courseEnrollmentID}/lessons | Authorized course learning state |
| GET | /staff/course-learning/students/{studentID}/courses/{courseEnrollmentID}/lessons/{lessonID}/answers | Authorized lesson answers |
| POST | /staff/course-learning/students/{studentID}/courses/{courseEnrollmentID}/lessons/{lessonID}/approve | Approve lesson |
| POST | /staff/course-learning/attempts/{attemptID}/review | Review answer attempt |
| GET | /staff/admin/dashboard, /staff/admin/dashboard/statistics | Dashboard statistics |
| GET | /miniapp/bootstrap, /miniapp/courses, /miniapp/courses/{courseID} | Learning bootstrap/catalog |
| POST | /miniapp/courses/{courseID}/start | Start/resume course |
| GET | /miniapp/course-runs/{runID}/lessons | Snapshot lessons |
| POST | /miniapp/course-runs/{runID}/lessons/{lessonID}/start | Start unlocked lesson |
| GET | /miniapp/lesson-enrollments/{enrollmentID}/questions/{questionID} | Open question |
| POST | /miniapp/lesson-enrollments/{enrollmentID}/questions/{questionID}/answer | Submit answer |
| POST | /miniapp/lesson-enrollments/{enrollmentID}/questions/navigate | Navigate questions |
| POST | /miniapp/lesson-enrollments/{enrollmentID}/complete | Finalize lesson |

Registration, Mini App session creation/logout, privacy and conversations are intentionally not registered here; they remain owned by their respective services.

## Lessons Bot internal HTTP API

All routes below require X-Internal-Service-Token and must remain private.

| Method | Route | Responsibility |
|---|---|---|
| GET | /internal/v1/lessons-bot/courses | Published courses |
| POST | /internal/v1/lessons-bot/courses/{courseID}/start | Start/resume course for Telegram user |
| GET | /internal/v1/lessons-bot/course-runs/{runID}/lessons?telegram_id={id} | Snapshot lessons |
| POST | /internal/v1/lessons-bot/course-runs/{runID}/lessons/{lessonID}/start?telegram_id={id} | Start unlocked lesson |
| GET | /internal/v1/lessons-bot/lesson-enrollments/{enrollmentID}/progress?telegram_id={id} | Progress |
| GET | /internal/v1/lessons-bot/lesson-enrollments/{enrollmentID}/questions?telegram_id={id} | Questions and answer state |
| POST | /internal/v1/lessons-bot/lesson-enrollments/{enrollmentID}/answers | Submit answer |
| POST | /internal/v1/lessons-bot/lesson-enrollments/{enrollmentID}/navigate | Question navigation |
| POST | /internal/v1/lessons-bot/lesson-enrollments/{enrollmentID}/complete | Complete lesson |
| GET | /internal/v1/lessons-bot/bible/books/{bookID}/chapters/{chapterNumber} | Bible chapter |

The course-start, answer, navigation and completion POST bodies carry Telegram user ID; GET learning-state calls and the lesson-start POST pass telegram_id as a query parameter. Lessons resolves the Telegram identity through User Service on each request. Internal routes must not be published by Gateway or exposed publicly.

## Security

- Every staff request requires the staff_session cookie and successful Auth Service validation. Expired, non-MFA-authenticated and password-change-required sessions are rejected.
- Administrator routes require the administrator role; staff course browsing and review require curator or administrator role.
- Mutating staff requests require same-origin Origin, staff_csrf cookie and a matching X-CSRF-Token header (constant-time comparison). Safe reads do not require a CSRF header.
- Every Mini App request requires miniapp_session and signed X-Telegram-Init-Data. Auth verifies that the session and Telegram identity match. Lessons resolves Telegram ID to an active student through User Service.
- Mutating Mini App requests require same-origin Origin and signed init data.
- Course/run/enrollment ownership and lesson unlock state are rechecked by the learning service/repositories. Curator review access is revalidated against User Service immediately before results are committed.
- Internal routes require X-Internal-Service-Token; internal HTTP clients use bounded timeouts and fail closed.
- Private responses use no-store headers and requests are rate limited.

## Internal service contracts required

Auth Service endpoints already present in the target repository:

- POST /internal/v1/auth/session/validate, body {"session_token":"..."}; response contains staff ID, roles, expiry, MFA state and password-change state.
- POST /internal/v1/auth/miniapp/session/validate, body with session_token and init_data; response contains telegram_id, Telegram display fields and expiry.

User Service must provide these authenticated internal contracts (dependencies, not endpoints implemented by Lessons):

- GET /internal/v1/users/students/{studentID}
- GET /internal/v1/users/students/by-telegram-id/{telegramID}
- GET /internal/v1/users/students/{studentID}/learning-context (account status, course mode policy, current curator ID)
- GET /internal/v1/users/students/{studentID}/cabinet-metadata (registration timestamp and unread conversation message count)
- POST /internal/v1/users/students/{studentID}/curator-assignment/ensure
- GET /internal/v1/users/curators/{staffID}/students
- POST /internal/v1/users/curators/{staffID}/students/{studentID}/learning-access/validate
- POST /internal/v1/users/curators/{staffID}/students/{studentID}/review-access/validate
- POST /internal/v1/users/students/{studentID}/conversations/curator-review (idempotent forwarding to Conversations ownership)
- GET /internal/v1/users/staff/{staffID}/dashboard/identity-statistics (identity/registration aggregates plus currently assigned student IDs).

Notifications Service must provide POST /internal/v1/notifications/lesson-completed, idempotent by lesson enrollment ID. All internal calls carry X-Internal-Service-Token. Missing dependencies or failed access validation return errors; Lessons does not fabricate success.

## Runtime configuration

Required:
- LESSONS_DATABASE_URL: runtime PostgreSQL connection for student-scoped work.
- LESSONS_SYSTEM_DATABASE_URL: privileged connection for staff authoring, review and aggregate reads, used only after application-level authorization.
- AUTH_SERVICE_URL, USER_SERVICE_URL, NOTIFICATIONS_SERVICE_URL: absolute HTTP(S) base URLs.
- INTERNAL_SERVICE_TOKEN: non-empty internal token.
- LESSONS_PUBLIC_ORIGIN: canonical origin for Origin validation.
- LESSONS_HTTP_ADDR: optional listen address, default :8083.

The process opens both PostgreSQL pools and verifies connectivity before serving. Shared HTTP runner provides graceful shutdown. /health/live reports liveness; /health/ready checks PostgreSQL connectivity.

## Data and deployment boundary

No SQL migrations, SQL schemas, dumps, seed data or PostgreSQL deployment configuration were copied. The educational schema, constraints, indexes, RLS policies and runtime/system roles must be provisioned by the database/schema owner. The service expects the existing educational schema. Enrollment snapshot, published-version immutability, course/lesson ordering and unlock validation, answer submission atomicity and review transaction behavior remain implemented in the repository adapters. Authoring, publication, question changes, curator review decisions and course-review completion append records to the shared platform audit_events table; its schema and write privileges must be provisioned by the platform database owner.

## Integration blockers before production

1. Implement and contract-test the listed User Service internal endpoints. The target User Service internal routes are cross-service integration requirements and must be implemented before production traffic is enabled.
2. Implement the idempotent Notifications Service lesson-completed endpoint.
3. Confirm all services use the same internal token and Gateway does not expose /internal/.
4. Provision the educational schema, RLS policies and both database roles.
5. Dashboard accuracy depends on User Service identity aggregates plus the currently assigned student ID set.
6. Review-queue student display names come from the assigned-student projection. Reviewer display-name enrichment requires a User Service staff projection contract.
7. Lesson-completed notifications are posted after the learning transaction commits with an idempotency key derived from the lesson enrollment ID. A failed post is retried when the completion request is repeated; there is no local transactional outbox in this migration, so guaranteed eventual delivery requires an outbox/worker or an independently retrying Notifications Service.
8. Curator feedback is forwarded after the review transaction commits with an idempotency key derived from the answer attempt ID. Replaying the same review retries forwarding, but the operation is not part of the local review transaction.

## Verification

Module paths are migrated to github.com/Quantum103/Tele_arch/.... Source tests were not copied. No local Go 1.27 build or tests are claimed unless executed in target CI/runtime.
