# PostgreSQL logical ERD (repository-derived)

**Baseline:** `e70fee4df040249ec2451ed8a3a54d4aaffd5a12`  
**Status:** logical map from SQL references only; not a statement of existing PostgreSQL constraints.

The diagrams below show relationships visible in repository joins/inserts. They are **logical relationships**, not confirmed FOREIGN KEY constraints. The current repository contains no table DDL or migrations.

## 1. Auth domain

```mermaid
erDiagram
    STAFF_ACCOUNTS ||--o{ STAFF_SESSIONS : owns
    STAFF_ACCOUNTS ||--o{ STAFF_MFA_CHALLENGES : challenges
    STAFF_ACCOUNTS ||--o{ STAFF_MFA_RECOVERY_CODES : has
    STAFF_ACCOUNTS ||--o{ STAFF_MFA_DEVICE_ROTATIONS : rotates
    STAFF_ACCOUNTS ||--o{ STAFF_ROLE_ASSIGNMENTS : receives
    STAFF_ROLES ||--o{ STAFF_ROLE_ASSIGNMENTS : assigned
    STAFF_ACCOUNTS o|--o{ AUDIT_EVENTS : actor

    STAFF_ACCOUNTS {
        bigint id PK
        text display_name
        text email
        text password_hash
        text account_status
        bigint auth_version
        boolean mfa_enabled
        bytea mfa_secret_ciphertext
    }
    STAFF_ROLES {
        bigint id PK
        text role_code
    }
    STAFF_ROLE_ASSIGNMENTS {
        bigint id PK
        bigint staff_id FK
        bigint role_id FK
        bigint granted_by_staff_id
        timestamptz revoked_at
    }
    STAFF_SESSIONS {
        bigint staff_id FK
        bytea token_hash
        bytea csrf_token_hash
        timestamptz expires_at
        timestamptz revoked_at
    }
    STAFF_MFA_CHALLENGES {
        bytea token_hash
        bigint staff_id FK
        bigint auth_version
        text challenge_type
        bytea pending_secret_ciphertext
    }
    STAFF_MFA_RECOVERY_CODES {
        bigint staff_id FK
        bytea code_hash
    }
    STAFF_MFA_DEVICE_ROTATIONS {
        bigint staff_id FK
        bytea pending_secret_ciphertext
        timestamptz expires_at
    }
    AUDIT_EVENTS {
        bigint actor_staff_id
        text action
        text entity_type
        bigint entity_id
        jsonb details
    }
```

## 2. User domain

Staff IDs below are Auth-issued identifiers. The current SQL reads Auth-owned `staff_accounts` and role tables directly; this cross-domain access is a known gap and is not the target design.

```mermaid
erDiagram
    STUDENTS ||--o{ STUDENT_CURATOR_ASSIGNMENTS : assigned
    STUDENTS ||--o{ CONVERSATIONS : opens
    CONVERSATIONS ||--o{ CONVERSATION_PARTICIPANTS : contains
    CONVERSATIONS ||--o{ CONVERSATION_MESSAGES : contains
    CONVERSATION_MESSAGES ||--o{ CONVERSATION_MESSAGE_DELIVERIES : delivered
    CONVERSATION_MESSAGES ||--o{ CONVERSATION_MESSAGE_READS : read
    STUDENTS ||--o{ STUDENT_CHAT_MODES : configures
    STUDENTS ||--o{ STAFF_REFERRAL_CODES : referred_by_context
    STAFF_ACCOUNTS ||--o{ STUDENT_CURATOR_ASSIGNMENTS : curates
    STAFF_ACCOUNTS ||--o{ STAFF_REFERRAL_CODES : owns
    STAFF_ACCOUNTS ||--o{ STAFF_TELEGRAM_LINK_TOKENS : links
    STAFF_ACCOUNTS ||--o| STAFF_NOTIFICATION_PREFERENCES : configures

    STUDENTS {
        bigint id PK
        bigint telegram_id
        text display_name
        text telegram_username
        text preferred_name
        text account_status
        text course_mode_policy
        timestamptz registered_at
        timestamptz last_active_at
    }
    STUDENT_CURATOR_ASSIGNMENTS {
        bigint id PK
        bigint student_id FK
        bigint curator_staff_id
        text status
        timestamptz assigned_at
    }
    CONVERSATIONS {
        bigint id PK
        bigint student_id FK
        bigint assigned_curator_staff_id
        text status
        timestamptz created_at
        timestamptz updated_at
    }
    CONVERSATION_PARTICIPANTS {
        bigint conversation_id FK
        bigint student_id
        bigint staff_id
        timestamptz joined_at
        timestamptz left_at
    }
    CONVERSATION_MESSAGES {
        bigint id PK
        bigint conversation_id FK
    }
    CONVERSATION_MESSAGE_DELIVERIES {
        bigint id PK
        bigint message_id FK
        bigint recipient_staff_id
        text channel
        text delivery_status
        integer attempt_count
        timestamptz next_attempt_at
        timestamptz locked_at
    }
    CONVERSATION_MESSAGE_READS {
        bigint message_id FK
        bigint participant_id
    }
    CONVERSATION_RESPONSE_WAITS {
        bigint id PK
        bigint conversation_id FK
        bigint curator_staff_id
        bigint generation
    }
    STUDENT_CHAT_MODES {
        bigint student_id FK
    }
    STAFF_REFERRAL_CODES {
        bigint staff_id
        text code
        text curator_only_code
        bytea legacy_code_hmac
    }
    STAFF_TELEGRAM_LINK_TOKENS {
        bigint staff_id
        bytea token_hash
        timestamptz expires_at
    }
    STAFF_NOTIFICATION_PREFERENCES {
        bigint staff_id
        boolean notifications_enabled
        boolean reminders_enabled
        text timezone
    }
    TELEGRAM_UPDATE_RECEIPTS {
        text bot_key
        bigint update_id
        uuid processing_token
        timestamptz lease_until
        timestamptz processed_at
    }
    STAFF_EVENT_NOTIFICATION_DELIVERIES {
        bigint id PK
        text event_type
        text delivery_status
        integer attempt_count
        timestamptz next_attempt_at
        timestamptz locked_at
    }
```

The repository also references `staff_lesson_referral_codes` and `staff_audit_events`. Their complete attributes and relations must be recorded from their full SQL statements before DDL. The User service's generic writes to `audit_events` are a separate ownership conflict.

## 3. Lessons domain

Student and staff identifiers are supplied by User/Auth service contracts. They are not represented here as cross-domain foreign keys.

```mermaid
erDiagram
    COURSE_CATEGORIES ||--o{ COURSES : categorizes
    COURSES ||--o{ COURSE_LESSONS : orders
    LESSONS ||--o{ COURSE_LESSONS : included
    LESSONS ||--o{ LESSON_VERSIONS : versioned
    LESSON_VERSIONS ||--o{ LESSON_QUESTIONS : contains
    LESSON_QUESTIONS ||--o{ QUESTION_OPTIONS : offers
    LESSON_QUESTIONS ||--o{ QUESTION_CRITERIA : evaluated_by
    LESSON_QUESTIONS ||--o{ QUESTION_COMMON_MISTAKES : explains
    LESSON_QUESTIONS ||--o{ QUESTION_BIBLE_PASSAGES : cites
    BIBLE_PASSAGES ||--o{ QUESTION_BIBLE_PASSAGES : referenced
    COURSES ||--o{ COURSE_ENROLLMENTS : enrolled
    COURSE_ENROLLMENTS ||--o{ COURSE_ENROLLMENT_LESSONS : snapshots
    LESSONS ||--o{ COURSE_ENROLLMENT_LESSONS : snapshot_lesson
    LESSON_VERSIONS ||--o{ COURSE_ENROLLMENT_LESSONS : snapshot_version
    LESSON_ENROLLMENTS ||--o{ STUDENT_ANSWERS : collects
    STUDENT_ANSWERS ||--o{ STUDENT_ANSWER_OPTIONS : selects
    STUDENT_ANSWERS ||--o{ ANSWER_ATTEMPTS : submitted
    ANSWER_ATTEMPTS ||--o{ ANSWER_ATTEMPT_OPTIONS : submitted_options
    ANSWER_ATTEMPTS ||--o{ ANSWER_ATTEMPT_REVIEWS : reviewed

    COURSE_CATEGORIES {
        bigint id PK
        text title
        integer sort_order
    }
    COURSES {
        bigint id PK
        bigint category_id
        text slug
        text title
        text status
        timestamptz published_at
    }
    COURSE_LESSONS {
        bigint course_id
        bigint lesson_id
        integer position
    }
    LESSONS {
        bigint id PK
    }
    LESSON_VERSIONS {
        bigint id PK
        bigint lesson_id
        integer version_number
        text title
        text status
        timestamptz published_at
    }
    LESSON_QUESTIONS {
        bigint id PK
        bigint lesson_version_id
        integer question_number
        text answer_type
    }
    QUESTION_OPTIONS {
        bigint id PK
        bigint question_id
        text option_key
        integer sort_order
        boolean is_correct
    }
    QUESTION_CRITERIA {
        bigint id PK
        bigint question_id
    }
    QUESTION_COMMON_MISTAKES {
        bigint id PK
        bigint question_id
    }
    BIBLE_PASSAGES {
        bigint id PK
        text book_name
        integer chapter
        integer start_verse
        integer end_verse
        text translation_name
    }
    QUESTION_BIBLE_PASSAGES {
        bigint question_id
        bigint passage_id
    }
    COURSE_ENROLLMENTS {
        bigint id PK
        bigint student_id
        bigint course_id
        integer run_number
        bigint curator_staff_id
        text status
    }
    COURSE_ENROLLMENT_LESSONS {
        bigint id PK
        bigint course_enrollment_id
        bigint lesson_id
        bigint lesson_version_id
        integer position
    }
    LESSON_ENROLLMENTS {
        bigint id PK
        bigint student_id
        bigint lesson_id
        bigint lesson_version_id
        bigint course_enrollment_id
        text status
    }
    STUDENT_ANSWERS {
        bigint id PK
        bigint enrollment_id
        bigint lesson_version_id
        bigint question_id
        text answer_text
    }
    STUDENT_ANSWER_OPTIONS {
        bigint answer_id
        bigint question_id
        bigint option_id
    }
    ANSWER_ATTEMPTS {
        bigint id PK
        bigint answer_id
        bigint enrollment_id
        bigint lesson_version_id
        bigint question_id
        uuid idempotency_key
        text processing_status
    }
    ANSWER_ATTEMPT_OPTIONS {
        bigint attempt_id
        bigint question_id
        bigint option_id
    }
    ANSWER_ATTEMPT_REVIEWS {
        bigint id PK
        bigint attempt_id
    }
```

Additional Lessons-owned records: `bible_chapters`, `bible_chapter_telegraph_links`, `bible_chapter_telegraph_jobs`, and the generic `audit_events` reference.

## 4. Boundary notes

- The diagrams show query-level relationships only. Confirm all exact key names, nullability, delete behavior and cardinality from the complete SQL/domain model before making them physical constraints.
- Do not add a foreign key from Lessons enrollment student IDs to User's `students` table or a foreign key to Auth staff tables merely because IDs are stored. Ownership is enforced through authenticated service contracts unless an explicit shared-database invariant is designed and approved.
- `audit_events` is used by three services today. It must not be assigned to one service without migrating the other writers/readers.
- The current User SQL contains explicit `public.*` references and the Auth readiness check expects `public.*`; any schema move needs a complete query/search_path compatibility pass.
