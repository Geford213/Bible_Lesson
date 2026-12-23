import './docx-import.css'
import { readJSONResponse, csrfHeaders } from '@/shared/api'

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