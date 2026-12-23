export type StaffConversationSummary = {
  id: number
  student_id: number
  student_display_name: string
  status: string
  unread_count: number
  last_activity_at: string
  last_message?: StaffConversationMessage
}

export type StaffConversationMessage = {
  id: number
  conversation_id: number
  sender_type: 'student' | 'curator'
  message_type: string
  body_text?: string
  created_at: string
  delivery_status?: string
  delivery_error_code?: string
}

export type MiniAppConversationMessage = {
  id: number
  sender_type: 'student' | 'curator' | string
  message_type: string
  body_text?: string | null
  created_at: string
}

export type MiniAppConversationResponse = {
  conversation: { id: number; status: string }
  messages: MiniAppConversationMessage[]
  has_more: boolean
  unread_count: number
}

export type MiniAppConversationMessagesResponse = {
  messages: MiniAppConversationMessage[]
  has_more: boolean
}

export function mergeMiniAppConversationMessages(
  current: MiniAppConversationMessage[],
  incoming: MiniAppConversationMessage[],
): MiniAppConversationMessage[] {
  const unique = new Map<number, MiniAppConversationMessage>()
  for (const message of current) unique.set(message.id, message)
  for (const message of incoming) unique.set(message.id, message)
  return Array.from(unique.values()).sort((left, right) =>
    new Date(left.created_at).getTime() - new Date(right.created_at).getTime() || left.id - right.id,
  )
}
