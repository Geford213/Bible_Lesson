# Gateway public API inventory

Source of truth: Quantum103/Telegramm-Bot at commit
320948d0c9c3abd5eca55facce1a64d85a2ce3e6. Derived from
backend/internal/httpserver/handlers.go and backend/internal/httpserver/miniapp.go.
This table lists the original registered public routes. Gateway does not recreate
handlers or translate request/response DTOs.

## Public health endpoints

| Method | Public path | Owner | Proxy behavior | Authentication |
| --- | --- | --- | --- | --- |
| GET | /health/live | Gateway | Answered locally | None |
| GET | /health/ready | Gateway | Answered locally | None |

## Auth Service

| Method | Public path | Owner | Proxy behavior | Authentication |
| --- | --- | --- | --- | --- |
| POST | /api/v1/staff/auth/login | auth-service | Transparent HTTP proxy | Credentials; login limiter; MFA challenge flow |
| POST | /api/v1/staff/auth/mfa/verify | auth-service | Transparent HTTP proxy | MFA challenge; sensitive-action rate limiting |
| GET | /api/v1/staff/auth/me | auth-service | Preserve staff cookies | Valid staff session |
| POST | /api/v1/staff/auth/password | auth-service | Preserve cookies, CSRF and body | Staff session, same-origin/CSRF and sensitive-action reauthentication |
| GET | /api/v1/staff/auth/mfa/status | auth-service | Preserve staff cookies | Valid staff session |
| POST | /api/v1/staff/auth/mfa/device/rotation/start | auth-service | Preserve cookies, CSRF and body | Staff session, CSRF and sensitive-action reauthentication |
| POST | /api/v1/staff/auth/mfa/device/rotation/complete | auth-service | Preserve cookies, CSRF and body | Staff session, CSRF and sensitive-action reauthentication |
| POST | /api/v1/staff/auth/mfa/device/rotation/cancel | auth-service | Preserve cookies, CSRF and body | Staff session, CSRF and sensitive-action reauthentication |
| POST | /api/v1/staff/auth/mfa/recovery-codes/rotate | auth-service | Preserve cookies, CSRF and body | Staff session, CSRF and sensitive-action reauthentication |
| GET | /api/v1/staff/auth/sessions | auth-service | Preserve staff cookies | Valid staff session |
| DELETE | /api/v1/staff/auth/sessions/{sessionID} | auth-service | Preserve path parameter and body | Staff session, CSRF and sensitive-action reauthentication |
| POST | /api/v1/staff/auth/sessions/revoke-others | auth-service | Preserve cookies, CSRF and body | Staff session, CSRF and sensitive-action reauthentication |
| POST | /api/v1/staff/auth/logout | auth-service | Preserve cookies and response Set-Cookie | Staff logout/session validation performed by Auth Service |
| POST | /api/v1/miniapp/auth/session | auth-service | Preserve Telegram init-data header and Set-Cookie | Signed Telegram Web App initData; replay protection |
| GET | /api/v1/miniapp/auth/session | auth-service | Preserve Telegram init-data header and cookies | Signed Telegram Web App initData bound to a live session |
| POST | /api/v1/miniapp/auth/logout | auth-service | Preserve cookie and response Set-Cookie | Session cookie revocation |

## User Service

| Method | Public path | Owner | Proxy behavior | Authentication |
| --- | --- | --- | --- | --- |
| GET | /api/v1/staff/admin/staff | user-service | Transparent HTTP proxy | Staff session, administrator role |
| POST | /api/v1/staff/admin/staff | user-service | Preserve cookies, CSRF and body | Staff session, administrator role, CSRF and sensitive-action checks |
| POST | /api/v1/staff/admin/staff/{staffID}/roles | user-service | Preserve path parameter and body | Staff session, administrator role, CSRF and access-control reauthentication |
| DELETE | /api/v1/staff/admin/staff/{staffID}/roles/{roleCode} | user-service | Preserve path parameters and body | Staff session, administrator role, CSRF and access-control reauthentication |
| PATCH | /api/v1/staff/admin/staff/{staffID}/status | user-service | Preserve path parameter, body and method | Staff session, administrator role, CSRF and access-control reauthentication |
| POST | /api/v1/staff/admin/staff/{staffID}/reset-password | user-service | Preserve path parameter and body | Staff session, administrator role, CSRF and credential-reset reauthentication |
| POST | /api/v1/staff/admin/staff/{staffID}/reset-mfa | user-service | Preserve path parameter and body | Staff session, administrator role, CSRF and credential-reset reauthentication |
| GET | /api/v1/staff/admin/students | user-service | Transparent HTTP proxy | Staff session, administrator role |
| PUT | /api/v1/staff/admin/students/{studentID}/curator | user-service | Preserve path parameter and body | Staff session, administrator role, CSRF and assignment reauthentication |
| DELETE | /api/v1/staff/admin/students/{studentID}/curator | user-service | Preserve path parameter and body | Staff session, administrator role, CSRF and assignment reauthentication |
| GET | /api/v1/staff/admin/audit-events | user-service | Transparent HTTP proxy | Staff session, administrator role |
| POST | /api/v1/staff/students/{studentID}/conversation | user-service | Preserve path parameter and body | Staff session, curator or administrator role and assignment scope |
| PUT | /api/v1/staff/students/{studentID}/label | user-service | Preserve path parameter and body | Staff session, curator or administrator role, CSRF and student-data reauthentication |
| GET | /api/v1/staff/conversations | user-service | Transparent HTTP proxy | Staff session, curator role and assignment scope |
| GET | /api/v1/staff/conversations/unread | user-service | Transparent HTTP proxy | Staff session, curator role and assignment scope |
| GET (WebSocket) | /api/v1/staff/conversations/events | user-service | Preserve Connection: Upgrade, Upgrade, cookies and WebSocket frames | Same-origin, staff session, curator role; live session revalidation and connection limit |
| GET | /api/v1/staff/conversations/{conversationID}/messages | user-service | Preserve path parameter and query | Staff session, curator role and assignment scope |
| POST | /api/v1/staff/conversations/{conversationID}/messages | user-service | Preserve path parameter and body | Staff session, curator role, assignment scope and CSRF |
| POST | /api/v1/staff/conversations/{conversationID}/read | user-service | Preserve path parameter and body | Staff session, curator role and assignment scope |
| GET | /api/v1/staff/telegram/status | user-service | Transparent HTTP proxy | Staff session and notification authorization |
| GET | /api/v1/staff/telegram/notifications | user-service | Transparent HTTP proxy | Staff session and notification authorization |
| GET | /api/v1/staff/telegram/preferences | user-service | Transparent HTTP proxy | Staff session and notification authorization |
| PUT | /api/v1/staff/telegram/preferences | user-service | Preserve method, body and CSRF headers | Staff session, notification authorization and CSRF |
| POST | /api/v1/staff/telegram/link-token | user-service | Preserve body and CSRF headers | Staff session, notification authorization, CSRF and Telegram-link reauthentication |
| GET | /api/v1/staff/referral-link | user-service | Transparent HTTP proxy | Staff session and curator role |
| POST | /api/v1/staff/referral-link | user-service | Preserve body and CSRF headers | Staff session, curator role, CSRF and referral-link reauthentication |
| POST | /api/v1/staff/referral-link/lesson | user-service | Preserve body and CSRF headers | Staff session, curator role, CSRF and referral-link reauthentication |
| POST | /api/v1/miniapp/registration | user-service | Preserve Mini App session cookies and signed init-data header | Valid Mini App session and same-origin request checks |
| GET | /api/v1/miniapp/privacy/export | user-service | Preserve Mini App cookies and download response headers | Valid Mini App session and Telegram identity binding |
| DELETE | /api/v1/miniapp/privacy/data | user-service | Preserve Mini App cookies and body | Valid Mini App session, Telegram identity binding and explicit DELETE confirmation |
| GET | /api/v1/miniapp/conversation | user-service | Preserve Mini App cookies | Valid Mini App session and Telegram identity binding |
| POST | /api/v1/miniapp/conversation/read | user-service | Preserve Mini App cookies, CSRF/origin metadata and body | Valid Mini App session and same-origin request checks |
| GET | /api/v1/miniapp/conversation/unread | user-service | Preserve Mini App cookies | Valid Mini App session and Telegram identity binding |
| GET | /api/v1/miniapp/conversation/messages | user-service | Preserve Mini App cookies and query | Valid Mini App session and Telegram identity binding |
| POST | /api/v1/miniapp/conversation/messages | user-service | Preserve Mini App cookies, body and origin metadata | Valid Mini App session and same-origin request checks |

## Lessons

| Method | Public path | Owner | Proxy behavior | Authentication |
| --- | --- | --- | --- | --- |
| GET | /api/v1/courses | lessons | Transparent HTTP proxy | Public catalog |
| GET | /api/v1/courses/{courseID} | lessons | Preserve path parameter and query | Public catalog |
| GET | /api/v1/courses/{courseID}/lessons | lessons | Preserve path parameter and query | Public catalog |
| GET | /api/v1/courses/{courseID}/lessons/{lessonID} | lessons | Preserve path parameters and query | Public catalog |
| GET | /api/v1/lessons/{lessonID} | lessons | Preserve path parameter and query | Public catalog |
| GET | /api/v1/staff/admin/dashboard/statistics | lessons | Transparent HTTP proxy | Staff session, administrator role |
| GET | /api/v1/staff/admin/course-categories | lessons | Transparent HTTP proxy | Staff session, administrator role |
| POST | /api/v1/staff/admin/course-categories | lessons | Preserve body and CSRF headers | Staff session, administrator role, CSRF and content-write reauthentication |
| GET | /api/v1/staff/admin/courses | lessons | Transparent HTTP proxy | Staff session, administrator role |
| POST | /api/v1/staff/admin/courses | lessons | Preserve body and CSRF headers | Staff session, administrator role, CSRF and content-write reauthentication |
| GET | /api/v1/staff/admin/courses/{courseID}/lessons | lessons | Preserve path parameter and query | Staff session, administrator role |
| POST | /api/v1/staff/admin/courses/{courseID}/lessons | lessons | Preserve path parameter, body and CSRF headers | Staff session, administrator role, CSRF and content-write reauthentication |
| POST | /api/v1/staff/admin/courses/{courseID}/publish | lessons | Preserve path parameter, body and CSRF headers | Staff session, administrator role, CSRF and publish reauthentication |
| POST | /api/v1/staff/admin/lessons/{lessonID}/revisions | lessons | Preserve path parameter, body and CSRF headers | Staff session, administrator role, CSRF and content-write reauthentication |
| PUT | /api/v1/staff/admin/lesson-versions/{versionID} | lessons | Preserve path parameter, body and method | Staff session, administrator role, CSRF and content-write reauthentication |
| GET | /api/v1/staff/admin/lesson-versions/{versionID}/questions | lessons | Preserve path parameter and query | Staff session, administrator role |
| POST | /api/v1/staff/admin/lesson-versions/{versionID}/questions | lessons | Preserve path parameter, body and CSRF headers | Staff session, administrator role, CSRF and content-write reauthentication |
| PUT | /api/v1/staff/admin/lesson-versions/{versionID}/questions/{questionID} | lessons | Preserve path parameters, body and method | Staff session, administrator role, CSRF and content-write reauthentication |
| POST | /api/v1/staff/admin/lesson-versions/{versionID}/publish | lessons | Preserve path parameter, body and CSRF headers | Staff session, administrator role, CSRF and publish reauthentication |
| GET | /api/v1/staff/courses | lessons | Transparent HTTP proxy | Staff session, curator or administrator role |
| GET | /api/v1/staff/courses/{courseID}/lessons | lessons | Preserve path parameter and query | Staff session, curator or administrator role |
| GET | /api/v1/staff/course-learning/review-queue | lessons | Transparent HTTP proxy | Staff session, curator course-learning authorization |
| GET | /api/v1/staff/course-learning/students | lessons | Transparent HTTP proxy | Staff session, curator or administrator role and assignment scope |
| GET | /api/v1/staff/course-learning/students/{studentID}/courses/{courseEnrollmentID}/lessons | lessons | Preserve path parameters and query | Staff session, curator course-learning authorization and assignment scope |
| GET | /api/v1/staff/course-learning/students/{studentID}/courses/{courseEnrollmentID}/lessons/{lessonID}/answers | lessons | Preserve path parameters and query | Staff session, curator course-learning authorization and assignment scope |
| POST | /api/v1/staff/course-learning/students/{studentID}/courses/{courseEnrollmentID}/lessons/{lessonID}/approve | lessons | Preserve path parameters and body | Staff session, curator course-learning authorization, CSRF and review reauthentication |
| POST | /api/v1/staff/course-learning/attempts/{attemptID}/review | lessons | Preserve path parameter and body | Staff session, curator course-learning authorization, CSRF and review reauthentication |
| GET | /api/v1/miniapp/bootstrap | lessons | Preserve Mini App cookies and signed init-data header | Valid Mini App session and Telegram identity binding |
| GET | /api/v1/miniapp/courses/{courseID} | lessons | Preserve path parameter and Mini App cookies | Valid Mini App session |
| POST | /api/v1/miniapp/courses/{courseID}/start | lessons | Preserve path parameter, cookies and body | Valid Mini App session and same-origin request checks |
| GET | /api/v1/miniapp/course-runs/{runID}/lessons | lessons | Preserve path parameter and cookies | Valid Mini App session |
| POST | /api/v1/miniapp/course-runs/{runID}/lessons/{lessonID}/start | lessons | Preserve path parameters, cookies and body | Valid Mini App session and same-origin request checks |
| GET | /api/v1/miniapp/lesson-enrollments/{enrollmentID}/questions/{questionID} | lessons | Preserve path parameters and cookies | Valid Mini App session |
| POST | /api/v1/miniapp/lesson-enrollments/{enrollmentID}/questions/{questionID}/answer | lessons | Preserve path parameters, cookies and body | Valid Mini App session and same-origin request checks |
| POST | /api/v1/miniapp/lesson-enrollments/{enrollmentID}/questions/navigate | lessons | Preserve path parameter, cookies and body | Valid Mini App session and same-origin request checks |
| POST | /api/v1/miniapp/lesson-enrollments/{enrollmentID}/complete | lessons | Preserve path parameter, cookies and body | Valid Mini App session and same-origin request checks |

## importDOCX

| Method | Public path | Owner | Proxy behavior | Authentication |
| --- | --- | --- | --- | --- |
| POST | /api/v1/staff/admin/import/docx/preview | importDOCX | Preserve multipart body, headers, cookies and response | Staff session, administrator role, CSRF and content-write reauthentication |
| POST | /api/v1/staff/admin/courses/{courseID}/import/docx | importDOCX | Preserve multipart body, path parameter, cookies and response | Staff session, administrator role, CSRF and content-write reauthentication |

## Proxy invariants

- Gateway preserves method, full path, raw query, request body, end-to-end headers, cookies, response status, response body, response headers and Set-Cookie.
- The X-Internal-Service-Token header is overwritten with the Gateway's configured secret on every proxied request. A client-supplied value is never forwarded.
- /internal and /internal/… are blocked at the public edge.
- Route definitions are sorted by descending specificity. The nested course DOCX import pattern therefore wins over the wider lessons course-authoring route.
- WebSocket Upgrade is handled by Go's httputil.ReverseProxy; streaming responses are flushed immediately (FlushInterval = -1).
- The source contains a WebSocket endpoint at /api/v1/staff/conversations/events. No separate SSE handler is registered in the source HTTP router; SSE responses from service endpoints are nevertheless streamed without response buffering.
- Gateway does not perform staff/Mini App authentication or role checks. It forwards original authentication cookies and browser security headers so the owning service can enforce the source contract.
