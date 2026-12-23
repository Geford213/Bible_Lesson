import { getJSON, readJSONResponse, csrfHeaders } from '@/shared/api'
import type { CuratorNotification, StaffNotificationPreferences, StaffTelegramBindingStatus, StaffTelegramLinkToken } from '@/entities/staff'

type StaffTelegramNotificationsResponse = { notifications: CuratorNotification[] }

export async function getStaffTelegramBindingStatus(signal?: AbortSignal): Promise<StaffTelegramBindingStatus> {
  return getJSON<StaffTelegramBindingStatus>('/api/v1/staff/telegram/status', signal)
}

export async function createStaffTelegramLinkToken(): Promise<StaffTelegramLinkToken> {
  const response = await fetch('/api/v1/staff/telegram/link-token', {
    method: 'POST',
    headers: { Accept: 'application/json', 'Content-Type': 'application/json', ...csrfHeaders() },
    cache: 'no-store', credentials: 'same-origin', body: '{}',
  })
  return readJSONResponse<StaffTelegramLinkToken>(response)
}

export async function getStaffNotificationPreferences(signal?: AbortSignal): Promise<StaffNotificationPreferences> {
  return getJSON<StaffNotificationPreferences>('/api/v1/staff/telegram/preferences', signal)
}

export async function updateStaffNotificationPreferences(preferences: StaffNotificationPreferences): Promise<void> {
  const response = await fetch('/api/v1/staff/telegram/preferences', {
    method: 'PUT',
    headers: { Accept: 'application/json', 'Content-Type': 'application/json', ...csrfHeaders() },
    cache: 'no-store', credentials: 'same-origin', body: JSON.stringify(preferences),
  })
  await readJSONResponse<StaffNotificationPreferences>(response)
}

export async function listCuratorTelegramNotifications(signal?: AbortSignal): Promise<CuratorNotification[]> {
  const body = await getJSON<StaffTelegramNotificationsResponse>('/api/v1/staff/telegram/notifications', signal)
  if (!body || !Array.isArray(body.notifications)) throw new Error('Сервер вернул некорректный журнал уведомлений.')
  return body.notifications
}