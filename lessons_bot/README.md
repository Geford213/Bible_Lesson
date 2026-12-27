# Student Lessons Telegram Bot

Standalone long-polling Telegram bot for student onboarding, course navigation, lesson answers and student/curator conversations.

The process lives in `lessons_bot` and owns no PostgreSQL connection. All student identity, conversation, update-receipt and delivery state is accessed through User Service HTTP APIs. Course catalogue, lesson content, learning progress and answers are accessed through Lessons Service HTTP APIs. All internal requests include `X-Internal-Service-Token`.

## Runtime

Run from the repository root or this module:

```sh
cd lessons_bot
go run ./cmd
```

The service starts the Telegram long-polling loop, a student-only curator-reply delivery worker, and an HTTP health server. It handles `message` and `callback_query` updates, calls `deleteWebhook` before polling, and uses bounded per-chat worker queues. Updates are durably claimed before business processing; a receipt is marked processed only after the handler reports success. Failed/transient updates leave the polling offset unchanged so Telegram can redeliver them.

Run a single active polling process for a given `TELEGRAM_BOT_TOKEN`. Do not configure the staff notification bot token here; it belongs to `notifications_bot`.

## Environment

| Variable | Required | Default / rules | Purpose |
|---|---:|---|---|
| `TELEGRAM_BOT_TOKEN` | yes | — | Student-facing Telegram bot token. |
| `INTERNAL_SERVICE_TOKEN` | yes | — | Shared secret sent as `X-Internal-Service-Token` to internal service APIs. |
| `USER_SERVICE_URL` | yes | absolute HTTP(S) base URL | User Service base URL. |
| `LESSONS_SERVICE_URL` | yes | absolute HTTP(S) base URL | Lessons Service base URL. |
| `TELEGRAM_WEBAPP_URL` | no | empty or absolute HTTPS URL | Optional Mini App button in the student home screen. |
| `LESSONS_BOT_HTTP_ADDR` | no | `:8085` | Health server listen address. |
| `LESSONS_BOT_HTTP_TIMEOUT` | no | `10s`, range 1s–1m | Timeout applied to each internal HTTP request. |
| `TELEGRAM_UPDATE_WORKERS` | no | `4`, range 1–32 | Number of update workers. |
| `TELEGRAM_UPDATE_QUEUE_CAPACITY` | no | `16`, range 1–256 | Bounded queue capacity per worker. |

The process exposes `GET /health/live` and `GET /health/ready`. Readiness requires both User Service and Lessons Service readiness endpoints to return success. There is no inbound Telegram webhook endpoint and no need to expose this process through Gateway.


### Variables moved to other service owners

The following settings existed in the monolith but are intentionally not read by this process:

- `TELEGRAPH_ACCESS_TOKEN` belongs to Lessons Service, which owns Bible chapter content, Telegraph page publication, the chapter cache and its preparation worker.
- `CURATOR_REMINDER_FIRST_AFTER` (default 4h), `CURATOR_REMINDER_SECOND_AFTER` (default 24h) and `CURATOR_ESCALATION_AFTER` (default 48h) belong to User Service, which owns conversation delivery scheduling and curator reminders. Preserve the source ordering constraints: second reminder must be later than first, and escalation later than second.
- `NOTIFICATION_TELEGRAM_BOT_TOKEN` and `STAFF_PANEL_URL` belong to `notifications_bot`; the student bot must never send staff notifications or staff-panel links.
- `APP_ENV` and `E2E_DISABLE_TELEGRAM_BOT` were monolith test-harness switches and do not control this standalone process.

## Service ownership and integration status

The following are the exact contracts expected by the HTTP clients in this module. The destination service repositories were scaffolds at the migration base commit; these routes must be implemented by the corresponding service owners before the bot can perform business operations. A missing route, unavailable service, invalid token or malformed response is surfaced as an error; this bot does not emulate remote business state.

Every route below is internal-only and must validate `X-Internal-Service-Token`. Gateway must not proxy `/internal/` routes to public clients. User Service must derive the authenticated service identity from the token; student IDs in the request are not trusted as proof of end-user authentication. This bot is a trusted service adapter and must pass only Telegram identities obtained from a verified Telegram update.

### User Service

| Method and path | Request / response | Semantics |
|---|---|---|
| `POST /internal/v1/students/telegram/ensure` | Request: `{telegram_id, display_name, telegram_username?, preferred_name?}`. Response: `Student` (`id, telegram_id, display_name, telegram_username?, preferred_name?, account_status, registered_at, last_active_at?, updated_at`). | Idempotently find/create the student by immutable Telegram user ID and update Telegram profile metadata. Do not identify users by username. |
| `POST /internal/v1/students/{student_id}/curator/ensure` | Empty JSON object; success: 204/2xx. | Ensure automatic curator assignment using User Service eligibility rules. Telegram connection must not determine student registration eligibility. |
| `GET /internal/v1/students/{student_id}/course-mode-policy` | Response: `{policy: "choice"|"curator_only"}`. | Read course-mode policy derived from the student referral/assignment. |
| `GET /internal/v1/students/{student_id}/curator-assignment` | Response: `{has_active_curator: bool}`. | Return whether the student currently has an active curator. Lessons Service calls this contract before committing a curator-mode course run. |
| `POST /internal/v1/referrals/assignments` | `{student_id, referral_code}`; response: `{curator_staff_id, assigned, already_assigned, course_mode_policy}`. Header `Idempotency-Key`. | Validate and apply curator referral; preserve existing assignment conflict semantics. |
| `POST /internal/v1/referrals/lesson-assignments` | `{student_id, referral_code}`; response: `{curator_staff_id, course_id, course_title, lesson_id, lesson_title, assigned, already_assigned}`. Header `Idempotency-Key`. | Validate and apply lesson referral, returning the proposed course/lesson. |
| `POST /internal/v1/conversations/student-messages` | `{student_id, telegram_chat_id, telegram_message_id, body_text}`; response: `ConversationMessage`. Header `Idempotency-Key`. | Persist the student message and enqueue its normal curator delivery. Replay of the same Telegram message must not create another message. |
| `PATCH /internal/v1/students/{student_id}/interaction-mode` | One or both fields: `{chat_mode: bool, lesson_mode: bool}`; success: 204/2xx. | Persist the selected conversation/lesson mode. |
| `GET /internal/v1/students/{student_id}/interaction-mode?mode=chat` | Response: `{enabled: bool}`. | Read the durable chat mode. |
| `GET /internal/v1/students/{student_id}/profile` | Response: `{registered_at, unread_conversation_messages}`. | Return profile and conversation counters owned by User Service for the student cabinet. |
| `PUT /internal/v1/students/{student_id}/conversation` | Response: `Conversation`. | Idempotently get or create the student's conversation. |
| `GET /internal/v1/students/{student_id}/conversation/messages?conversation_id={id}&before_message_id={id}&limit={n}` | Response: `ConversationMessage[]`, newest-first. | Return only messages belonging to that student and conversation. |
| `POST /internal/v1/students/{student_id}/conversations/{conversation_id}/read` | Empty JSON object; response: `{marked_read_count: number}`. | Mark the student's visible conversation messages as read. |
| `POST /internal/v1/telegram/update-receipts/claim` | `{bot_key: "learning", update_id}`; response: `{token, claimed, processed}`. | Atomically claim the unique `(bot_key, update_id)` receipt. Use a five-minute lease. Keep the existing bot key `learning` so receipts remain in the same logical namespace as the monolith. Remove completed receipts after 48 hours (and only after the existing retention window); expired unprocessed claims become claimable again. A completed receipt returns `processed=true`; a live claim owned elsewhere returns `claimed=false`. |
| `POST /internal/v1/telegram/update-receipts/complete` | `{bot_key: "learning", update_id, token}`; success: 204/2xx. | Mark processed only when the matching claim token is still current. |
| `POST /internal/v1/telegram/update-receipts/release` | `{bot_key: "learning", update_id, token}`; success: 204/2xx. | Release only the matching unprocessed claim; stale tokens must not release a newer claim. |
| `POST /internal/v1/conversation-deliveries/student/claim` | `{channel: "telegram", lease_seconds}`; response: `StudentDelivery`; no due item: 404. | Claim only curator replies addressed to students, never staff/admin notifications. The delivery lease must be durable. |
| `POST /internal/v1/conversation-deliveries/student/{delivery_id}/sent` | Empty JSON object; success: 204/2xx. | Mark the claimed student reply as sent. |
| `POST /internal/v1/conversation-deliveries/student/{delivery_id}/retry` | `{error_code, retry_after_seconds}`; success: 204/2xx. | Schedule a retry for a transient Telegram delivery error. |
| `POST /internal/v1/conversation-deliveries/student/{delivery_id}/defer` | `{defer_until: RFC3339}`; success: 204/2xx. | Defer the student reply while the student is in lesson mode; the source worker postpones it by one minute. |
| `POST /internal/v1/conversation-deliveries/student/{delivery_id}/failed` | `{error_code}`; success: 204/2xx. | Mark a permanently undeliverable student reply as failed. |

The `StudentDelivery` response contains `{id, conversation_id, recipient_chat_id, body_text, message_sender_display_name, student_in_lesson_mode, preparation_error_code, attempt_count, created_at}`. The worker preserves the source curator author label, does not deliver while the student is in lesson mode, and honours preparation failures before sending. The worker sends this message through the student bot token only. Telegram does not expose a send-message idempotency key; a process crash after Telegram accepts a message but before User Service records `sent` can cause a duplicate on lease expiry. This is an unavoidable delivery ambiguity and must be monitored.

### Lessons Service

| Method and path | Request / response | Semantics |
|---|---|---|
| `GET /internal/v1/catalog/courses` | Response: `Course[]`. | List student-visible published courses. |
| `GET /internal/v1/catalog/course-categories` | Response: `CourseCategory[]`. | List categories containing student-visible published courses. |
| `GET /internal/v1/catalog/courses/{course_id}` | Response: `Course`. | Read a published course. |
| `GET /internal/v1/catalog/courses/{course_id}/lessons` | Response: `Lesson[]`. | List published lessons in the course. |
| `GET /internal/v1/catalog/lessons/{lesson_id}` | Response: `Lesson`. | Read published lesson metadata. |
| `GET /internal/v1/catalog/courses/{course_id}/lessons/{lesson_id}` | Response: `Lesson`. | Verify that a published lesson belongs to the selected course. |
| `GET /internal/v1/catalog/lessons/{lesson_id}/detail` | Response: `{lesson: Lesson, questions: LessonQuestion[]}`. | Read student-safe question content; never return expected answers, grading criteria or internal evaluator notes. |
| `GET /internal/v1/catalog/courses/{course_id}/lessons/{lesson_id}/detail` | Response: same `LessonDetail`. | Course-scoped lesson detail. |
| `POST /internal/v1/students/{student_id}/course-enrollments` | `{course_id, mode: "ai"|"curator"}`; response: `CourseEnrollmentProgress`. | Start or resume the course run. The same student/course/mode request must return the same run (idempotent replay); enforce one active course and persist the selected mode. For `mode=curator`, verify the current active assignment through User Service `GET /internal/v1/students/{student_id}/curator-assignment` over the internal HTTP contract (never query User Service tables directly). On HTTP 409 with `code: active_course`, return the current `CourseEnrollmentProgress` fields in the response body so the bot can render the already-active course. |
| `GET /internal/v1/students/{student_id}/course-enrollments/active` | Response: `CourseEnrollmentProgress`. | Return the active course run; 404 if none. |
| `GET /internal/v1/students/{student_id}/course-enrollments/{run_id}/lessons` | Response: `CourseEnrollmentLesson[]`. | Return the immutable lesson list and statuses for the run. |
| `POST /internal/v1/students/{student_id}/course-enrollments/{run_id}/lessons/{lesson_id}/start` | `{course_id}`; response: `Progress`. | Verify course membership, sequential access and active run before opening the lesson. Repeating the same run/lesson start must return the existing enrollment instead of creating a duplicate. |
| `POST /internal/v1/students/{student_id}/learning/enrollments` | `{lesson_id, mode}`; response: `Progress`. | Compatibility path for a lesson start when the run API is not used. Production course flows use the course-run routes. |
| `GET /internal/v1/students/{student_id}/learning/enrollments/{enrollment_id}/progress` | Response: `Progress`. | Read authoritative answer and question progress. |
| `POST /internal/v1/students/{student_id}/learning/enrollments/{enrollment_id}/questions/{question_id}/open` | Response: `NavigationState`. | Open a question and return saved answer state. |
| `GET /internal/v1/students/{student_id}/learning/enrollments/{enrollment_id}/current-question?expected_question_id={id}` | Response: `NavigationState`. | Read the current question without changing the saved position; reject stale expected positions with conflict and return the current snapshot when supported. |
| `POST /internal/v1/students/{student_id}/learning/enrollments/{enrollment_id}/navigate` | Request: `{step: -1|0|1, expected_question_id?}`; response: `NavigationState`. | Atomically compare the expected question, update navigation position and return the authoritative snapshot. On HTTP 409 for a stale callback, include the current `NavigationState` fields plus `code` and `stale_callback: true` in the response body; the client decodes this snapshot while propagating `ErrConflict`. |
| `GET /internal/v1/students/{student_id}/learning/current-question` | Response: `NavigationState`. | Restore the current open text question for the student. |
| `POST /internal/v1/students/{student_id}/learning/enrollments/{enrollment_id}/answers` | `{question_id, answer_text, selected_option_ids, idempotency_key}`; response: `{answer: SavedAnswer, progress: Progress}`. Header `Idempotency-Key`. | Validate answer type/options, save answer and answer attempt, and return authoritative progress. Replaying a key with identical payload returns the original result; conflicting payload must be rejected. |
| `POST /internal/v1/students/{student_id}/learning/enrollments/{enrollment_id}/complete` | Empty JSON object; response: `Enrollment`. | Complete only after all lesson questions have saved answers. Repeating completion for an already-completed enrollment returns the existing completed state. |
| `GET /internal/v1/students/{student_id}/learning/cabinet` | Response: `LearningCabinet` (`{completed_courses, completed_lessons, courses: StudentCabinetCourse[]}`). | Return course progress owned by Lessons Service. The bot combines this with User Service profile/conversation counters; Lessons Service must not read User Service tables. |
| `GET /internal/v1/bible/chapters/{book_id}/{chapter}/telegraph-link?translation=synodal` | Response: `{page_url: "https://telegra.ph/..." }`; not-yet-prepared page: 404. | Read a prepared chapter link. Chapter content, Telegraph publication, persistent cache and the preparation worker remain Lessons Service responsibilities; this bot never queries Bible tables or publishes directly. |

A `NavigationState` response has `{question, saved_answer?, latest_attempt?, progress, stale_callback?}`. A `SubmissionResult` has `{answer, progress}`. The bot composes `StudentCabinet` from the User Service `StudentProfile` and Lessons Service `LearningCabinet`. The DTOs in `internal/models` define the JSON field names used by this client.

### Error mapping

Internal API error bodies use `{code, error?, message?}`. For stateful 409 responses, the body also contains the typed current-state fields described above. The clients map service statuses to stable handler errors: 404 → `ErrNotFound`; 400/422 → `ErrInvalidInput`; 409 → `ErrConflict` (or a known conflict code such as `active_course`, `no_curator`, `no_next_question`); 429 → `ErrRateLimited`. Other failures remain errors. Only GET/HEAD requests receive bounded automatic retries for transport errors, 429 and 5xx. Mutating POST/PATCH requests are not automatically retried; operations requiring replay safety use explicit idempotency keys and server-side idempotency.

## Migration boundaries

- Staff notification bot, staff Telegram account binding and staff-event notification worker are excluded and belong to `notifications_bot`.
- PostgreSQL connection pools, direct queries, SQL migrations and database schemas are intentionally not part of this module.
- Telegram Bot API polling, per-chat update serialization, callback acknowledgement cache, text rate limiting, student registration, referrals, course/lesson navigation, answer submission, cabinet, chat mode/history, durable update receipt client and student-only reply delivery are in this module.
- Full chapter preparation is not run in this process. Lessons Service must continue publishing and caching chapter pages and serve the read contract above.
