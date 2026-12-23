import { readJSONResponse, csrfHeaders } from '@/shared/api'
import type { Course, CourseCategory } from '@/entities/course'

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