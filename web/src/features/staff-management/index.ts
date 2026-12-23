import { readJSONResponse, csrfHeaders } from '@/shared/api'
import type { CreatedStaffAccount, StaffAccount } from '@/entities/staff'

type StaffAccountsResponse = { accounts: StaffAccount[] }

export async function listStaffAccounts(signal?: AbortSignal): Promise<StaffAccount[]> {
  const response = await fetch('/api/v1/staff/admin/staff', {
    method: 'GET', headers: { Accept: 'application/json' },
    cache: 'no-store', credentials: 'same-origin', signal,
  })
  const body = await readJSONResponse<StaffAccountsResponse>(response)
  if (!body || !Array.isArray(body.accounts)) throw new Error('Сервер вернул некорректный список сотрудников.')
  return body.accounts
}

export async function createStaffAccount(displayName: string, email: string, roleCode: 'administrator' | 'curator'): Promise<CreatedStaffAccount> {
  const response = await fetch('/api/v1/staff/admin/staff', {
    method: 'POST',
    headers: { Accept: 'application/json', 'Content-Type': 'application/json', ...csrfHeaders() },
    cache: 'no-store', credentials: 'same-origin',
    body: JSON.stringify({ display_name: displayName.trim(), email: email.trim(), role_code: roleCode }),
  })
  const body = await readJSONResponse<CreatedStaffAccount>(response)
  if (!body?.account || typeof body.temporary_password !== 'string' || body.temporary_password.length < 32) {
    throw new Error('Сервер вернул некорректный результат создания сотрудника.')
  }
  return body
}

export async function setStaffAccountStatus(staffID: number, status: 'active' | 'inactive'): Promise<void> {
  if (!Number.isSafeInteger(staffID) || staffID <= 0) throw new Error('Некорректный идентификатор сотрудника.')
  const response = await fetch(`/api/v1/staff/admin/staff/${staffID}/status`, {
    method: 'PATCH',
    headers: { Accept: 'application/json', 'Content-Type': 'application/json', ...csrfHeaders() },
    cache: 'no-store', credentials: 'same-origin',
    body: JSON.stringify({ account_status: status }),
  })
  await readJSONResponse<unknown>(response)
}

export async function resetStaffMFA(
  staffID: number,
  currentPassword: string,
  totpCode: string,
  confirmationEmail: string,
  reason: string,
): Promise<void> {
  if (!Number.isSafeInteger(staffID) || staffID <= 0) throw new Error('Некорректный идентификатор сотрудника.')
  const response = await fetch(`/api/v1/staff/admin/staff/${staffID}/reset-mfa`, {
    method: 'POST',
    headers: { Accept: 'application/json', 'Content-Type': 'application/json', ...csrfHeaders() },
    cache: 'no-store', credentials: 'same-origin',
    body: JSON.stringify({
      current_password: currentPassword,
      totp_code: totpCode.trim(),
      confirmation_email: confirmationEmail.trim(),
      reason: reason.trim(),
    }),
  })
  await readJSONResponse<unknown>(response)
}

export async function resetStaffPassword(staffID: number): Promise<string> {
  if (!Number.isSafeInteger(staffID) || staffID <= 0) throw new Error('Некорректный идентификатор сотрудника.')
  const response = await fetch(`/api/v1/staff/admin/staff/${staffID}/reset-password`, {
    method: 'POST',
    headers: { Accept: 'application/json', 'Content-Type': 'application/json', ...csrfHeaders() },
    cache: 'no-store', credentials: 'same-origin', body: '{}',
  })
  const body = await readJSONResponse<{ temporary_password: string }>(response)
  if (typeof body?.temporary_password !== 'string' || body.temporary_password.length < 32) {
    throw new Error('Сервер вернул некорректный временный пароль.')
  }
  return body.temporary_password
}