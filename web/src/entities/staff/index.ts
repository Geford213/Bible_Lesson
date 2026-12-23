type StaffLoginResponse = { staff: StaffIdentity; recovery_codes?: string[] }

export type StaffIdentity = {
  id: number
  display_name: string
  email: string
  roles: string[]
  must_change_password: boolean
}

export type StaffMFASecurityStatus = {
  mfa_enabled: boolean
  totp_device_connected: boolean
  configured_at?: string
  recovery_codes_remaining: number
  recovery_codes_last_rotated_at?: string
  device_rotation_pending: boolean
  device_rotation_id?: number
  device_rotation_expires_at?: string
}

export type StaffMFADeviceRotationStart = {
  rotation_id: number
  totp_secret: string
  totp_uri: string
  expires_at: string
}

export type StaffAccount = {
  id: number
  display_name: string
  email: string
  account_status: string
  roles: string[]
  must_change_password: boolean
  mfa_enabled: boolean
  mfa_last_reset_at?: string
  mfa_last_reset_by?: string
  created_at: string
}

export type CreatedStaffAccount = {
  account: StaffAccount
  temporary_password: string
}

export type StaffSession = {
  staff: StaffIdentity
  expires_at: string
}

export type StaffLoginChallenge = {
  mfa_required: true
  mfa_enrollment: boolean
  challenge_token: string
  totp_secret?: string
  totp_uri?: string
}

export type StaffLoginResult = StaffLoginResponse | StaffLoginChallenge

export type StaffTelegramBindingStatus = {
  linked: boolean
  telegram_username?: string
}

export type StaffTelegramLinkToken = {
  token: string
  expires_at: string
}

export type StaffReferralLink = {
  code: string
  url?: string
  curator_only_code: string
  curator_only_url?: string
}

export type StaffLessonReferralLink = {
  code: string
  url?: string
  course_id: number
  course_title: string
  lesson_id: number
  lesson_title: string
}

export type CuratorNotification = {
  id: number
  message_id: number
  conversation_id: number
  student_display_name: string
  channel: string
  delivery_status: string
  attempt_count: number
  last_error_code?: string
  last_error_at?: string
  sent_at?: string
  created_at: string
}

export type StaffNotificationPreferences = {
  reminders_enabled: boolean
  notifications_enabled: boolean
  timezone: string
  quiet_hours_enabled: boolean
  quiet_start: string
  quiet_end: string
}