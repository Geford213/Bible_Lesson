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