import { getTelegramWebApp } from '@/shared/lib/telegram-web-app'

const errorLabels: Record<string, string> = {
  mini_app_unavailable: 'Приложение временно недоступно. Попробуйте позже.',
  telegram_auth_invalid: 'Не удалось подтвердить ваш вход через Telegram. Закройте приложение и откройте его снова.',
  telegram_auth_replayed: 'Данные входа Telegram уже использованы. Закройте и заново откройте приложение из Telegram.',
  no_curator_available: 'Сейчас нет доступного координатора с подключённым Telegram. Курс не начат. Можно выбрать самостоятельное прохождение или повторить попытку позже.',
  active_course_exists: 'У вас уже есть незавершённый курс. Сначала продолжите его.',
  legacy_progress: 'Найдено старое прохождение, которое нужно восстановить через администратора.',
  invalid_message: 'Проверьте текст сообщения и попробуйте снова.',
  invalid_state: 'Это действие сейчас недоступно. Обновите экран и попробуйте снова.',
  invalid_request: 'Проверьте ответ и попробуйте ещё раз.',
  not_found: 'Запрошенный материал больше недоступен.',
  internal_error: 'Не удалось выполнить действие. Попробуйте ещё раз.',
}

export async function requestMiniAppJSON<T>(path: string, init: RequestInit = {}): Promise<T> {
  const headers = new Headers(init.headers)
  headers.set('Accept', 'application/json')
  const initData = typeof window !== 'undefined' ? getTelegramWebApp()?.initData || '' : ''
  if (initData) headers.set('X-Telegram-Init-Data', initData)
  if (init.body && !headers.has('Content-Type')) headers.set('Content-Type', 'application/json')

  const response = await fetch(path, {
    ...init,
    headers,
    credentials: 'same-origin',
    cache: 'no-store',
  })
  const body = await response.json().catch(() => null) as (T & { error?: string }) | null
  if (!response.ok) {
    const code = body && typeof body.error === 'string' ? body.error : ''
    throw new Error(errorLabels[code] || 'Не удалось связаться с сервером. Проверьте подключение.')
  }
  if (response.status !== 204 && body === null) throw new Error('Сервер вернул пустой ответ.')
  return body as T
}

export async function ensureMiniAppSession(initData: string): Promise<void> {
  const checkSession = async () => fetch('/api/v1/miniapp/auth/session', {
    method: 'GET',
    credentials: 'same-origin',
    cache: 'no-store',
    headers: { Accept: 'application/json', 'X-Telegram-Init-Data': initData },
  })

  const existing = await checkSession()
  if (existing.status === 204) return
  if (existing.status !== 401) {
    const body = await existing.json().catch(() => null) as { error?: string } | null
    const code = body && typeof body.error === 'string' ? body.error : ''
    throw new Error(errorLabels[code] || 'Не удалось проверить вход в личный кабинет.')
  }

  const exchange = await fetch('/api/v1/miniapp/auth/session', {
    method: 'POST',
    headers: { Accept: 'application/json', 'X-Telegram-Init-Data': initData },
    credentials: 'same-origin',
    cache: 'no-store',
  })
  if (exchange.status === 204) return

  const body = await exchange.json().catch(() => null) as { error?: string } | null
  const code = body && typeof body.error === 'string' ? body.error : ''
  // React StrictMode can start the one-time exchange twice during development.
  // If the other request wins, reuse the cookie it has just created.
  if (code === 'telegram_auth_replayed') {
    const retry = await checkSession()
    if (retry.status === 204) return
  }
  throw new Error(errorLabels[code] || 'Не удалось подтвердить вход через Telegram.')
}


export async function registerMiniAppStudent(): Promise<void> {
  await requestMiniAppJSON<void>('/api/v1/miniapp/registration', { method: 'POST' })
}

export async function logoutMiniAppSession(): Promise<void> {
  const response = await fetch('/api/v1/miniapp/auth/logout', {
    method: 'POST',
    headers: { Accept: 'application/json' },
    credentials: 'same-origin',
    cache: 'no-store',
  })
  if (!response.ok) throw new Error('Не удалось завершить сеанс. Проверьте соединение и повторите попытку.')
}
