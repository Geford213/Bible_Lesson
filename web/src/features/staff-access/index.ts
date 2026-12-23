import { readJSONResponse, csrfHeaders, errorMessage, asAPIErrorBody } from '@/shared/api'
import type { StaffIdentity, StaffLoginResult, StaffSession } from '@/entities/staff'

export async function getStaffSession(signal?: AbortSignal): Promise<StaffSession | null> {
  const response = await fetch('/api/v1/staff/auth/me', {
    method: 'GET', headers: { Accept: 'application/json' }, cache: 'no-store',
    credentials: 'same-origin', signal,
  })
  if (response.status === 401) return null
  return readJSONResponse<StaffSession>(response)
}

export async function loginStaff(email: string, password: string): Promise<StaffLoginResult> {
  const response = await fetch('/api/v1/staff/auth/login', {
    method: 'POST',
    headers: { Accept: 'application/json', 'Content-Type': 'application/json' },
    cache: 'no-store', credentials: 'same-origin',
    body: JSON.stringify({ email: email.trim(), password }),
  })
  const body = await readJSONResponse<StaffLoginResult>(response)
  if (!('staff' in body)) {
    if (body.mfa_required !== true || typeof body.challenge_token !== 'string' ||
        body.challenge_token.length !== 43 || typeof body.mfa_enrollment !== 'boolean' ||
        (body.mfa_enrollment && (typeof body.totp_secret !== 'string' || typeof body.totp_uri !== 'string' ||
          !body.totp_uri.startsWith('otpauth://totp/')))) {
      throw new Error('Сервер вернул некорректный запрос MFA.')
    }
    return body
  }
  if (!body.staff || !Number.isSafeInteger(body.staff.id) || !body.staff.email) {
    throw new Error('Сервер вернул некорректный ответ входа.')
  }
  return body
}

export async function verifyStaffMFA(
  challengeToken: string, code: string,
): Promise<{ staff: StaffIdentity; recovery_codes?: string[] }> {
  if (challengeToken.length !== 43 || !code.trim() || code.length > 64) {
    throw new Error('Введите код подтверждения.')
  }
  const response = await fetch('/api/v1/staff/auth/mfa/verify', {
    method: 'POST',
    headers: { Accept: 'application/json', 'Content-Type': 'application/json' },
    cache: 'no-store', credentials: 'same-origin',
    body: JSON.stringify({ challenge_token: challengeToken, code: code.trim() }),
  })
  const body = await readJSONResponse<{ staff: StaffIdentity; recovery_codes?: string[] }>(response)
  if (!body?.staff || !Number.isSafeInteger(body.staff.id) || !body.staff.email ||
      (body.recovery_codes !== undefined && (!Array.isArray(body.recovery_codes) ||
        body.recovery_codes.some((item) => typeof item !== 'string')))) {
    throw new Error('Сервер вернул некорректный ответ MFA.')
  }
  return body
}

export async function logoutStaff(): Promise<void> {
  const response = await fetch('/api/v1/staff/auth/logout', {
    method: 'POST', headers: { Accept: 'application/json', ...csrfHeaders() },
    cache: 'no-store', credentials: 'same-origin',
  })
  if (response.status === 204) return
  const body: unknown = await response.json().catch(() => null)
  throw new Error(errorMessage(response.status, asAPIErrorBody(body)))
}