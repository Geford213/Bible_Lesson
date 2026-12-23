import { readJSONResponse, csrfHeaders, errorMessage, asAPIErrorBody } from '@/shared/api'
import type { StaffMFASecurityStatus, StaffMFADeviceRotationStart } from '@/entities/staff'

export async function getStaffMFASecurityStatus(signal?: AbortSignal): Promise<StaffMFASecurityStatus> {
  const response = await fetch('/api/v1/staff/auth/mfa/status', {
    method: 'GET', headers: { Accept: 'application/json' },
    cache: 'no-store', credentials: 'same-origin', signal,
  })
  const body = await readJSONResponse<StaffMFASecurityStatus>(response)
  if (!body || typeof body.mfa_enabled !== 'boolean' || typeof body.recovery_codes_remaining !== 'number') {
    throw new Error('Сервер вернул некорректный статус MFA.')
  }
  return body
}

export async function startStaffMFADeviceRotation(
  currentPassword: string, currentTOTP: string,
): Promise<StaffMFADeviceRotationStart> {
  const response = await fetch('/api/v1/staff/auth/mfa/device/rotation/start', {
    method: 'POST',
    headers: { Accept: 'application/json', 'Content-Type': 'application/json', ...csrfHeaders() },
    cache: 'no-store', credentials: 'same-origin',
    body: JSON.stringify({ current_password: currentPassword, current_totp: currentTOTP.trim() }),
  })
  const body = await readJSONResponse<StaffMFADeviceRotationStart>(response)
  if (!body || !Number.isSafeInteger(body.rotation_id) || body.rotation_id <= 0 ||
      typeof body.totp_secret !== 'string' || typeof body.totp_uri !== 'string' ||
      !body.totp_uri.startsWith('otpauth://totp/')) {
    throw new Error('Сервер вернул некорректные данные замены MFA-устройства.')
  }
  return body
}

export async function completeStaffMFADeviceRotation(rotationID: number, newTOTP: string): Promise<string[]> {
  const response = await fetch('/api/v1/staff/auth/mfa/device/rotation/complete', {
    method: 'POST',
    headers: { Accept: 'application/json', 'Content-Type': 'application/json', ...csrfHeaders() },
    cache: 'no-store', credentials: 'same-origin',
    body: JSON.stringify({ rotation_id: rotationID, new_totp: newTOTP.trim() }),
  })
  const body = await readJSONResponse<{ recovery_codes: string[] }>(response)
  if (!body || !Array.isArray(body.recovery_codes) || body.recovery_codes.length !== 10 ||
      body.recovery_codes.some((code) => typeof code !== 'string')) {
    throw new Error('Сервер вернул некорректный набор новых резервных кодов.')
  }
  return body.recovery_codes
}

export async function cancelStaffMFADeviceRotation(rotationID: number): Promise<void> {
  const response = await fetch('/api/v1/staff/auth/mfa/device/rotation/cancel', {
    method: 'POST',
    headers: { Accept: 'application/json', 'Content-Type': 'application/json', ...csrfHeaders() },
    cache: 'no-store', credentials: 'same-origin',
    body: JSON.stringify({ rotation_id: rotationID }),
  })
  if (response.status === 204) return
  const body: unknown = await response.json().catch(() => null)
  throw new Error(errorMessage(response.status, asAPIErrorBody(body)))
}

export async function rotateStaffMFARecoveryCodes(
  currentPassword: string, currentTOTP: string,
): Promise<string[]> {
  const response = await fetch('/api/v1/staff/auth/mfa/recovery-codes/rotate', {
    method: 'POST',
    headers: { Accept: 'application/json', 'Content-Type': 'application/json', ...csrfHeaders() },
    cache: 'no-store', credentials: 'same-origin',
    body: JSON.stringify({ current_password: currentPassword, current_totp: currentTOTP.trim() }),
  })
  const body = await readJSONResponse<{ recovery_codes: string[] }>(response)
  if (!body || !Array.isArray(body.recovery_codes) || body.recovery_codes.length !== 10 ||
      body.recovery_codes.some((code) => typeof code !== 'string')) {
    throw new Error('Сервер вернул некорректный набор резервных кодов.')
  }
  return body.recovery_codes
}

export async function changeStaffPassword(currentPassword: string, newPassword: string): Promise<void> {
  const response = await fetch('/api/v1/staff/auth/password', {
    method: 'POST',
    headers: { Accept: 'application/json', 'Content-Type': 'application/json', ...csrfHeaders() },
    cache: 'no-store', credentials: 'same-origin',
    body: JSON.stringify({ current_password: currentPassword, new_password: newPassword }),
  })
  if (response.status === 204) return
  const body: unknown = await response.json().catch(() => null)
  throw new Error(errorMessage(response.status, asAPIErrorBody(body)))
}