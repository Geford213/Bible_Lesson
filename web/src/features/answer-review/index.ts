import { getJSON, readJSONResponse, csrfHeaders } from '@/shared/api'
import type { CuratorAnswer, CuratorCourseAccess, CuratorReviewQueueItem, CuratorReviewResult } from '@/entities/learning'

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