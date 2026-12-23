import { getJSON, readJSONResponse, csrfHeaders } from '@/shared/api'
import type { StaffConversationMessage, StaffConversationSummary } from '@/entities/conversation'

type StaffConversationsResponse = { conversations: StaffConversationSummary[] }
type StaffConversationMessagesResponse = { messages: StaffConversationMessage[] }

export function staffConversationEventsURL(): string {
  const url = new URL('/api/v1/staff/conversations/events', window.location.href)
  url.protocol = window.location.protocol === 'https:' ? 'wss:' : 'ws:'
  return url.toString()
}

export async function ensureStaffConversationForStudent(studentID: number): Promise<{ id: number }> {
  if (!Number.isSafeInteger(studentID) || studentID <= 0) throw new Error('Некорректный идентификатор ученика.')
  const response = await fetch(`/api/v1/staff/students/${studentID}/conversation`, {
    method: 'POST',
    headers: { Accept: 'application/json', 'Content-Type': 'application/json', ...csrfHeaders() },
    cache: 'no-store', credentials: 'same-origin', body: '{}',
  })
  const body = await readJSONResponse<{ id: number }>(response)
  if (!body || !Number.isSafeInteger(body.id) || body.id <= 0) {
    throw new Error('Сервер вернул некорректный идентификатор диалога.')
  }
  return body
}

export async function listStaffConversations(signal?: AbortSignal): Promise<StaffConversationSummary[]> {
  const body = await getJSON<StaffConversationsResponse>('/api/v1/staff/conversations', signal)
  if (!body || !Array.isArray(body.conversations)) throw new Error('Сервер вернул некорректный список диалогов.')
  return body.conversations
}

export async function listStaffConversationMessages(conversationID: number, signal?: AbortSignal): Promise<StaffConversationMessage[]> {
  if (!Number.isSafeInteger(conversationID) || conversationID <= 0) throw new Error('Некорректный идентификатор диалога.')
  const body = await getJSON<StaffConversationMessagesResponse>(`/api/v1/staff/conversations/${conversationID}/messages?limit=100`, signal)
  if (!body || !Array.isArray(body.messages)) throw new Error('Сервер вернул некорректную историю диалога.')
  return body.messages
}

export async function sendStaffConversationMessage(conversationID: number, bodyText: string): Promise<StaffConversationMessage> {
  if (!Number.isSafeInteger(conversationID) || conversationID <= 0 || !bodyText.trim()) throw new Error('Введите текст ответа.')
  const response = await fetch(`/api/v1/staff/conversations/${conversationID}/messages`, {
    method: 'POST',
    headers: { Accept: 'application/json', 'Content-Type': 'application/json', ...csrfHeaders() },
    cache: 'no-store', credentials: 'same-origin', body: JSON.stringify({ body_text: bodyText.trim() }),
  })
  return readJSONResponse<StaffConversationMessage>(response)
}

export async function markStaffConversationRead(conversationID: number): Promise<void> {
  if (!Number.isSafeInteger(conversationID) || conversationID <= 0) throw new Error('Некорректный идентификатор диалога.')
  const response = await fetch(`/api/v1/staff/conversations/${conversationID}/read`, {
    method: 'POST', headers: { Accept: 'application/json', 'Content-Type': 'application/json', ...csrfHeaders() },
    cache: 'no-store', credentials: 'same-origin', body: '{}',
  })
  await readJSONResponse<unknown>(response)
}