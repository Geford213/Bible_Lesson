import { readJSONResponse } from '@/shared/api'

export type StudentActiveCourse = {
  course_enrollment_id: number
  course_id: number
  course_title: string
  mode: 'curator' | 'ai' | string
  status: string
  total_lessons: number
  completed_lessons: number
  pending_reviews: number
  needs_revision: number
}

export type AdminStudent = {
  id: number
  telegram_id: number
  display_name: string
  staff_label?: string
  telegram_username?: string
  preferred_name?: string
  account_status: string
  registered_at: string
  last_active_at?: string
  curator_staff_id?: number
  curator_display_name?: string
  total_enrollments: number
  in_progress_enrollments: number
  completed_enrollments: number
  last_learning_activity_at?: string
  active_course?: StudentActiveCourse
}

type AdminStudentsResponse = { students: AdminStudent[] }

export async function listAdminStudents(signal?: AbortSignal): Promise<AdminStudent[]> {
  const response = await fetch('/api/v1/staff/course-learning/students', {
    method: 'GET', headers: { Accept: 'application/json' },
    cache: 'no-store', credentials: 'same-origin', signal,
  })
  const body = await readJSONResponse<AdminStudentsResponse>(response)
  if (!body || !Array.isArray(body.students)) throw new Error('Сервер вернул некорректный список учеников.')
  return body.students
}