import type { MiniAppRequest } from '@/shared/api'
import type {
  MiniAppAnswerSubmission, MiniAppBootstrap, MiniAppCourseDetails, MiniAppCourseRun,
  MiniAppLessonQuestionsState, MiniAppQuestionState, MiniAppRunLesson,
} from '@/entities/learning'

export function getMiniAppBootstrap(request: MiniAppRequest): Promise<MiniAppBootstrap> {
  return request<MiniAppBootstrap>('/api/v1/miniapp/bootstrap')
}

export function getMiniAppCourseDetails(request: MiniAppRequest, courseID: number): Promise<MiniAppCourseDetails> {
  return request<MiniAppCourseDetails>('/api/v1/miniapp/courses/' + courseID)
}

export function startMiniAppCourse(request: MiniAppRequest, courseID: number, mode: 'ai' | 'curator'): Promise<MiniAppCourseRun> {
  return request<MiniAppCourseRun>('/api/v1/miniapp/courses/' + courseID + '/start', {
    method: 'POST',
    body: JSON.stringify({ mode }),
  })
}

export function getMiniAppRunLessons(request: MiniAppRequest, runID: number): Promise<{ lessons: MiniAppRunLesson[] }> {
  return request<{ lessons: MiniAppRunLesson[] }>('/api/v1/miniapp/course-runs/' + runID + '/lessons')
}

export function startMiniAppLesson(request: MiniAppRequest, runID: number, lessonID: number): Promise<MiniAppLessonQuestionsState> {
  return request<MiniAppLessonQuestionsState>(
    '/api/v1/miniapp/course-runs/' + runID + '/lessons/' + lessonID + '/start',
    { method: 'POST', body: '{}' },
  )
}

export function saveMiniAppAnswer(request: MiniAppRequest, enrollmentID: number, questionID: number, submission: MiniAppAnswerSubmission): Promise<MiniAppQuestionState> {
  return request<MiniAppQuestionState>(
    '/api/v1/miniapp/lesson-enrollments/' + enrollmentID + '/questions/' + questionID + '/answer',
    { method: 'POST', body: JSON.stringify(submission) },
  )
}

export async function completeMiniAppLesson(request: MiniAppRequest, enrollmentID: number): Promise<void> {
  await request<unknown>('/api/v1/miniapp/lesson-enrollments/' + enrollmentID + '/complete', { method: 'POST' })
}
