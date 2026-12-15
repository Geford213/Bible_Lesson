# Security hardening — Stage 3 (staff MFA)

Stage 3 implements mandatory authenticator-based MFA for every staff account.

## Sign-in flow

1. Staff enter their email and password.
2. The server verifies the password and returns a random five-minute MFA challenge. It does **not** create a staff session at this stage.
3. Accounts without MFA are directed through first-time TOTP enrollment. The panel displays a secret and an `otpauth://` URI for manual import into a TOTP application.
4. The staff member enters the current six-digit code. Only then does the backend enable MFA and create the staff session.
5. The backend returns ten one-time recovery codes once. The staff member must save them securely; the database stores only their SHA-256 digests.

For later sign-ins, a valid TOTP code or one unused recovery code completes the challenge. Recovery codes are consumed atomically. The backend stores the last accepted TOTP time counter, so the same TOTP code cannot be replayed.

Challenges expire after five minutes and accept at most five failed verification attempts. Existing sessions are revoked when migration 000018 is applied.

## Encryption key

Generate an independent AES-256 key:

```sh
openssl rand -base64 32
```

Set the result as `STAFF_MFA_ENCRYPTION_KEY` in the server's secret environment and local `.env`. Do not add the actual value to Git. The backend refuses to start if the value is missing, malformed, or does not decode to exactly 32 bytes.

The key encrypts TOTP seeds using AES-256-GCM. Keep it stable across container rebuilds and back it up separately from the PostgreSQL data. Losing the key prevents decryption of enrolled TOTP seeds. Users can still enter unused recovery codes; users without one require a controlled operator-assisted reset. Automated key rotation and self-service recovery-code regeneration are not included in this stage.

## Deployment

Do not deploy the code before setting the key. For an existing installation, use a short maintenance window:

1. Add `STAFF_MFA_ENCRYPTION_KEY` to the server's `.env`.
2. Stop the backend: `docker compose stop backend`.
3. Apply the migration: `docker compose run --rm migrate`.
4. Rebuild and start the application: `docker compose up -d --build backend frontend`.

The migration revokes all existing staff sessions. Each staff member must authenticate again and either enroll an authenticator or verify with their already-enrolled factor. Do not remove PostgreSQL or Redis volumes.

## Security scope

The implementation uses standard-library TOTP (HMAC-SHA1, six digits, 30-second period), AES-GCM seed encryption, SHA-256 challenge/recovery digests, one-time challenges, bounded attempts, and transactional session issuance. It has not been independently penetration-tested; reverse-proxy/TLS/firewall settings, key backup, and the recovery runbook still need operational review.
