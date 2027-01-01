export type CourseCategory = {
  id: number
  title: string
  sort_order: number
  course_count: number
}

export type Course = {
  id: number
  slug: string
  category_id: number
  category_title: string
  title: string
  description?: string
  status: string
  published_at?: string
  lesson_count: number
}

export type Lesson = {
  id: number
  course_id: number
  course_title: string
  position: number
  lesson_version_id: number
  version_number: number
  title: string
  description?: string
  published_at?: string
  question_count: number
}

export type CourseLessonDetail = Lesson & {
  questions: {
    id: number
    question_number: number
    prompt: string
    answer_type: string
    options: { id: number; key: string; text: string }[]
  }[]
}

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

export type StaffSession = {
  staff: StaffIdentity
  expires_at: string
}

export type StaffLesson = {
  id: number
  course_id: number
  course_title: string
  position: number
  lesson_version_id: number
  version_number: number
  version_status: 'draft' | 'published' | 'archived'
  title: string
  description?: string
  published_at?: string
  question_count: number
}

export type DOCXPreview = {
  text: string
  characters: number
}

export type ImportedDraftLesson = {
  id: number
  course_id: number
  course_title: string
  position: number
  lesson_version_id: number
  version_number: number
  title: string
  description?: string
  question_count: number
}

type CoursesResponse = { courses: Course[] }
type LessonsResponse = { lessons: Lesson[] }
type StaffLoginResponse = { staff: StaffIdentity; recovery_codes?: string[] }

export type StaffLoginChallenge = {
  mfa_required: true
  mfa_enrollment: boolean
  challenge_token: string
  totp_secret?: string
  totp_uri?: string
}

export type StaffLoginResult = StaffLoginResponse | StaffLoginChallenge
type StaffCoursesResponse = { courses: Course[] }
type StaffCourseCategoriesResponse = { categories: CourseCategory[] }
type StaffLessonsResponse = { lessons: StaffLesson[] }
type StaffAccountsResponse = { accounts: StaffAccount[] }
type AdminStudentsResponse = { students: AdminStudent[] }
type APIErrorBody = { error?: string; detail?: string }

async function getJSON<T>(path: string, signal?: AbortSignal): Promise<T> {
  const response = await fetch(path, {
    method: 'GET',
    headers: { Accept: 'application/json' },
    cache: 'no-store',
    credentials: 'same-origin',
    signal,
  })
  return readJSONResponse<T>(response)
}

function asAPIErrorBody(value: unknown): APIErrorBody {
  if (typeof value !== 'object' || value === null) return {}
  const candidate = value as Record<string, unknown>
  return {
    ...(typeof candidate.error === 'string' ? { error: candidate.error } : {}),
    ...(typeof candidate.detail === 'string' ? { detail: candidate.detail } : {}),
  }
}

function errorMessage(status: number, body: APIErrorBody): string {
  if (body.error === 'invalid_lesson_document' && body.detail) {
    return `Структура DOCX не прошла проверку: ${body.detail}`
  }
  const messages: Record<string, string> = {
    invalid_credentials: 'Неверный адрес электронной почты или пароль.',
    invalid_mfa_code: 'Неверный или просроченный код подтверждения. Проверьте код и попробуйте ещё раз.',
    rate_limited: 'Слишком много попыток входа. Повторите попытку позже.',
    unauthorized: 'Сессия завершена. Войдите в систему ещё раз.',
    insufficient_permissions: 'У вашей учётной записи недостаточно прав для этого действия.',
    password_change_required: 'Перед продолжением установите собственный пароль.',
    self_status_change_forbidden: 'Нельзя отключить собственную учётную запись.',
    conflict: 'Операция конфликтует с текущими данными. Обновите страницу и повторите попытку.',
    invalid_current_password: 'Текущий пароль указан неверно.',
    csrf_token_invalid: 'Проверка безопасности не прошла. Перезагрузите страницу и войдите снова.',
    origin_not_allowed: 'Запрос отклонён проверкой источника. Перезагрузите страницу и повторите попытку.',
    invalid_request: 'Проверьте введённые данные.',
    invalid_input: 'Данные не прошли проверку. Проверьте поля и повторите попытку.',
    not_found: 'Курс не найден.',
    invalid_state: 'Действие недоступно в текущем состоянии. Проверьте, что у каждого нового урока есть вопросы и заполнены варианты ответов.',
    invalid_docx: 'Не удалось прочитать DOCX. Проверьте файл и его формат.',
    invalid_multipart: 'Не удалось прочитать загрузку файла. Повторите попытку.',
    content_type_must_be_multipart: 'Для загрузки нужен файл DOCX.',
    docx_file_required: 'Выберите файл с расширением .docx.',
    exactly_one_file_required: 'За один раз можно загрузить только один файл.',
    file_too_large: 'Файл превышает допустимый размер 8 МБ.',
    request_too_large: 'Размер запроса превышает допустимый предел.',
    internal_error: 'На сервере произошла ошибка. Попробуйте позже.',
    temporarily_unavailable: 'Сервис временно недоступен. Попробуйте позже.',
  }
  if (body.error && messages[body.error]) return messages[body.error]
  if (status === 401) return 'Сессия завершена. Войдите в систему ещё раз.'
  if (status === 403) return 'Доступ запрещён. У вашей учётной записи недостаточно прав для этого действия.'
  if (status === 413) return 'Файл превышает допустимый размер 8 МБ.'
  if (status === 404) return 'Запрошенный ресурс не найден.'
  return 'Не удалось выполнить запрос. Попробуйте ещё раз.'
}

async function readJSONResponse<T>(response: Response): Promise<T> {
  const value: unknown = await response.json().catch(() => null)
  if (!response.ok) throw new Error(errorMessage(response.status, asAPIErrorBody(value)))
  return value as T
}

function csrfToken(): string {
  const cookie = document.cookie
    .split(';')
    .map((item) => item.trim())
    .find((item) => item.startsWith('staff_csrf='))
  if (!cookie || cookie.length === 'staff_csrf='.length) {
    throw new Error('Не найден токен защиты запроса. Обновите страницу и войдите снова.')
  }
  return decodeURIComponent(cookie.slice('staff_csrf='.length))
}

function csrfHeaders(): Record<string, string> {
  return { 'X-CSRF-Token': csrfToken() }
}

export async function listCourses(signal?: AbortSignal): Promise<Course[]> {
  const body = await getJSON<CoursesResponse>('/api/v1/courses', signal)
  if (!body || !Array.isArray(body.courses)) throw new Error('Сервер вернул некорректный список курсов.')
  return body.courses
}

export async function listCourseLessons(courseID: number, signal?: AbortSignal): Promise<Lesson[]> {
  if (!Number.isSafeInteger(courseID) || courseID <= 0) throw new Error('Некорректный идентификатор курса.')
  const body = await getJSON<LessonsResponse>(`/api/v1/courses/${courseID}/lessons`, signal)
  if (!body || !Array.isArray(body.lessons)) throw new Error('Сервер вернул некорректный список уроков.')
  return body.lessons
}

export async function getCourseLessonDetail(
  courseID: number, lessonID: number, signal?: AbortSignal,
): Promise<CourseLessonDetail> {
  if (![courseID, lessonID].every((id) => Number.isSafeInteger(id) && id > 0)) {
    throw new Error('Некорректный идентификатор курса или урока.')
  }
  const body = await getJSON<CourseLessonDetail>(
    `/api/v1/courses/${courseID}/lessons/${lessonID}`, signal,
  )
  if (!body || !Array.isArray(body.questions)) throw new Error('Сервер вернул некорректное содержимое урока.')
  return body
}

export async function getStaffSession(signal?: AbortSignal): Promise<StaffSession | null> {
  const response = await fetch('/api/v1/staff/auth/me', {
    method: 'GET', headers: { Accept: 'application/json' }, cache: 'no-store',
    credentials: 'same-origin', signal,
  })
  if (response.status === 401) return null
  return readJSONResponse<StaffSession>(response)
}

export async function loginStaff(email: string, password: string): Promise<StaffLoginResult> {
  const response = await fetch('/api/v1/staff/auth/login', {
    method: 'POST',
    headers: { Accept: 'application/json', 'Content-Type': 'application/json' },
    cache: 'no-store', credentials: 'same-origin',
    body: JSON.stringify({ email: email.trim(), password }),
  })
  const body = await readJSONResponse<StaffLoginResult>(response)
  if (!('staff' in body)) {
    if (body.mfa_required !== true || typeof body.challenge_token !== 'string' ||
        body.challenge_token.length !== 43 || typeof body.mfa_enrollment !== 'boolean' ||
        (body.mfa_enrollment && (typeof body.totp_secret !== 'string' || typeof body.totp_uri !== 'string' ||
          !body.totp_uri.startsWith('otpauth://totp/')))) {
      throw new Error('Сервер вернул некорректный запрос MFA.')
    }
    return body
  }
  if (!body.staff || !Number.isSafeInteger(body.staff.id) || !body.staff.email) {
    throw new Error('Сервер вернул некорректный ответ входа.')
  }
  return body
}

export async function verifyStaffMFA(
  challengeToken: string, code: string,
): Promise<{ staff: StaffIdentity; recovery_codes?: string[] }> {
  if (challengeToken.length !== 43 || !code.trim() || code.length > 64) {
    throw new Error('Введите код подтверждения.')
  }
  const response = await fetch('/api/v1/staff/auth/mfa/verify', {
    method: 'POST',
    headers: { Accept: 'application/json', 'Content-Type': 'application/json' },
    cache: 'no-store', credentials: 'same-origin',
    body: JSON.stringify({ challenge_token: challengeToken, code: code.trim() }),
  })
  const body = await readJSONResponse<{ staff: StaffIdentity; recovery_codes?: string[] }>(response)
  if (!body?.staff || !Number.isSafeInteger(body.staff.id) || !body.staff.email ||
      (body.recovery_codes !== undefined && (!Array.isArray(body.recovery_codes) ||
        body.recovery_codes.some((item) => typeof item !== 'string')))) {
    throw new Error('Сервер вернул некорректный ответ MFA.')
  }
  return body
}

export async function logoutStaff(): Promise<void> {
  const response = await fetch('/api/v1/staff/auth/logout', {
    method: 'POST', headers: { Accept: 'application/json', ...csrfHeaders() },
    cache: 'no-store', credentials: 'same-origin',
  })
  if (response.status === 204) return
  const body: unknown = await response.json().catch(() => null)
  throw new Error(errorMessage(response.status, asAPIErrorBody(body)))
}

export async function listStaffCourses(signal?: AbortSignal): Promise<Course[]> {
  const response = await fetch('/api/v1/staff/admin/courses', {
    method: 'GET', headers: { Accept: 'application/json' },
    cache: 'no-store', credentials: 'same-origin', signal,
  })
  const body = await readJSONResponse<StaffCoursesResponse>(response)
  if (!body || !Array.isArray(body.courses)) {
    throw new Error('Сервер вернул некорректный список курсов для администратора.')
  }
  return body.courses
}

export async function listCuratorBrowseCourses(signal?: AbortSignal): Promise<Course[]> {
  const response = await fetch('/api/v1/staff/courses', {
    method: 'GET', headers: { Accept: 'application/json' },
    cache: 'no-store', credentials: 'same-origin', signal,
  })
  const body = await readJSONResponse<StaffCoursesResponse>(response)
  if (!body || !Array.isArray(body.courses)) {
    throw new Error('Сервер вернул некорректный список курсов.')
  }
  return body.courses
}

export async function listStaffCourseCategories(signal?: AbortSignal): Promise<CourseCategory[]> {
  const response = await fetch('/api/v1/staff/admin/course-categories', {
    method: 'GET', headers: { Accept: 'application/json' },
    cache: 'no-store', credentials: 'same-origin', signal,
  })
  const body = await readJSONResponse<StaffCourseCategoriesResponse>(response)
  if (!body || !Array.isArray(body.categories)) {
    throw new Error('Сервер вернул некорректный список категорий.')
  }
  return body.categories
}

export async function createStaffCourseCategory(title: string): Promise<CourseCategory> {
  const response = await fetch('/api/v1/staff/admin/course-categories', {
    method: 'POST',
    headers: { Accept: 'application/json', 'Content-Type': 'application/json', ...csrfHeaders() },
    cache: 'no-store', credentials: 'same-origin',
    body: JSON.stringify({ title: title.trim() }),
  })
  return readJSONResponse<CourseCategory>(response)
}

export async function createStaffDraftCourse(categoryID: number, title: string): Promise<Course> {
  if (!Number.isSafeInteger(categoryID) || categoryID <= 0) throw new Error('Сначала выберите категорию.')
  const response = await fetch('/api/v1/staff/admin/courses', {
    method: 'POST',
    headers: { Accept: 'application/json', 'Content-Type': 'application/json', ...csrfHeaders() },
    cache: 'no-store', credentials: 'same-origin',
    body: JSON.stringify({ category_id: categoryID, title: title.trim(), description: null }),
  })
  return readJSONResponse<Course>(response)
}

export async function listStaffLessonsForCourse(courseID: number, signal?: AbortSignal): Promise<StaffLesson[]> {
  if (!Number.isSafeInteger(courseID) || courseID <= 0) throw new Error('Некорректный идентификатор курса.')
  const body = await readJSONResponse<StaffLessonsResponse>(await fetch(
    `/api/v1/staff/admin/courses/${courseID}/lessons`,
    { method: 'GET', headers: { Accept: 'application/json' }, cache: 'no-store', credentials: 'same-origin', signal },
  ))
  if (!body || !Array.isArray(body.lessons)) throw new Error('Сервер вернул некорректный список уроков курса.')
  return body.lessons
}

export async function listCuratorBrowseCourseLessons(
  courseID: number, signal?: AbortSignal,
): Promise<StaffLesson[]> {
  if (!Number.isSafeInteger(courseID) || courseID <= 0) throw new Error('Некорректный идентификатор курса.')
  const response = await fetch(`/api/v1/staff/courses/${courseID}/lessons`, {
    method: 'GET', headers: { Accept: 'application/json' },
    cache: 'no-store', credentials: 'same-origin', signal,
  })
  const body = await readJSONResponse<StaffLessonsResponse>(response)
  if (!body || !Array.isArray(body.lessons)) {
    throw new Error('Сервер вернул некорректный список уроков курса.')
  }
  return body.lessons
}

export async function publishStaffLessonVersion(versionID: number): Promise<void> {
  if (!Number.isSafeInteger(versionID) || versionID <= 0) throw new Error('Некорректный идентификатор версии урока.')
  const response = await fetch(`/api/v1/staff/admin/lesson-versions/${versionID}/publish`, {
    method: 'POST',
    headers: { Accept: 'application/json', 'Content-Type': 'application/json', ...csrfHeaders() },
    cache: 'no-store', credentials: 'same-origin', body: '{}',
  })
  await readJSONResponse<unknown>(response)
}

export async function publishStaffCourse(courseID: number): Promise<void> {
  if (!Number.isSafeInteger(courseID) || courseID <= 0) throw new Error('Некорректный идентификатор курса.')
  const response = await fetch(`/api/v1/staff/admin/courses/${courseID}/publish`, {
    method: 'POST',
    headers: { Accept: 'application/json', 'Content-Type': 'application/json', ...csrfHeaders() },
    cache: 'no-store', credentials: 'same-origin', body: '{}',
  })
  await readJSONResponse<unknown>(response)
}

export async function previewDOCX(file: File): Promise<DOCXPreview> {
  const form = new FormData()
  form.append('document', file)
  const response = await fetch('/api/v1/staff/admin/import/docx/preview', {
    method: 'POST', headers: { Accept: 'application/json', ...csrfHeaders() },
    cache: 'no-store', credentials: 'same-origin', body: form,
  })
  const body = await readJSONResponse<DOCXPreview>(response)
  if (typeof body?.text !== 'string' || typeof body.characters !== 'number') {
    throw new Error('Сервер вернул некорректный предпросмотр документа.')
  }
  return body
}

export async function importDOCXToDraft(courseID: number, file: File): Promise<ImportedDraftLesson> {
  if (!Number.isSafeInteger(courseID) || courseID <= 0) throw new Error('Выберите черновой курс.')
  const form = new FormData()
  form.append('document', file)
  const response = await fetch(`/api/v1/staff/admin/courses/${courseID}/import/docx`, {
    method: 'POST', headers: { Accept: 'application/json', ...csrfHeaders() },
    cache: 'no-store', credentials: 'same-origin', body: form,
  })
  return readJSONResponse<ImportedDraftLesson>(response)
}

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

export async function listStaffAccounts(signal?: AbortSignal): Promise<StaffAccount[]> {
  const response = await fetch('/api/v1/staff/admin/staff', {
    method: 'GET', headers: { Accept: 'application/json' },
    cache: 'no-store', credentials: 'same-origin', signal,
  })
  const body = await readJSONResponse<StaffAccountsResponse>(response)
  if (!body || !Array.isArray(body.accounts)) throw new Error('Сервер вернул некорректный список сотрудников.')
  return body.accounts
}

export async function createStaffAccount(displayName: string, email: string, roleCode: 'administrator' | 'curator', idempotencyKey: string): Promise<CreatedStaffAccount> {
  if (!/^[0-9a-f]{64}$/i.test(idempotencyKey)) throw new Error('Некорректный ключ идемпотентности создания сотрудника.')
  const response = await fetch('/api/v1/staff/admin/staff', {
    method: 'POST',
    headers: { Accept: 'application/json', 'Content-Type': 'application/json', 'Idempotency-Key': idempotencyKey, ...csrfHeaders() },
    cache: 'no-store', credentials: 'same-origin',
    body: JSON.stringify({ display_name: displayName.trim(), email: email.trim(), role_code: roleCode }),
  })
  const body = await readJSONResponse<CreatedStaffAccount>(response)
  if (!body?.account || typeof body.temporary_password !== 'string' || body.temporary_password.length < 32) {
    throw new Error('Сервер вернул некорректный результат создания сотрудника.')
  }
  return body
}

export async function listAdminStudents(signal?: AbortSignal): Promise<AdminStudent[]> {
  const response = await fetch('/api/v1/staff/course-learning/students', {
    method: 'GET', headers: { Accept: 'application/json' },
    cache: 'no-store', credentials: 'same-origin', signal,
  })
  const body = await readJSONResponse<AdminStudentsResponse>(response)
  if (!body || !Array.isArray(body.students)) throw new Error('Сервер вернул некорректный список учеников.')
  return body.students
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

type CuratorCourseAccessResponse = CuratorCourseAccess
type CuratorAnswersResponse = { answers: CuratorAnswer[] }
type CuratorReviewQueueResponse = { items: CuratorReviewQueueItem[] }

export async function listCuratorReviewQueue(signal?: AbortSignal): Promise<CuratorReviewQueueItem[]> {
  const body = await getJSON<CuratorReviewQueueResponse>(
    '/api/v1/staff/course-learning/review-queue', signal,
  )
  if (!body || !Array.isArray(body.items)) {
    throw new Error('Сервер вернул некорректную очередь проверок.')
  }
  return body.items
}

export async function listCuratorCourseLessons(
  studentID: number, courseEnrollmentID: number, signal?: AbortSignal,
): Promise<CuratorCourseAccess> {
  if (!Number.isSafeInteger(studentID) || studentID <= 0 ||
      !Number.isSafeInteger(courseEnrollmentID) || courseEnrollmentID <= 0) {
    throw new Error('Некорректный идентификатор ученика или прохождения курса.')
  }
  const body = await getJSON<CuratorCourseAccessResponse>(
    `/api/v1/staff/course-learning/students/${studentID}/courses/${courseEnrollmentID}/lessons`, signal,
  )
  if (!body || !body.enrollment || !Array.isArray(body.lessons)) {
    throw new Error('Сервер вернул некорректный прогресс курса ученика.')
  }
  return body
}

export async function listCuratorLessonAnswers(
  studentID: number, courseEnrollmentID: number, lessonID: number, signal?: AbortSignal,
): Promise<CuratorAnswer[]> {
  if (![studentID, courseEnrollmentID, lessonID].every((id) => Number.isSafeInteger(id) && id > 0)) {
    throw new Error('Некорректный идентификатор ученика, курса или урока.')
  }
  const body = await getJSON<CuratorAnswersResponse>(
    `/api/v1/staff/course-learning/students/${studentID}/courses/${courseEnrollmentID}/lessons/${lessonID}/answers`, signal,
  )
  if (!body || !Array.isArray(body.answers)) throw new Error('Сервер вернул некорректные ответы ученика.')
  return body.answers
}

export async function approveCuratorLesson(
  studentID: number, courseEnrollmentID: number, lessonID: number,
): Promise<{ accepted_answers: number }> {
  if (![studentID, courseEnrollmentID, lessonID].every((id) => Number.isSafeInteger(id) && id > 0)) {
    throw new Error('Некорректный идентификатор ученика, курса или урока.')
  }
  const response = await fetch(
    `/api/v1/staff/course-learning/students/${studentID}/courses/${courseEnrollmentID}/lessons/${lessonID}/approve`,
    {
      method: 'POST',
      headers: { Accept: 'application/json', 'Content-Type': 'application/json', ...csrfHeaders() },
      cache: 'no-store', credentials: 'same-origin', body: '{}',
    },
  )
  const body = await readJSONResponse<{ accepted_answers: number }>(response)
  if (!body || !Number.isSafeInteger(body.accepted_answers) || body.accepted_answers < 0) {
    throw new Error('Сервер вернул некорректный результат проверки урока.')
  }
  return body
}

export async function reviewCuratorAnswerAttempt(
  attemptID: number, decision: 'approved' | 'needs_revision', feedback = '',
): Promise<CuratorReviewResult> {
  if (!Number.isSafeInteger(attemptID) || attemptID <= 0) throw new Error('Некорректный идентификатор ответа.')
  if (decision === 'needs_revision' && !feedback.trim()) throw new Error('Укажите объяснение для ученика.')
  if (feedback.length > 4000) throw new Error('Объяснение не должно превышать 4000 символов.')
  const response = await fetch(`/api/v1/staff/course-learning/attempts/${attemptID}/review`, {
    method: 'POST',
    headers: { Accept: 'application/json', 'Content-Type': 'application/json', ...csrfHeaders() },
    cache: 'no-store', credentials: 'same-origin',
    body: JSON.stringify({ decision, feedback: feedback.trim() }),
  })
  return readJSONResponse<CuratorReviewResult>(response)
}

export async function setStudentLabel(studentID: number, label: string): Promise<void> {
  if (!Number.isSafeInteger(studentID) || studentID <= 0) throw new Error('Некорректный идентификатор ученика.')
  if (label.length > 120 || /[\r\n\t]/.test(label)) throw new Error('Подпись должна содержать не более 120 символов в одну строку.')
  const response = await fetch(`/api/v1/staff/students/${studentID}/label`, {
    method: 'PUT',
    headers: { Accept: 'application/json', 'Content-Type': 'application/json', ...csrfHeaders() },
    cache: 'no-store', credentials: 'same-origin',
    body: JSON.stringify({ label }),
  })
  await readJSONResponse<unknown>(response)
}

export async function assignStudentCurator(studentID: number, curatorStaffID: number): Promise<void> {
  if (!Number.isSafeInteger(studentID) || studentID <= 0 || !Number.isSafeInteger(curatorStaffID) || curatorStaffID <= 0) {
    throw new Error('Некорректный идентификатор ученика или куратора.')
  }
  const response = await fetch(`/api/v1/staff/admin/students/${studentID}/curator`, {
    method: 'PUT',
    headers: { Accept: 'application/json', 'Content-Type': 'application/json', ...csrfHeaders() },
    cache: 'no-store', credentials: 'same-origin',
    body: JSON.stringify({ curator_staff_id: curatorStaffID }),
  })
  await readJSONResponse<unknown>(response)
}

export async function endStudentCuratorAssignment(studentID: number): Promise<void> {
  if (!Number.isSafeInteger(studentID) || studentID <= 0) throw new Error('Некорректный идентификатор ученика.')
  const response = await fetch(`/api/v1/staff/admin/students/${studentID}/curator`, {
    method: 'DELETE', headers: { Accept: 'application/json', ...csrfHeaders() },
    cache: 'no-store', credentials: 'same-origin',
  })
  await readJSONResponse<unknown>(response)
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

export async function resetStaffPassword(staffID: number, idempotencyKey: string): Promise<string> {
  if (!Number.isSafeInteger(staffID) || staffID <= 0 || !/^[0-9a-f]{64}$/.test(idempotencyKey)) throw new Error('Некорректный идентификатор сотрудника или ключ операции.')
  const response = await fetch(`/api/v1/staff/admin/staff/${staffID}/reset-password`, {
    method: 'POST',
    headers: { Accept: 'application/json', 'Content-Type': 'application/json', 'Idempotency-Key': idempotencyKey, ...csrfHeaders() },
    cache: 'no-store', credentials: 'same-origin', body: '{}',
  })
  const body = await readJSONResponse<{ temporary_password: string }>(response)
  if (typeof body?.temporary_password !== 'string' || body.temporary_password.length < 32) {
    throw new Error('Сервер вернул некорректный временный пароль.')
  }
  return body.temporary_password
}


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

type StaffConversationsResponse = { conversations: StaffConversationSummary[] }
type StaffConversationMessagesResponse = { messages: StaffConversationMessage[] }
type StaffTelegramNotificationsResponse = { notifications: CuratorNotification[] }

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

function validateStaffReferralLink(body: StaffReferralLink): StaffReferralLink {
  if (!body || typeof body.code !== 'string' || !/^c_[a-f0-9]{62}$/.test(body.code) ||
      typeof body.curator_only_code !== 'string' || !/^k_[a-f0-9]{62}$/.test(body.curator_only_code) ||
      (body.url !== undefined && typeof body.url !== 'string') ||
      (body.curator_only_url !== undefined && typeof body.curator_only_url !== 'string')) {
    throw new Error('Сервер вернул некорректную реферальную ссылку.')
  }
  return body
}

export async function getStaffReferralLink(signal?: AbortSignal): Promise<StaffReferralLink | null> {
  const response = await fetch('/api/v1/staff/referral-link', {
    method: 'GET', headers: { Accept: 'application/json' },
    cache: 'no-store', credentials: 'same-origin', signal,
  })
  if (response.status === 404) return null
  return validateStaffReferralLink(await readJSONResponse<StaffReferralLink>(response))
}

export async function createStaffReferralLink(): Promise<StaffReferralLink> {
  const response = await fetch('/api/v1/staff/referral-link', {
    method: 'POST',
    headers: { Accept: 'application/json', 'Content-Type': 'application/json', ...csrfHeaders() },
    cache: 'no-store', credentials: 'same-origin', body: '{}',
  })
  return validateStaffReferralLink(await readJSONResponse<StaffReferralLink>(response))
}

export async function createStaffLessonReferralLink(
  courseID: number, lessonID: number,
): Promise<StaffLessonReferralLink> {
  if (![courseID, lessonID].every((id) => Number.isSafeInteger(id) && id > 0)) {
    throw new Error('Выберите курс и урок.')
  }
  const response = await fetch('/api/v1/staff/referral-link/lesson', {
    method: 'POST',
    headers: { Accept: 'application/json', 'Content-Type': 'application/json', ...csrfHeaders() },
    cache: 'no-store', credentials: 'same-origin',
    body: JSON.stringify({ course_id: courseID, lesson_id: lessonID }),
  })
  const body = await readJSONResponse<StaffLessonReferralLink>(response)
  if (!body || typeof body.code !== 'string' || !/^l_[a-f0-9]{62}$/.test(body.code) ||
      body.course_id !== courseID || body.lesson_id !== lessonID ||
      typeof body.course_title !== 'string' || !body.course_title.trim() ||
      typeof body.lesson_title !== 'string' || !body.lesson_title.trim() ||
      (body.url !== undefined && typeof body.url !== 'string')) {
    throw new Error('Сервер вернул некорректное приглашение на урок.')
  }
  return body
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
