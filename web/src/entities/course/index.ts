import { getJSON, readJSONResponse } from '@/shared/api'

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

type CoursesResponse = { courses: Course[] }
type LessonsResponse = { lessons: Lesson[] }
type StaffCoursesResponse = { courses: Course[] }
type StaffCourseCategoriesResponse = { categories: CourseCategory[] }
type StaffLessonsResponse = { lessons: StaffLesson[] }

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

export type MiniAppCourse = {
  id: number
  slug: string
  category_id: number
  category_title: string
  title: string
  description?: string | null
  status: string
  lesson_count: number
}

export type MiniAppCourseLesson = {
  id: number
  title: string
  description?: string | null
  question_count: number
}
