import { createHash, createHmac, randomUUID } from 'node:crypto'
import { execFileSync } from 'node:child_process'
import { expect, test, type Browser, type BrowserContext, type Page } from '@playwright/test'

const botToken = process.env.E2E_TEST_BOT_TOKEN
const redisPassword = process.env.E2E_TEST_REDIS_PASSWORD
const composeProject = process.env.E2E_COMPOSE_PROJECT
const composeFile = process.env.E2E_COMPOSE_FILE

if (!botToken || !redisPassword || !composeProject || !composeFile) {
  throw new Error('E2E runner environment is incomplete; run npm run test:e2e')
}
const telegramBotToken: string = botToken

const STUDENT_A = {
  id: 900000001,
  name: 'Student A',
  username: 'playwright_student_a',
}
const STUDENT_B = {
  id: 900000002,
  name: 'Student B',
  username: 'playwright_student_b',
}

const PRIVATE_ANSWER_B = 'E2E_PRIVATE_ANSWER_B_7d2c'
const COMPLETED_RESULT_B = 'E2E_COMPLETED_RESULT_B_91ac'
const PRIVATE_CHAT_A = 'E2E_PRIVATE_CHAT_A_8e31'
const PRIVATE_CHAT_B = 'E2E_PRIVATE_CHAT_B_2f74'

type ApiResponse<T = unknown> = {
  status: number
  body: T | null
  raw: string
}

type ApiOptions = {
  method?: string
  body?: unknown
  initData?: string
}

type Bootstrap = {
  student: { display_name: string }
  courses: Array<{ id: number; title: string }>
  active_course?: {
    enrollment: {
      id: number
      course_id: number
      status: string
    }
  } | null
  cabinet: {
    completed_courses: number
    completed_lessons: number
    courses: Array<{
      course_id: number
      title: string
      status: string
    }>
  }
}

type RunLessons = {
  lessons: Array<{ lesson_id: number; title: string }>
}

type LessonState = {
  progress: {
    enrollment: { id: number }
  }
  questions: Array<{
    id: number
    saved_answer?: { answer_text: string }
    latest_attempt?: { processing_status: string }
  }>
}

type Conversation = {
  conversation: { id: number }
  messages: Array<{ id: number; body_text: string | null }>
}

type StudentBrowser = {
  context: BrowserContext
  page: Page
  initData: string
}

function signedTelegramInitData(
  student: typeof STUDENT_A | typeof STUDENT_B,
  issuedAt = new Date(),
): string {
  const values = new URLSearchParams()
  values.set('auth_date', Math.floor(issuedAt.getTime() / 1000).toString())
  values.set('query_id', `e2e-${randomUUID()}`)
  values.set('user', JSON.stringify({
    id: student.id,
    first_name: student.name,
    username: student.username,
  }))

  const dataCheckString = Array.from(values.entries())
    .sort(([left], [right]) => left.localeCompare(right))
    .map(([key, value]) => `${key}=${value}`)
    .join('\n')

  // Telegram Web App secret derivation: HMAC_SHA256("WebAppData", BOT_TOKEN),
  // followed by HMAC_SHA256(secret, data_check_string).
  const secretKey = createHmac('sha256', 'WebAppData').update(telegramBotToken).digest()
  const hash = createHmac('sha256', secretKey).update(dataCheckString).digest('hex')
  values.set('hash', hash)
  return values.toString()
}

async function openStudent(browser: Browser, student: typeof STUDENT_A | typeof STUDENT_B): Promise<StudentBrowser> {
  const initData = signedTelegramInitData(student)
  const context = await browser.newContext({
    baseURL: 'http://127.0.0.1:4173',
    viewport: { width: 1365, height: 900 },
  })

  // The actual Telegram SDK is not needed for a browser test. Its signed initData
  // is injected before app code runs; every API request still hits the real backend.
  await context.route('**/telegram.org/js/telegram-web-app.js*', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/javascript',
      body: '',
    }),
  )
  await context.addInitScript((payload: string) => {
    Object.defineProperty(window, 'Telegram', {
      configurable: true,
      value: {
        WebApp: {
          initData: payload,
          initDataUnsafe: {},
          colorScheme: 'light',
          themeParams: {},
          isExpanded: true,
          viewportHeight: 900,
          viewportStableHeight: 900,
          ready() {},
          expand() {},
          setHeaderColor() {},
          setBackgroundColor() {},
          disableVerticalSwipes() {},
          enableClosingConfirmation() {},
          onEvent() {},
          offEvent() {},
        },
      },
    })
  }, initData)

  const page = await context.newPage()
  await page.goto('/miniapp.html')
  await expect(page.locator('.mini-avatar')).toHaveAttribute('aria-label', student.name)
  return { context, page, initData }
}

async function api<T = unknown>(
  page: Page,
  path: string,
  options: ApiOptions = {},
): Promise<ApiResponse<T>> {
  const result = await page.evaluate(async (input: {
    path: string
    method: string
    body: unknown | null
    initData: string | null
  }) => {
    const headers = new Headers({ Accept: 'application/json' })
    const telegram = (window as Window & {
      Telegram?: { WebApp?: { initData?: string } }
    }).Telegram
    const signedData = input.initData ?? telegram?.WebApp?.initData ?? ''
    if (signedData) headers.set('X-Telegram-Init-Data', signedData)
    if (input.body !== null) headers.set('Content-Type', 'application/json')

    const response = await fetch(input.path, {
      method: input.method,
      headers,
      body: input.body === null ? undefined : JSON.stringify(input.body),
      credentials: 'same-origin',
      cache: 'no-store',
    })
    const raw = await response.text()
    let body: unknown = null
    try {
      body = raw ? JSON.parse(raw) : null
    } catch {
      body = raw
    }
    return { status: response.status, body, raw }
  }, {
    path,
    method: options.method ?? 'GET',
    body: options.body === undefined ? null : options.body,
    initData: options.initData ?? null,
  })

  return result as ApiResponse<T>
}

function responseBody<T>(response: ApiResponse<T>, expectedStatus = 200): T {
  expect(response.status, response.raw).toBe(expectedStatus)
  expect(response.body).not.toBeNull()
  return response.body as T
}

async function closeStudents(...students: StudentBrowser[]): Promise<void> {
  await Promise.all(students.map((student) => student.context.close()))
}

function expireRedisSession(sessionToken: string): void {
  const digest = createHash('sha256').update(sessionToken).digest('hex')
  const redisKey = `miniapp-session:{sessions}:${digest}`
  const output = execFileSync('docker', [
    'compose',
    '--project-name', composeProject!,
    '--file', composeFile!,
    'exec', '-T', 'redis',
    'redis-cli', '--no-auth-warning', '--raw', '-a', redisPassword!, '-n', '1',
    'PEXPIRE', redisKey, '1',
  ], { encoding: 'utf8' })

  expect(output.trim()).toBe('1')
}

function resetMiniAppRedisDatabase(): void {
  // DB 1 belongs exclusively to this disposable Mini App test backend. It holds
  // sessions, initData replay keys and rate-limit counters for the synthetic users.
  const output = execFileSync('docker', [
    'compose',
    '--project-name', composeProject!,
    '--file', composeFile!,
    'exec', '-T', 'redis',
    'redis-cli', '--no-auth-warning', '--raw', '-a', redisPassword!, '-n', '1',
    'FLUSHDB',
  ], { encoding: 'utf8' })

  expect(output.trim()).toBe('OK')
}

test.describe('Telegram Mini App browser security', () => {
  test.describe.configure({ mode: 'serial' })

  test.afterEach(() => {
    resetMiniAppRedisDatabase()
  })

  test('keeps two students, their progress and curator conversations isolated in UI and API', async ({ browser }) => {
    const a = await openStudent(browser, STUDENT_A)
    const b = await openStudent(browser, STUDENT_B)
    try {
      await test.step('verify separate authenticated browser sessions and student profiles', async () => {
        const [cookieA, cookieB] = await Promise.all([
          a.context.cookies(),
          b.context.cookies(),
        ])
        const sessionA = cookieA.find((cookie) => cookie.name === 'miniapp_session')
        const sessionB = cookieB.find((cookie) => cookie.name === 'miniapp_session')

        expect(sessionA).toBeTruthy()
        expect(sessionB).toBeTruthy()
        expect(sessionA?.value).not.toBe(sessionB?.value)
        expect(sessionA?.httpOnly).toBe(true)
        expect(sessionA?.secure).toBe(true)
        expect(sessionA?.sameSite).toBe('Strict')
        expect(await a.page.evaluate(() => document.cookie)).not.toContain('miniapp_session')
        expect(await b.page.evaluate(() => document.cookie)).not.toContain('miniapp_session')
      })

      const [aResponse, bResponse] = await Promise.all([
        api<Bootstrap>(a.page, '/api/v1/miniapp/bootstrap'),
        api<Bootstrap>(b.page, '/api/v1/miniapp/bootstrap'),
      ])
      const aBootstrap = responseBody(aResponse)
      const bBootstrap = responseBody(bResponse)

      await test.step('verify student-specific dashboard and completed-course results', async () => {
        expect(aBootstrap.student.display_name).toBe(STUDENT_A.name)
        expect(bBootstrap.student.display_name).toBe(STUDENT_B.name)
        expect(aBootstrap.active_course?.enrollment.id).toBeGreaterThan(0)
        expect(bBootstrap.active_course?.enrollment.id).toBeGreaterThan(0)
        expect(aBootstrap.active_course?.enrollment.id).not.toBe(bBootstrap.active_course?.enrollment.id)

        const completedBCourse = bBootstrap.cabinet.courses.find((course) => course.status === 'completed')
        expect(completedBCourse).toBeTruthy()
        expect(bBootstrap.cabinet.completed_courses).toBe(1)
        expect(aBootstrap.cabinet.completed_courses).toBe(0)
        expect(aBootstrap.cabinet.courses.some((course) => course.course_id === completedBCourse?.course_id)).toBe(false)
        expect(JSON.stringify(aBootstrap)).not.toContain(PRIVATE_ANSWER_B)
        expect(JSON.stringify(aBootstrap)).not.toContain(COMPLETED_RESULT_B)

        await expect(a.page.locator('.mini-current-panel')).toContainText('E2E Course A')
        await expect(a.page.locator('.mini-current-panel')).not.toContainText('E2E Course B')
        await expect(b.page.locator('.mini-current-panel')).toContainText('E2E Course B')
        await expect(b.page.locator('.mini-history-panel')).toContainText('E2E Student B Completed Course')
        await expect(a.page.locator('main')).not.toContainText('E2E Student B Completed Course')
      })

      await test.step('verify the Mini App chat interface displays only its own student history', async () => {
        await Promise.all([
          a.page.locator('.mini-message-button').click(),
          b.page.locator('.mini-message-button').click(),
        ])
        await expect(a.page.locator('.mini-chat-thread')).toContainText(PRIVATE_CHAT_A)
        await expect(a.page.locator('.mini-chat-thread')).not.toContainText(PRIVATE_CHAT_B)
        await expect(b.page.locator('.mini-chat-thread')).toContainText(PRIVATE_CHAT_B)
        await expect(b.page.locator('.mini-chat-thread')).not.toContainText(PRIVATE_CHAT_A)
      })

      await test.step('verify parallel authenticated API requests remain scoped to each account', async () => {
        const parallel = await Promise.all([
          ...Array.from({ length: 10 }, () => api<Bootstrap>(a.page, '/api/v1/miniapp/bootstrap')),
          ...Array.from({ length: 10 }, () => api<Bootstrap>(b.page, '/api/v1/miniapp/bootstrap')),
        ])
        expect(parallel.every((response) => response.status === 200)).toBe(true)
        const aResults = parallel.slice(0, 10).map((response) => response.body as Bootstrap)
        const bResults = parallel.slice(10).map((response) => response.body as Bootstrap)
        expect(aResults.every((body) => body.student.display_name === STUDENT_A.name)).toBe(true)
        expect(bResults.every((body) => body.student.display_name === STUDENT_B.name)).toBe(true)
      })
    } finally {
      await closeStudents(a, b)
    }
  })

  test('rejects foreign run, lesson, answer, progress, completion and chat identifiers', async ({ browser }) => {
    const a = await openStudent(browser, STUDENT_A)
    const b = await openStudent(browser, STUDENT_B)
    try {
      const aBootstrap = responseBody(await api<Bootstrap>(a.page, '/api/v1/miniapp/bootstrap'))
      const bBootstrap = responseBody(await api<Bootstrap>(b.page, '/api/v1/miniapp/bootstrap'))
      const runA = aBootstrap.active_course!.enrollment.id
      const runB = bBootstrap.active_course!.enrollment.id

      const bRunLessons = responseBody(await api<RunLessons>(
        b.page,
        `/api/v1/miniapp/course-runs/${runB}/lessons`,
      ))
      const bLessonId = bRunLessons.lessons[0]?.lesson_id
      expect(bLessonId).toBeGreaterThan(0)

      const bLessonState = responseBody(await api<LessonState>(
        b.page,
        `/api/v1/miniapp/course-runs/${runB}/lessons/${bLessonId}/start`,
        { method: 'POST', body: {} },
      ))
      const bEnrollmentId = bLessonState.progress.enrollment.id
      const bQuestionId = bLessonState.questions[0]?.id
      expect(bQuestionId).toBeGreaterThan(0)
      expect(bLessonState.questions[0]?.saved_answer?.answer_text).toBe(PRIVATE_ANSWER_B)
      expect(bLessonState.questions[0]?.latest_attempt?.processing_status).toBe('completed')

      await test.step('reject attempts to start another student’s course through a forged course ID', async () => {
        const foreignCourseID = bBootstrap.active_course!.enrollment.course_id
        const startForeignCourse = await api(a.page, `/api/v1/miniapp/courses/${foreignCourseID}/start`, {
          method: 'POST',
          body: { mode: 'ai' },
        })
        expect(startForeignCourse.status).toBe(409)
        expect(startForeignCourse.raw).toContain('active_course_exists')
        const afterAttempt = responseBody(await api<Bootstrap>(b.page, '/api/v1/miniapp/bootstrap'))
        expect(afterAttempt.active_course?.enrollment.id).toBe(runB)
      })

      await test.step('reject foreign course run, lesson and question paths at the backend', async () => {
        expect((await api(a.page, `/api/v1/miniapp/course-runs/${runB}/lessons`)).status).toBe(404)

        expect((await api(a.page,
          `/api/v1/miniapp/course-runs/${runA}/lessons/${bLessonId}/start`,
          { method: 'POST', body: {} },
        )).status).toBe(404)

        expect((await api(a.page,
          `/api/v1/miniapp/lesson-enrollments/${bEnrollmentId}/questions/${bQuestionId}`,
        )).status).toBe(404)
      })

      await test.step('reject foreign answer submission, progress navigation and lesson completion', async () => {
        expect((await api(a.page,
          `/api/v1/miniapp/lesson-enrollments/${bEnrollmentId}/questions/${bQuestionId}/answer`,
          {
            method: 'POST',
            body: {
              answer_text: 'unauthorized overwrite',
              selected_option_ids: [],
              idempotency_key: randomUUID(),
            },
          },
        )).status).toBe(404)

        expect((await api(a.page,
          `/api/v1/miniapp/lesson-enrollments/${bEnrollmentId}/questions/navigate`,
          { method: 'POST', body: { direction: 'next' } },
        )).status).toBe(404)

        expect((await api(a.page,
          `/api/v1/miniapp/lesson-enrollments/${bEnrollmentId}/complete`,
          { method: 'POST', body: {} },
        )).status).toBe(404)
      })

      await test.step('ignore caller-supplied student and conversation IDs', async () => {
        const forgedBootstrap = responseBody(await api<Bootstrap>(
          a.page,
          `/api/v1/miniapp/bootstrap?student_id=${STUDENT_B.id}&telegram_id=${STUDENT_B.id}`,
        ))
        expect(forgedBootstrap.student.display_name).toBe(STUDENT_A.name)
        expect(forgedBootstrap.cabinet.courses.some((course) => course.course_id === bBootstrap.active_course?.enrollment.course_id)).toBe(false)

        const [aConversation, bConversation] = await Promise.all([
          api<Conversation>(a.page, '/api/v1/miniapp/conversation'),
          api<Conversation>(b.page, '/api/v1/miniapp/conversation'),
        ])
        const ownConversation = responseBody(aConversation)
        const foreignConversation = responseBody(bConversation)
        expect(ownConversation.conversation.id).not.toBe(foreignConversation.conversation.id)

        const foreignMessageId = foreignConversation.messages[0]?.id
        expect(foreignMessageId).toBeGreaterThan(0)
        const cursorTampering = responseBody(await api<{ messages: Array<{ body_text: string | null }> }>(
          a.page,
          `/api/v1/miniapp/conversation/messages?before_message_id=${foreignMessageId}`,
        ))
        expect(JSON.stringify(cursorTampering)).toContain(PRIVATE_CHAT_A)
        expect(JSON.stringify(cursorTampering)).not.toContain(PRIVATE_CHAT_B)

        const bodyTampering = await api(a.page, '/api/v1/miniapp/conversation/messages', {
          method: 'POST',
          body: {
            body_text: 'must not be routed into another conversation',
            idempotency_key: randomUUID(),
            student_id: STUDENT_B.id,
            conversation_id: foreignConversation.conversation.id,
          },
        })
        expect(bodyTampering.status).toBe(400)
      })

      await test.step('allow public course metadata but never return another student private state', async () => {
        const completedBCourse = bBootstrap.cabinet.courses.find((course) => course.status === 'completed')
        expect(completedBCourse).toBeTruthy()
        const publicCourse = await api(a.page, `/api/v1/miniapp/courses/${completedBCourse!.course_id}`)
        expect(publicCourse.status).toBe(200)
        expect(publicCourse.raw).not.toContain(PRIVATE_ANSWER_B)
        expect(publicCourse.raw).not.toContain(COMPLETED_RESULT_B)
        expect(publicCourse.raw).not.toContain(PRIVATE_CHAT_B)
      })
    } finally {
      await closeStudents(a, b)
    }
  })

  test('binds signed initData to each session and enforces replay, expiry and revocation', async ({ browser }) => {
    const a = await openStudent(browser, STUDENT_A)
    const b = await openStudent(browser, STUDENT_B)
    try {
      const [cookieA, cookieB] = await Promise.all([
        a.context.cookies(),
        b.context.cookies(),
      ])
      const sessionA = cookieA.find((cookie) => cookie.name === 'miniapp_session')
      const sessionB = cookieB.find((cookie) => cookie.name === 'miniapp_session')
      expect(sessionA?.value).toBeTruthy()
      expect(sessionB?.value).toBeTruthy()
      expect(sessionA?.value).not.toBe(sessionB?.value)

      await test.step('reject a valid Telegram identity that does not match the cookie session', async () => {
        expect((await api(a.page, '/api/v1/miniapp/bootstrap', { initData: b.initData })).status).toBe(401)

        const tampered = new URLSearchParams(a.initData)
        tampered.set('hash', '0'.repeat(64))
        expect((await api(a.page, '/api/v1/miniapp/bootstrap', {
          initData: tampered.toString(),
        })).status).toBe(401)

        const expiredInitData = signedTelegramInitData(
          STUDENT_A,
          new Date(Date.now() - 24 * 60 * 60 * 1000),
        )
        expect((await api(a.page, '/api/v1/miniapp/auth/session', {
          method: 'POST',
          initData: expiredInitData,
        })).status).toBe(401)

        expect((await api(a.page, '/api/v1/miniapp/bootstrap')).status).toBe(200)
      })

      await test.step('reject replay of the exact signed initData payload', async () => {
        const replay = await api(a.page, '/api/v1/miniapp/auth/session', {
          method: 'POST',
        })
        expect(replay.status).toBe(409)
      })

      await test.step('expire a real Redis session and reject subsequent browser requests', async () => {
        expireRedisSession(sessionB!.value)
        await expect.poll(
          async () => (await api(b.page, '/api/v1/miniapp/bootstrap')).status,
          { timeout: 10_000, intervals: [100, 250, 500] },
        ).toBe(401)

        expect((await api(b.page, '/api/v1/miniapp/auth/session')).status).toBe(401)
      })

      await test.step('revoke the other session with logout and reject its next request', async () => {
        expect((await api(a.page, '/api/v1/miniapp/auth/logout', { method: 'POST' })).status).toBe(204)
        expect((await api(a.page, '/api/v1/miniapp/bootstrap')).status).toBe(401)
        expect((await api(a.page, '/api/v1/miniapp/auth/session')).status).toBe(401)
      })
    } finally {
      await closeStudents(a, b)
    }
  })
})
