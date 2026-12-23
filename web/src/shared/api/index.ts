type APIErrorBody = { error?: string; detail?: string }

export async function getJSON<T>(path: string, signal?: AbortSignal): Promise<T> {
  const response = await fetch(path, {
    method: 'GET',
    headers: { Accept: 'application/json' },
    cache: 'no-store',
    credentials: 'same-origin',
    signal,
  })
  return readJSONResponse<T>(response)
}

export function asAPIErrorBody(value: unknown): APIErrorBody {
  if (typeof value !== 'object' || value === null) return {}
  const candidate = value as Record<string, unknown>
  return {
    ...(typeof candidate.error === 'string' ? { error: candidate.error } : {}),
    ...(typeof candidate.detail === 'string' ? { detail: candidate.detail } : {}),
  }
}

export function errorMessage(status: number, body: APIErrorBody): string {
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

export async function readJSONResponse<T>(response: Response): Promise<T> {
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

export function csrfHeaders(): Record<string, string> {
  return { 'X-CSRF-Token': csrfToken() }
}

export type { MiniAppRequest } from './miniapp'
