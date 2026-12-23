import { getJSON, readJSONResponse, csrfHeaders } from '@/shared/api'
import type { StaffLessonReferralLink, StaffReferralLink } from '@/entities/staff'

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