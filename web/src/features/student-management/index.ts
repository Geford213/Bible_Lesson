import { readJSONResponse, csrfHeaders } from '@/shared/api'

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