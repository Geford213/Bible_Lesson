import type { MiniAppRequest } from '@/shared/api'
import type {
  MiniAppConversationMessage, MiniAppConversationMessagesResponse, MiniAppConversationResponse,
} from '@/entities/conversation'

export async function markMiniAppConversationRead(request: MiniAppRequest): Promise<void> {
  await request<unknown>('/api/v1/miniapp/conversation/read', { method: 'POST' })
}

export function getMiniAppConversation(request: MiniAppRequest): Promise<MiniAppConversationResponse> {
  return request<MiniAppConversationResponse>('/api/v1/miniapp/conversation')
}

export function getMiniAppConversationUnreadCount(request: MiniAppRequest): Promise<{ unread_count: number }> {
  return request<{ unread_count: number }>('/api/v1/miniapp/conversation/unread')
}

export function getOlderMiniAppConversationMessages(request: MiniAppRequest, beforeMessageID: number): Promise<MiniAppConversationMessagesResponse> {
  return request<MiniAppConversationMessagesResponse>(
    '/api/v1/miniapp/conversation/messages?before_message_id=' + beforeMessageID,
  )
}

export function sendMiniAppConversationMessage(
  request: MiniAppRequest, bodyText: string, idempotencyKey: string,
): Promise<MiniAppConversationMessage> {
  return request<MiniAppConversationMessage>('/api/v1/miniapp/conversation/messages', {
    method: 'POST',
    body: JSON.stringify({ body_text: bodyText, idempotency_key: idempotencyKey }),
  })
}
