import { getJSON } from '@/shared/api'

export type DashboardRegistrationBucket = {
  key: string
  label: string
  title: string
  count: number
}

export type DashboardDistributionItem = {
  key: string
  label: string
  count: number
  percentage: number
}

export type DashboardLessonCompletionBucket = {
  key: string
  label: string
  title: string
  count: number
}

export type DashboardCuratorPerformancePeriodDays = 7 | 30 | 90

export type DashboardCuratorPerformanceItem = {
  curator_staff_id: number
  display_name: string
  active_students: number
  reviews_count: number
  approved_reviews: number
  revision_requests: number
  median_review_hours?: number
}

export type DashboardRecentRegistration = {
  id: number
  display_name: string
  staff_label?: string
  preferred_name?: string
  telegram_username?: string
  registered_at: string
}

export type DashboardStatistics = {
  generated_at: string
  timezone: string
  scope: 'global' | 'assigned_students' | string
  participants: { total: number; active: number; inactive: number; blocked: number }
  curators?: { total: number; active: number; inactive: number }
  registrations: { today: number; week: number; month: number; year: number }
  registration_series: {
    day: DashboardRegistrationBucket[]
    week: DashboardRegistrationBucket[]
    month: DashboardRegistrationBucket[]
    year: DashboardRegistrationBucket[]
  }
  learning: {
    active_participants: number
    not_learning_participants: number
    completed_lesson_participants: number
    completed_course_participants: number
  }
  distributions: {
    participant_status: DashboardDistributionItem[]
    learning_activity: DashboardDistributionItem[]
    curator_assignments?: DashboardDistributionItem[]
    course_modes: DashboardDistributionItem[]
  }
  course_progress: {
    participants: number
    courses: number
    total_lessons: number
    completed_lessons: number
    percentage: number
    by_course: {
      course_id: number
      course_title: string
      participants: number
      total_lessons: number
      completed_lessons: number
      percentage: number
    }[]
  }
  lesson_completion_series?: DashboardLessonCompletionBucket[]
  curator_performance_period_days: DashboardCuratorPerformancePeriodDays
  curator_performance?: DashboardCuratorPerformanceItem[]
  recent_registrations?: DashboardRecentRegistration[]
}

export type CourseEnrollmentLesson = {
  lesson_id: number
  lesson_version_id: number
  position: number
  title: string
  enrollment_id?: number
  status: string
  total_questions: number
  answered_questions: number
  pending_reviews: number
  needs_revision: number
}

export type CourseEnrollment = {
  id: number
  student_id: number
  course_id: number
  course_title: string
  run_number: number
  mode: string
  curator_staff_id?: number
  status: string
  started_at?: string
  completed_at?: string
  created_at: string
  updated_at: string
}

export type CuratorCourseAccess = {
  enrollment: CourseEnrollment
  lessons: CourseEnrollmentLesson[]
}

export type AnswerAttempt = {
  id: number
  answer_id: number
  submitted_answer: string
  selected_option_ids: number[]
  processing_status: string
  evaluation_result?: string
  explanation?: string
  missing_points: string[]
  provider?: string
  model?: string
  duration_ms?: number
  error_code?: string
  review_decision?: 'approved' | 'needs_revision' | string
  review_feedback?: string
  reviewed_at?: string
  reviewer_staff_id?: number
  reviewer_display_name?: string
  created_at: string
  completed_at?: string
}

export type CuratorAnswer = {
  question_id: number
  question_number: number
  prompt: string
  answer_type: string
  expected_answer: string
  correct_options: string[]
  attempt_id?: number
  submitted_answer: string
  selected_option_ids: number[]
  processing_status: string
  review_decision?: 'approved' | 'needs_revision' | string
  review_feedback?: string
  review_status: string
  reviewed_at?: string
  reviewer_staff_id?: number
  reviewer_display_name?: string
  submitted_at?: string
  attempts: AnswerAttempt[]
}

export type CuratorReviewResult = {
  id: number
  answer_attempt_id: number
  curator_staff_id: number
  decision: 'approved' | 'needs_revision'
  feedback: string
  reviewed_at: string
  replayed?: boolean
}

export type CuratorReviewQueueItem = {
  student_id: number
  student_name: string
  course_id: number
  course_title: string
  course_enrollment_id: number
  lesson_id: number
  lesson_title: string
  first_submitted_at: string
  pending_answers: number
  reviewed_answers: number
  total_questions: number
  lesson_status: string
}

export async function getDashboardStatistics(
  timezone: string,
  curatorPeriodDays: DashboardCuratorPerformancePeriodDays = 30,
  signal?: AbortSignal,
): Promise<DashboardStatistics> {
  const query = new URLSearchParams({
    timezone,
    curator_period_days: String(curatorPeriodDays),
  })
  const body = await getJSON<DashboardStatistics>(`/api/v1/staff/admin/dashboard/statistics?${query.toString()}`, signal)
  if (!body || !body.participants || !body.registrations || !body.registration_series ||
      !body.learning || !body.distributions || !body.course_progress ||
      body.curator_performance_period_days !== curatorPeriodDays ||
      (body.lesson_completion_series !== undefined && !Array.isArray(body.lesson_completion_series)) ||
      (body.curator_performance !== undefined && !Array.isArray(body.curator_performance)) ||
      (body.recent_registrations !== undefined && !Array.isArray(body.recent_registrations))) {
    throw new Error('Сервер вернул неполные данные статистики главной страницы.')
  }
  for (const period of ['day', 'week', 'month', 'year'] as const) {
    if (!Array.isArray(body.registration_series[period])) {
      throw new Error('Сервер вернул некорректные данные графика регистраций.')
    }
  }
  return {
    ...body,
    lesson_completion_series: body.lesson_completion_series ?? [],
    recent_registrations: body.recent_registrations ?? [],
  }
}