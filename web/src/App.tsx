import { useCallback, useEffect, useMemo, useState, type FormEvent } from 'react'
import { QRCodeSVG } from 'qrcode.react'
import {
  getDashboardStatistics, getStaffSession, listCourseLessons, listCuratorBrowseCourseLessons, listCuratorBrowseCourses, listStaffCourses, loginStaff, logoutStaff,
  type Course, type DashboardStatistics, type Lesson, type StaffIdentity, type StaffLesson, type StaffLoginChallenge,
  verifyStaffMFA,
} from './api'
import DocxImportPage from './DocxImportPage'
import StudentsPage from './StudentsPage'
import StaffManagementPage from './StaffManagementPage'
import ConversationsPage from './ConversationsPage'
import TelegramSettingsPage from './TelegramSettingsPage'
import PasswordChangePage from './PasswordChangePage'
import StaffSecurityPage from './StaffSecurityPage'
import './catalog.css'
import './auth.css'

type Page = 'overview' | 'courses' | 'lessons' | 'docx-import' | 'students' | 'staff' | 'dialogs' | 'telegram' | 'security'
type AuthState = 'checking' | 'signed-out' | 'signed-in'
type IconName = 'grid' | 'book' | 'layers' | 'file-up' | 'chevron' | 'menu' | 'x' | 'logout' | 'search' | 'refresh' | 'users' | 'staff' | 'messages' | 'telegram' | 'shield'
const iconPaths: Record<IconName, string> = {
  grid: 'M3 3h7v7H3z M14 3h7v4h-7z M14 10h7v11h-7z M3 13h7v8H3z',
  book: 'M4 4.5A2.5 2.5 0 0 1 6.5 2H20v17H6.5A2.5 2.5 0 0 0 4 21.5z M4 4.5v17 M8 6h8 M8 10h7',
  layers: 'm12 3 9 5-9 5-9-5 9-5z M3 12l9 5 9-5 M3 16l9 5 9-5',
  'file-up': 'M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z M14 2v6h6 M12 18v-7 M9 14l3-3 3 3',
  chevron: 'm9 18 6-6-6-6', menu: 'M4 6h16 M4 12h16 M4 18h16',
  x: 'M18 6 6 18 M6 6l12 12', logout: 'M10 17l5-5-5-5 M15 12H3 M12 3h6a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2h-6',
  search: 'm20 20-4.5-4.5 M18 10.5a7.5 7.5 0 1 1-15 0 7.5 7.5 0 0 1 15 0z',
  refresh: 'M20 7v5h-5 M4 17v-5h5 M5.6 9a7 7 0 0 1 12-2L20 12 M4 12l2.4 5a7 7 0 0 0 12-2',
  users: 'M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2 M9 11a4 4 0 1 0 0-8 4 4 0 0 0 0 8 M22 21v-2a4 4 0 0 0-3-3.87 M16 3.13a4 4 0 0 1 0 7.75',
  staff: 'M12 12a4 4 0 1 0 0-8 4 4 0 0 0 0 8 M4 21v-2a8 8 0 0 1 16 0v2 M19 8h3 M20.5 6.5v3',
  messages: 'M21 11.5a8.5 8.5 0 0 1-8.5 8.5 9 9 0 0 1-4-.9L3 21l1.9-5.5a9 9 0 0 1-.9-4A8.5 8.5 0 0 1 12.5 3H13a8.5 8.5 0 0 1 8 8v.5z M8 10h8 M8 14h5',
  telegram: 'M21.8 3.2 18.6 20c-.2 1.2-.9 1.5-1.8.9l-5-3.7-2.4 2.3c-.3-.3-.3-.5-.8-.5l.4-5.1 9.3-8.4c.4-.4-.1-.6-.6-.2L6 13.7l-4.8-1.5c-1-.3-1-1 .2-1.5L20 3.1c.9-.3 1.9.2 1.8.1z',
  shield: 'M12 22s8-4 8-11V5l-8-3-8 3v6c0 7 8 11 8 11z M9 12l2 2 4-4',
}
const navigation: { id: Page; label: string; icon: IconName }[] = [
  { id: 'overview', label: 'Обзор', icon: 'grid' },
  { id: 'courses', label: 'Курсы', icon: 'book' },
  { id: 'lessons', label: 'Уроки', icon: 'layers' },
  { id: 'docx-import', label: 'Управление курсами', icon: 'book' },
  { id: 'students', label: 'Ученики', icon: 'users' },
  { id: 'dialogs', label: 'Диалоги', icon: 'messages' },
  { id: 'telegram', label: 'Уведомления', icon: 'telegram' },
  { id: 'security', label: 'Безопасность', icon: 'shield' },
  { id: 'staff', label: 'Сотрудники', icon: 'staff' },
]
const pageTitles: Record<Page, string> = {
  overview: 'Обзор', courses: 'Курсы', lessons: 'Уроки', 'docx-import': 'Управление курсами',
  students: 'Ученики', staff: 'Сотрудники', dialogs: 'Диалоги', telegram: 'Уведомления', security: 'Безопасность',
}

type RegistrationPeriod = 'day' | 'week' | 'month' | 'year'
type CuratorPerformancePeriodDays = 7 | 30 | 90
const curatorPerformancePeriodOptions: CuratorPerformancePeriodDays[] = [7, 30, 90]
const registrationPeriodLabels: Record<RegistrationPeriod, string> = {
  day: 'Сегодня',
  week: 'Неделя',
  month: 'Месяц',
  year: 'Год',
}
const registrationPeriodDescriptions: Record<RegistrationPeriod, string> = {
  day: 'Новые участники за сегодня',
  week: 'Новые участники с начала недели',
  month: 'Новые участники с начала месяца',
  year: 'Новые участники с начала года',
}

function formatRegistrationDate(value: string): string {
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return 'Дата неизвестна'
  return new Intl.DateTimeFormat('ru-RU', { day: 'numeric', month: 'short' }).format(date)
}

function formatDashboardNumber(value: number): string {
  return new Intl.NumberFormat('ru-RU').format(value)
}

function DashboardRing({
  percentage, title, detail, accent,
}: {
  percentage: number
  title: string
  detail: string
  accent: 'brand' | 'green' | 'amber'
}) {
  const value = Math.max(0, Math.min(100, Math.round(percentage)))
  const circumference = 2 * Math.PI * 43
  const offset = circumference * (1 - value / 100)

  return <div className="dashboard-ring" role="img" aria-label={`${title}: ${value} процентов. ${detail}`}>
    <div className="dashboard-ring-visual">
      <svg viewBox="0 0 100 100" aria-hidden="true">
        <circle className="dashboard-ring-track" cx="50" cy="50" r="43" />
        <circle className={`dashboard-ring-progress dashboard-ring-progress--${accent}`}
          cx="50" cy="50" r="43" strokeDasharray={circumference} strokeDashoffset={offset} />
      </svg>
      <strong>{value}%</strong>
    </div>
    <div className="dashboard-ring-copy">
      <strong>{title}</strong>
      <span>{detail}</span>
    </div>
  </div>
}

function Icon({ name, size = 18 }: { name: IconName; size?: number }) {
  return <svg aria-hidden="true" width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" strokeLinejoin="round"><path d={iconPaths[name]} /></svg>
}

function LoginPage({
  error, email, password, busy, onEmailChange, onPasswordChange, onSubmit,
  mfaChallenge, mfaCode, recoveryCodes, onMfaCodeChange, onCancelMFA, onContinue,
}: {
  error: string
  email: string
  password: string
  busy: boolean
  onEmailChange: (value: string) => void
  onPasswordChange: (value: string) => void
  onSubmit: (event: FormEvent<HTMLFormElement>) => void
  mfaChallenge: StaffLoginChallenge | null
  mfaCode: string
  recoveryCodes: string[]
  onMfaCodeChange: (value: string) => void
  onCancelMFA: () => void
  onContinue: () => void
}) {
  const [totpCopied, setTotpCopied] = useState(false)
  const [totpCopyError, setTotpCopyError] = useState('')

  useEffect(() => {
    setTotpCopied(false)
    setTotpCopyError('')
  }, [mfaChallenge?.totp_secret])

  async function copyTOTPSecret() {
    if (!mfaChallenge?.totp_secret) return
    try {
      await navigator.clipboard.writeText(mfaChallenge.totp_secret)
      setTotpCopied(true)
      setTotpCopyError('')
    } catch {
      setTotpCopied(false)
      setTotpCopyError('Не удалось скопировать автоматически. Выделите ключ и скопируйте его вручную.')
    }
  }

  return <main className="auth-shell">
    <section className="auth-card" aria-labelledby="auth-heading">
      <div className="auth-brand">
        <div className="auth-brand-mark" aria-hidden="true"><span /><span /><span /></div>
        <div><strong>Слово</strong><span>ОБУЧАЮЩАЯ ПЛАТФОРМА</span></div>
      </div>
      <p className="eyebrow">ЗАКРЫТАЯ РАБОЧАЯ ОБЛАСТЬ</p>
      <h1 id="auth-heading">{recoveryCodes.length ? 'Сохраните резервные коды' : mfaChallenge ? (mfaChallenge.mfa_enrollment ? 'Настройка защиты' : 'Подтверждение входа') : 'Вход в платформу'}</h1>
      {error && <p className="auth-error" role="alert">{error}</p>}
      {recoveryCodes.length > 0 ? <>
        <p className="auth-subtitle">MFA включена. Сохраните эти одноразовые резервные коды в менеджере паролей или другом безопасном месте. Повторно они показаны не будут.</p>
        <ol className="auth-recovery-codes">{recoveryCodes.map((code) => <li key={code}><code>{code}</code></li>)}</ol>
        <button className="primary-button auth-submit" type="button" onClick={onContinue}>Я сохранил коды, открыть панель</button>
      </> : mfaChallenge ? <>
        {mfaChallenge.mfa_enrollment ? <>
          <p className="auth-subtitle">Для всех сотрудников обязательна двухфакторная защита. Добавьте новую запись в Aegis, 2FAS или Google Authenticator. Можно открыть URI в совместимом приложении или ввести ключ вручную.</p>
          <div className="auth-totp-setup">
            {mfaChallenge.totp_uri && <div className="auth-totp-qr">
              <QRCodeSVG value={mfaChallenge.totp_uri} size={136} level="M" includeMargin
                title="QR-код для подключения Google Authenticator" />
              <span>Отсканируйте камерой приложения</span>
            </div>}
            <div className="auth-totp-manual">
              <div className="auth-totp-secret">
                <span>Или введите ключ вручную</span>
                <code>{mfaChallenge.totp_secret}</code>
              </div>
              <button className="secondary-button auth-totp-copy" type="button" onClick={() => void copyTOTPSecret()}>
                {totpCopied ? 'Ключ скопирован' : 'Скопировать ключ'}
              </button>
              {totpCopyError && <p className="auth-copy-error" role="alert">{totpCopyError}</p>}
              {mfaChallenge.totp_uri && <a className="auth-totp-link" href={mfaChallenge.totp_uri}>Открыть в приложении-аутентификаторе</a>}
            </div>
          </div>
          <p className="auth-footnote auth-totp-warning">QR-код и ключ содержат один и тот же секрет. Не показывайте их посторонним и не отправляйте в чаты.</p>
        </> : <p className="auth-subtitle">Введите шестизначный код из приложения-аутентификатора. Также можно использовать один из неиспользованных резервных кодов.</p>}
        <form className="auth-form" onSubmit={onSubmit}>
          <label className="docx-field"><span>{mfaChallenge.mfa_enrollment ? 'Код из приложения для подтверждения настройки' : 'Код приложения или резервный код'}</span>
            <input className="docx-input" type="text" inputMode="text" autoComplete="one-time-code" autoFocus required maxLength={64} value={mfaCode} onChange={(event) => onMfaCodeChange(event.target.value)} />
          </label>
          <button className="primary-button auth-submit" type="submit" disabled={busy}>{busy ? 'Проверяем…' : 'Подтвердить'}</button>
          <button className="secondary-button auth-submit" type="button" onClick={onCancelMFA} disabled={busy}>Вернуться ко входу</button>
        </form>
        <p className="auth-footnote">Код действует ограниченное время. Challenge истекает через 5 минут и блокируется после 5 попыток.</p>
      </> : <>
        <p className="auth-subtitle">Войдите под учётной записью администратора или сотрудника, чтобы открыть панель управления.</p>
        <form className="auth-form" onSubmit={onSubmit}>
          <label className="docx-field"><span>Email</span><input className="docx-input" type="email" autoComplete="username" required maxLength={254} value={email} onChange={(event) => onEmailChange(event.target.value)} /></label>
          <label className="docx-field"><span>Пароль</span><input className="docx-input" type="password" autoComplete="current-password" required maxLength={1024} value={password} onChange={(event) => onPasswordChange(event.target.value)} /></label>
          <button className="primary-button auth-submit" type="submit" disabled={busy}>{busy ? 'Входим…' : 'Войти'}</button>
        </form>
        <p className="auth-footnote">Новая учётная запись создаётся при первом запуске backend, если активного администратора ещё нет. Публичной регистрации нет.</p>
      </>}
    </section>
  </main>
}
function App() {
  const [authState, setAuthState] = useState<AuthState>('checking')
  const [staff, setStaff] = useState<StaffIdentity | null>(null)
  const [authError, setAuthError] = useState('')
  const [email, setEmail] = useState('')
  const [password, setPassword] = useState('')
  const [loginBusy, setLoginBusy] = useState(false)
  const [mfaChallenge, setMfaChallenge] = useState<StaffLoginChallenge | null>(null)
  const [mfaCode, setMfaCode] = useState('')
  const [mfaRecoveryCodes, setMfaRecoveryCodes] = useState<string[]>([])
  const [mfaPendingStaff, setMfaPendingStaff] = useState<StaffIdentity | null>(null)
  const [logoutBusy, setLogoutBusy] = useState(false)
  const [logoutError, setLogoutError] = useState('')
  const [activePage, setActivePage] = useState<Page>(() => {
    const page = new URLSearchParams(window.location.search).get('page')
    return page === 'dialogs' || page === 'telegram' || page === 'security' ? page : 'overview'
  })
  const [initialConversationID, setInitialConversationID] = useState<number | null>(() => {
    const value = Number(new URLSearchParams(window.location.search).get('conversation_id'))
    return Number.isSafeInteger(value) && value > 0 ? value : null
  })
  const [conversationDraft, setConversationDraft] = useState('')
  const [searchTerm, setSearchTerm] = useState('')
  const [sidebarOpen, setSidebarOpen] = useState(false)
  const [courses, setCourses] = useState<Course[]>([])
  const [coursesState, setCoursesState] = useState<'loading' | 'loaded' | 'error'>('loading')
  const [coursesError, setCoursesError] = useState('')
  const [coursesRevision, setCoursesRevision] = useState(0)
  const [dashboardStats, setDashboardStats] = useState<DashboardStatistics | null>(null)
  const [dashboardStatsState, setDashboardStatsState] = useState<'loading' | 'loaded' | 'error'>('loading')
  const [dashboardStatsError, setDashboardStatsError] = useState('')
  const [dashboardStatsRevision, setDashboardStatsRevision] = useState(0)
  const [registrationPeriod, setRegistrationPeriod] = useState<RegistrationPeriod>('week')
  const [curatorPerformancePeriodDays, setCuratorPerformancePeriodDays] = useState<CuratorPerformancePeriodDays>(30)
  const [selectedCourseID, setSelectedCourseID] = useState<number | null>(null)
  const [expandedCourseID, setExpandedCourseID] = useState<number | null>(null)
  const [curatorLessons, setCuratorLessons] = useState<StaffLesson[]>([])
  const [curatorLessonsState, setCuratorLessonsState] = useState<'idle' | 'loading' | 'loaded' | 'error'>('idle')
  const [curatorLessonsError, setCuratorLessonsError] = useState('')
  const [curatorLessonsRevision, setCuratorLessonsRevision] = useState(0)
  const [lessons, setLessons] = useState<Lesson[]>([])
  const [lessonsState, setLessonsState] = useState<'idle' | 'loading' | 'loaded' | 'error'>('idle')
  const [lessonsError, setLessonsError] = useState('')

  const onSessionExpired = useCallback(() => {
    setStaff(null)
    setAuthError('Сессия завершена. Войдите в систему ещё раз.')
    setAuthState('signed-out')
  }, [])

  useEffect(() => {
    const controller = new AbortController()
    void getStaffSession(controller.signal).then((session) => {
      if (controller.signal.aborted) return
      if (session) {
        setStaff(session.staff)
        setAuthState('signed-in')
      } else {
        setAuthState('signed-out')
      }
    }).catch((error: unknown) => {
      if (controller.signal.aborted) return
      setAuthError(error instanceof Error ? error.message : 'Не удалось проверить сессию.')
      setAuthState('signed-out')
    })
    return () => controller.abort()
  }, [])

  useEffect(() => {
    if (authState !== 'signed-in' || !staff || staff.must_change_password) return
    const controller = new AbortController()
    setCoursesState('loading')
    setCoursesError('')
    const loadCourses = staff.roles.includes('administrator') ? listStaffCourses : listCuratorBrowseCourses
    void loadCourses(controller.signal).then((items) => {
      if (controller.signal.aborted) return
      setCourses(items)
      setCoursesState('loaded')
      setSelectedCourseID((current) => current !== null && items.some((item) => item.id === current)
        ? current : items.find((item) => item.status === 'published')?.id ?? null)
    }).catch((error: unknown) => {
      if (controller.signal.aborted) return
      const message = error instanceof Error ? error.message : 'Не удалось загрузить курсы.'
      setCoursesError(message)
      setCoursesState('error')
      if (message.includes('Сессия завершена')) {
        setStaff(null)
        setAuthError(message)
        setAuthState('signed-out')
      }
    })
    return () => controller.abort()
  }, [authState, staff, coursesRevision])

  useEffect(() => {
    if (authState !== 'signed-in' || !staff || staff.must_change_password || activePage !== 'overview') return
    const hasDashboardAccess = staff.roles.some((role) => role === 'administrator' || role === 'curator')
    if (!hasDashboardAccess) {
      setDashboardStats(null)
      setDashboardStatsState('loaded')
      setDashboardStatsError('')
      return
    }

    const controller = new AbortController()
    setDashboardStatsState('loading')
    setDashboardStatsError('')
    let timezone = 'UTC'
    try {
      timezone = Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'
    } catch {
      // UTC is the API default if the browser does not expose a time zone.
    }

    void getDashboardStatistics(timezone, curatorPerformancePeriodDays, controller.signal).then((statistics) => {
      if (controller.signal.aborted) return
      setDashboardStats(statistics)
      setDashboardStatsState('loaded')
    }).catch((error: unknown) => {
      if (controller.signal.aborted) return
      const message = error instanceof Error ? error.message : 'Не удалось загрузить статистику главной страницы.'
      setDashboardStatsError(message)
      setDashboardStatsState('error')
      if (message.includes('Сессия завершена')) onSessionExpired()
    })
    return () => controller.abort()
  }, [authState, staff, activePage, dashboardStatsRevision, curatorPerformancePeriodDays, onSessionExpired])

  useEffect(() => {
    if (authState !== 'signed-in' || activePage !== 'lessons' || selectedCourseID === null) return
    const selected = courses.find((course) => course.id === selectedCourseID)
    if (!selected || selected.status !== 'published') {
      setLessons([])
      setLessonsState('loaded')
      setLessonsError('')
      return
    }
    const controller = new AbortController()
    setLessonsState('loading')
    setLessonsError('')
    void listCourseLessons(selectedCourseID, controller.signal).then((items) => {
      if (controller.signal.aborted) return
      setLessons(items)
      setLessonsState('loaded')
    }).catch((error: unknown) => {
      if (controller.signal.aborted) return
      const message = error instanceof Error ? error.message : 'Не удалось загрузить уроки.'
      setLessonsError(message)
      setLessonsState('error')
    })
    return () => controller.abort()
  }, [authState, activePage, selectedCourseID, courses])

  useEffect(() => {
    if (
      authState !== 'signed-in' ||
      !staff ||
      staff.must_change_password ||
      staff.roles.includes('administrator') ||
      activePage !== 'courses' ||
      expandedCourseID === null
    ) return

    const selected = courses.find((course) => course.id === expandedCourseID)
    if (!selected) {
      setCuratorLessons([])
      setCuratorLessonsState('loaded')
      setCuratorLessonsError('')
      return
    }

    const controller = new AbortController()
    setCuratorLessonsState('loading')
    setCuratorLessonsError('')
    void listCuratorBrowseCourseLessons(expandedCourseID, controller.signal).then((items) => {
      if (controller.signal.aborted) return
      setCuratorLessons(items)
      setCuratorLessonsState('loaded')
    }).catch((error: unknown) => {
      if (controller.signal.aborted) return
      const message = error instanceof Error ? error.message : 'Не удалось загрузить уроки курса.'
      setCuratorLessonsError(message)
      setCuratorLessonsState('error')
      if (message.includes('Сессия завершена')) onSessionExpired()
    })
    return () => controller.abort()
  }, [authState, activePage, staff, expandedCourseID, curatorLessonsRevision, courses, onSessionExpired])

  async function handleLogin(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setAuthError('')
    setLoginBusy(true)
    try {
      if (mfaChallenge) {
        const verified = await verifyStaffMFA(mfaChallenge.challenge_token, mfaCode)
        setMfaChallenge(null)
        setMfaCode('')
        setPassword('')
        if (verified.recovery_codes && verified.recovery_codes.length > 0) {
          setMfaPendingStaff(verified.staff)
          setMfaRecoveryCodes(verified.recovery_codes)
          return
        }
        setStaff(verified.staff)
        setAuthState('signed-in')
      } else {
        const result = await loginStaff(email, password)
        setPassword('')
        if (!('staff' in result)) {
          setMfaChallenge(result)
          setMfaCode('')
          return
        }
        setStaff(result.staff)
        setAuthState('signed-in')
      }
    } catch (error: unknown) {
      setAuthError(error instanceof Error ? error.message : 'Не удалось войти в систему.')
    } finally {
      setLoginBusy(false)
    }
  }

  function cancelMFA() {
    setMfaChallenge(null)
    setMfaCode('')
    setAuthError('')
  }

  function completeMFAEnrollment() {
    if (!mfaPendingStaff) return
    setStaff(mfaPendingStaff)
    setMfaPendingStaff(null)
    setMfaRecoveryCodes([])
    setAuthState('signed-in')
  }

  async function handleLogout() {
    setLogoutError('')
    setLogoutBusy(true)
    try {
      await logoutStaff()
      setStaff(null)
      setPassword('')
      setMfaChallenge(null)
      setMfaCode('')
      setMfaPendingStaff(null)
      setMfaRecoveryCodes([])
      setAuthError('')
      setLogoutError('')
      setAuthState('signed-out')
      setCourses([])
      setLessons([])
      setActivePage('overview')
    } catch (error: unknown) {
      setLogoutError(error instanceof Error ? error.message : 'Не удалось завершить сессию.')
    } finally {
      setLogoutBusy(false)
    }
  }

  const filteredCourses = useMemo(() => {
    const query = searchTerm.trim().toLocaleLowerCase('ru-RU')
    return query ? courses.filter((course) => (course.title + ' ' + course.category_title + ' ' + (course.description ?? '')).toLocaleLowerCase('ru-RU').includes(query)) : courses
  }, [courses, searchTerm])
  const filteredLessons = useMemo(() => {
    const query = searchTerm.trim().toLocaleLowerCase('ru-RU')
    return query ? lessons.filter((lesson) => (lesson.title + ' ' + (lesson.description ?? '')).toLocaleLowerCase('ru-RU').includes(query)) : lessons
  }, [lessons, searchTerm])
  const publishedCourses = courses.filter((course) => course.status === 'published')
  const expandedCourse = courses.find((course) => course.id === expandedCourseID) ?? null
  const registeredStudentCount = dashboardStats?.participants.total ?? 0
  const learningStudentCount = dashboardStats?.learning.active_participants ?? 0
  const completedStudentCount = dashboardStats?.learning.completed_course_participants ?? 0
  const isAdministrator = staff?.roles.includes('administrator') ?? false
  const activeCuratorCount = dashboardStats?.curators?.active ?? 0
  const newRegistrationsCount = dashboardStats
    ? dashboardStats.registrations[registrationPeriod === 'day' ? 'today' : registrationPeriod]
    : 0
  const recentRegistrations = dashboardStats?.recent_registrations ?? []
  const registrationBuckets = dashboardStats?.registration_series[registrationPeriod] ?? []
  const registrationBucketMax = Math.max(0, ...registrationBuckets.map((bucket) => bucket.count))
  const learningDistribution = dashboardStats?.distributions.learning_activity.find((item) => item.key === 'learning')
  const activeLearningPercentage = learningDistribution?.percentage ?? 0
  const studentsWithoutActiveLearning = dashboardStats?.learning.not_learning_participants ?? 0
  const curatorAssignmentDistribution = dashboardStats?.distributions.curator_assignments?.find((item) => item.key === 'assigned')
  const curatorAssignedCount = curatorAssignmentDistribution?.count ?? 0
  const curatorAssignmentPercentage = curatorAssignmentDistribution?.percentage ?? 0
  const activeCourseLessonProgress = {
    completed: dashboardStats?.course_progress.completed_lessons ?? 0,
    total: dashboardStats?.course_progress.total_lessons ?? 0,
    students: dashboardStats?.course_progress.participants ?? 0,
  }
  const lessonProgressPercentage = dashboardStats?.course_progress.percentage ?? 0
  const courseModes = dashboardStats?.distributions.course_modes ?? []
  const selfStudyMode = courseModes.find((item) => item.key === 'ai')
  const curatorStudyMode = courseModes.find((item) => item.key === 'curator')
  const selfStudyRuns = selfStudyMode?.count ?? 0
  const curatorStudyRuns = curatorStudyMode?.count ?? 0
  const selfStudyPercentage = selfStudyMode?.percentage ?? 0
  const curatorStudyPercentage = curatorStudyMode?.percentage ?? 0
  const courseModeTotal = selfStudyRuns + curatorStudyRuns
  const selfStudyShare = courseModeTotal > 0 ? selfStudyRuns / courseModeTotal * 100 : 0
  const courseProgressItems = dashboardStats?.course_progress.by_course ?? []
  const participantStatuses = dashboardStats?.distributions.participant_status ?? []
  const activeStatusCount = participantStatuses.find((item) => item.key === 'active')?.count ?? 0
  const inactiveStatusCount = participantStatuses.find((item) => item.key === 'inactive')?.count ?? 0
  const blockedStatusCount = participantStatuses.find((item) => item.key === 'blocked')?.count ?? 0
  const activeStatusPercentage = participantStatuses.find((item) => item.key === 'active')?.percentage ?? 0
  const inactiveStatusPercentage = participantStatuses.find((item) => item.key === 'inactive')?.percentage ?? 0
  const blockedStatusPercentage = participantStatuses.find((item) => item.key === 'blocked')?.percentage ?? 0
  const participantStatusTotal = activeStatusCount + inactiveStatusCount + blockedStatusCount
  const activeStatusShare = participantStatusTotal > 0 ? activeStatusCount / participantStatusTotal * 100 : 0
  const inactiveStatusShare = participantStatusTotal > 0 ? inactiveStatusCount / participantStatusTotal * 100 : 0
  const participantStatusDonut = `conic-gradient(#49372D 0% ${activeStatusShare}%, #B5A596 ${activeStatusShare}% ${activeStatusShare + inactiveStatusShare}%, #D8C8B5 ${activeStatusShare + inactiveStatusShare}% 100%)`
  const lessonCompletionBuckets = dashboardStats?.lesson_completion_series ?? []
  const lessonCompletionTotal = lessonCompletionBuckets.reduce((total, bucket) => total + bucket.count, 0)
  const lessonCompletionMax = Math.max(0, ...lessonCompletionBuckets.map((bucket) => bucket.count))
  const curatorPerformance = dashboardStats?.curator_performance ?? []
  const toggleCuratorCourse = (courseID: number) => {
    if (expandedCourseID === courseID) {
      setExpandedCourseID(null)
      setCuratorLessons([])
      setCuratorLessonsState('idle')
      setCuratorLessonsError('')
    } else {
      setExpandedCourseID(courseID)
    }
  }

  const navigate = (page: Page, conversationID?: number | null) => {
    const url = new URL(window.location.href)
    if (page === 'dialogs') {
      url.searchParams.set('page', 'dialogs')
      if (conversationID && conversationID > 0) {
        url.searchParams.set('conversation_id', String(conversationID))
        setInitialConversationID(conversationID)
      } else if (conversationID === null) {
        url.searchParams.delete('conversation_id')
        setInitialConversationID(null)
      }
    } else {
      if (page === 'security' || page === 'telegram') url.searchParams.set('page', page)
      else url.searchParams.delete('page')
      url.searchParams.delete('conversation_id')
      setInitialConversationID(null)
      setConversationDraft('')
    }
    window.history.replaceState({}, '', url.toString())
    setActivePage(page); setSidebarOpen(false); setSearchTerm('')
  }

  if (authState === 'checking') {
    return <main className="auth-shell"><div className="auth-loading" role="status">Проверяем сессию…</div></main>
  }
  if (authState === 'signed-in' && staff?.must_change_password) {
    return <PasswordChangePage staff={staff} onComplete={() => {
      setStaff(null)
      setPassword('')
      setAuthError('Пароль изменён. Войдите с новым паролем.')
      setAuthState('signed-out')
    }} />
  }
  if (authState === 'signed-out' || !staff) {
    return <LoginPage error={authError} email={email} password={password} busy={loginBusy}
      onEmailChange={setEmail} onPasswordChange={setPassword} onSubmit={handleLogin}
      mfaChallenge={mfaChallenge} mfaCode={mfaCode} recoveryCodes={mfaRecoveryCodes}
      onMfaCodeChange={setMfaCode} onCancelMFA={cancelMFA} onContinue={completeMFAEnrollment} />
  }

  return <div className="app-shell">
    {sidebarOpen && <button className="sidebar-backdrop" aria-label="Закрыть меню" onClick={() => setSidebarOpen(false)} />}
    <aside className={'sidebar' + (sidebarOpen ? ' sidebar--open' : '')}>
      <div className="brand"><div className="brand-mark" aria-hidden="true"><span /><span /><span /></div><div className="brand-copy"><strong>Слово</strong><span>ОБУЧАЮЩАЯ ПЛАТФОРМА</span></div><button className="icon-button sidebar-close" aria-label="Закрыть меню" onClick={() => setSidebarOpen(false)}><Icon name="x" /></button></div>
      <div className="workspace-switcher"><div className="workspace-avatar">С</div><div className="workspace-copy"><span>Рабочее пространство</span><strong>Библейская платформа</strong></div><span className="workspace-chevron"><Icon name="chevron" size={15} /></span></div>
      <nav className="primary-nav" aria-label="Основная навигация"><p className="nav-caption">МЕНЮ</p>{navigation.filter((item) => {
            if (item.id === 'staff') return staff.roles.includes('administrator')
            if (item.id === 'lessons' || item.id === 'docx-import') return staff.roles.includes('administrator')
            if (item.id === 'dialogs') return staff.roles.includes('curator') || staff.roles.includes('administrator')
            if (item.id === 'telegram') return staff.roles.includes('curator') || staff.roles.includes('administrator')
            if (item.id === 'security') return true
            return true
          }).map((item) => <button key={item.id} className={'nav-item' + (activePage === item.id ? ' nav-item--active' : '')} aria-current={activePage === item.id ? 'page' : undefined} onClick={() => navigate(item.id)}><Icon name={item.icon} /><span>{item.label}</span></button>)}</nav>
      <div className="sidebar-spacer" />
      {isAdministrator && <div className="help-card"><strong>Работа с курсами</strong><p>Создайте категорию и курс, добавьте уроки и опубликуйте их одной кнопкой.</p><button onClick={() => navigate('docx-import')}>Управление курсами <Icon name="chevron" size={14} /></button></div>}
      <div className="sidebar-user"><div className="avatar avatar--dark">{(staff.display_name || staff.email).trim().slice(0, 1).toLocaleUpperCase('ru-RU')}</div><div className="sidebar-user-copy"><strong>{staff.display_name || staff.email}</strong><span>{staff.email}</span></div></div>
    </aside>

    <main className="main-area">
      <header className="topbar">
        <div className="topbar-left"><button className="icon-button mobile-menu" aria-label="Открыть меню" onClick={() => setSidebarOpen(true)}><Icon name="menu" /></button><div className="breadcrumbs"><span>Рабочее пространство</span><Icon name="chevron" size={14} /><strong>{pageTitles[activePage]}</strong></div></div>
        <div className="topbar-actions">
          <label className="search-box"><Icon name="search" size={17} /><input value={searchTerm} onChange={(event) => setSearchTerm(event.target.value)} placeholder={isAdministrator ? "Поиск по курсам и урокам" : "Поиск по курсам"} aria-label={isAdministrator ? "Поиск по курсам и урокам" : "Поиск по курсам"} /></label>
          <span className="topbar-divider" />
          <div className="topbar-user"><div className="avatar avatar--dark">{(staff.display_name || staff.email).trim().slice(0, 1).toLocaleUpperCase('ru-RU')}</div><div><strong>{staff.display_name || staff.email}</strong><span>{staff.email}</span></div></div>
          <button className="secondary-button auth-logout" type="button" onClick={() => void handleLogout()} disabled={logoutBusy}><Icon name="logout" size={15} />{logoutBusy ? 'Выходим…' : 'Выйти'}</button>
        </div>
      </header>
      <div className="page-content">
        {logoutError && <p className="auth-inline-error" role="alert">{logoutError}</p>}
        {coursesState === 'error' && <div className="health-notice health-notice--error" role="alert"><span className="health-dot" />{coursesError}<button onClick={() => setCoursesRevision((revision) => revision + 1)}><Icon name="refresh" size={14} /> Повторить</button></div>}

        {activePage === 'overview' && <>
          <section className="dashboard-heading" aria-labelledby="dashboard-title">
            <div>
              <p className="eyebrow">ПАНЕЛЬ УПРАВЛЕНИЯ</p>
              <h1 id="dashboard-title">Обзор платформы</h1>
              <p className="page-subtitle">Основные показатели обучения и активности участников в одном месте.</p>
            </div>
            <div className="dashboard-heading-actions">
              <span className="dashboard-data-status"><i /> Данные платформы</span>
              <button className="secondary-button dashboard-refresh-button" type="button"
                onClick={() => setDashboardStatsRevision((revision) => revision + 1)}
                disabled={dashboardStatsState === 'loading'}>
                <Icon name="refresh" size={15} /> Обновить
              </button>
            </div>
          </section>

          <section className="dashboard-welcome" aria-label="Приветствие">
            <div className="dashboard-welcome-copy">
              <span className="dashboard-welcome-label"><Icon name="book" size={14} /> СЛОВО · ОБУЧАЮЩАЯ ПЛАТФОРМА</span>
              <h2>Пусть изучение Писания меняет жизнь.</h2>
              <p>Следите за участниками, поддерживайте кураторов и помогайте каждому двигаться вперёд в обучении.</p>
              <button className="dashboard-welcome-button" type="button" onClick={() => navigate('students')}>
                Перейти к участникам <Icon name="chevron" size={15} />
              </button>
            </div>
            <div className="dashboard-welcome-verse">
              <span>ПСАЛОМ 118:105</span>
              <blockquote>«Слово Твое — светильник ноге моей и свет стезе моей».</blockquote>
              <i aria-hidden="true" />
            </div>
            <div className="dashboard-welcome-orb dashboard-welcome-orb--one" aria-hidden="true" />
            <div className="dashboard-welcome-orb dashboard-welcome-orb--two" aria-hidden="true" />
          </section>

          <section className={'stats-grid dashboard-kpi-grid' + (isAdministrator ? ' dashboard-kpi-grid--admin' : '')}
            aria-label="Ключевые показатели">
            <article className="stat-card dashboard-kpi-card">
              <div className="stat-top"><span>{isAdministrator ? 'Всего участников' : 'Участники у вас'}</span><span className="stat-icon stat-icon--mint"><Icon name="users" size={19} /></span></div>
              <div className="stat-value">{dashboardStatsState === 'loaded' ? formatDashboardNumber(registeredStudentCount) : '—'}</div>
              <div className="stat-foot"><span>{isAdministrator ? 'Все зарегистрированные профили' : 'Закреплённые за вами профили'}</span></div>
            </article>
            <article className="stat-card dashboard-kpi-card">
              <div className="stat-top"><span>Сейчас обучаются</span><span className="stat-icon stat-icon--lavender"><Icon name="layers" size={19} /></span></div>
              <div className="stat-value">{dashboardStatsState === 'loaded' ? formatDashboardNumber(learningStudentCount) : '—'}</div>
              <div className="stat-foot"><span>Есть активный курс со статусом «В процессе»</span></div>
            </article>
            <article className="stat-card dashboard-kpi-card">
              <div className="stat-top"><span>Завершили курс</span><span className="stat-icon stat-icon--blue"><Icon name="book" size={19} /></span></div>
              <div className="stat-value">{dashboardStatsState === 'loaded' ? formatDashboardNumber(completedStudentCount) : '—'}</div>
              <div className="stat-foot"><span>Участники с завершённым обучением</span></div>
            </article>
            {isAdministrator && <article className="stat-card dashboard-kpi-card">
              <div className="stat-top"><span>Активные кураторы</span><span className="stat-icon stat-icon--peach"><Icon name="staff" size={19} /></span></div>
              <div className="stat-value">{dashboardStatsState === 'loaded' ? formatDashboardNumber(activeCuratorCount) : '—'}</div>
              <div className="stat-foot"><span>Сотрудники с ролью куратора</span></div>
            </article>}
          </section>

          {dashboardStatsState === 'error' && <div className="health-notice health-notice--error" role="alert">
            <span className="health-dot" />Не удалось загрузить статистику главной страницы: {dashboardStatsError}
            <button type="button" onClick={() => setDashboardStatsRevision((revision) => revision + 1)}><Icon name="refresh" size={14} /> Повторить</button>
          </div>}
          <section className="dashboard-overview-grid" aria-label="Регистрации и новые участники">
            <article className="panel dashboard-registration-panel">
              <div className="dashboard-panel-heading">
                <div>
                  <p className="eyebrow">РОСТ СООБЩЕСТВА</p>
                  <h2>Новые участники</h2>
                  <p>Регистрации за выбранный период</p>
                </div>
                <span className="dashboard-panel-icon"><Icon name="users" size={18} /></span>
              </div>
              <div className="dashboard-period-switch" role="group" aria-label="Период подсчёта регистраций">
                {(Object.keys(registrationPeriodLabels) as RegistrationPeriod[]).map((period) =>
                  <button key={period} className={'dashboard-period-button' + (registrationPeriod === period ? ' dashboard-period-button--active' : '')}
                    type="button" aria-pressed={registrationPeriod === period}
                    onClick={() => setRegistrationPeriod(period)}>{registrationPeriodLabels[period]}</button>)}
              </div>
              <div className="dashboard-registration-total">
                <strong>{dashboardStatsState === 'loaded' ? formatDashboardNumber(newRegistrationsCount) : '—'}</strong>
                <span>{registrationPeriodDescriptions[registrationPeriod]}</span>
              </div>
              <div className="dashboard-period-footnote">
                {registrationPeriod === 'day' ? 'С 00:00 сегодняшнего дня' :
                  registrationPeriod === 'week' ? 'С понедельника текущей недели' :
                    registrationPeriod === 'month' ? 'С первого числа текущего месяца' : 'С 1 января текущего года'}
              </div>
              {dashboardStatsState === 'loaded' ? <div className="dashboard-registration-chart"
                role="img" aria-label={`Новые регистрации: ${registrationBuckets.map((bucket) => `${bucket.title}: ${bucket.count}`).join(', ')}`}>
                <div className="dashboard-registration-chart-grid" aria-hidden="true">
                  {registrationBuckets.map((bucket, index) => {
                    const height = registrationBucketMax > 0 && bucket.count > 0
                      ? Math.max(7, bucket.count / registrationBucketMax * 100) : 0
                    return <div className="dashboard-registration-bar-column" key={bucket.label} title={`${bucket.title}: ${bucket.count}`}>
                      <span className="dashboard-registration-bar-value">{bucket.count > 0 ? bucket.count : ''}</span>
                      <div className="dashboard-registration-bar-track">
                        <span style={{ height: `${height}%`, animationDelay: `${index * 45}ms` }} />
                      </div>
                      <span className="dashboard-registration-bar-label">{bucket.label}</span>
                    </div>
                  })}
                </div>
              </div> : <p className="dashboard-chart-loading" role="status">График появится после загрузки данных.</p>}
            </article>

            <article className="panel dashboard-recent-panel">
              <div className="dashboard-panel-heading">
                <div>
                  <p className="eyebrow">ПОСЛЕДНИЕ РЕГИСТРАЦИИ</p>
                  <h2>Новые участники платформы</h2>
                  <p>{dashboardStatsState === 'loaded' ? `${registeredStudentCount} профилей в доступной области` : 'Загружаем данные…'}</p>
                </div>
                <button className="text-button dashboard-view-all" type="button" onClick={() => navigate('students')}>
                  Все участники <Icon name="chevron" size={14} />
                </button>
              </div>
              {dashboardStatsState === 'loading' && <p className="dashboard-empty-message" role="status">Загружаем регистрации…</p>}
              {dashboardStatsState === 'loaded' && recentRegistrations.length === 0 && <p className="dashboard-empty-message">Пока нет зарегистрированных участников.</p>}
              {dashboardStatsState === 'loaded' && recentRegistrations.length > 0 && <div className="dashboard-recent-list">
                {recentRegistrations.map((student) => {
                  const name = student.staff_label || student.preferred_name || student.display_name || 'Участник без имени'
                  return <div className="dashboard-recent-item" key={student.id}>
                    <span className="dashboard-recent-avatar">{name.trim().slice(0, 1).toLocaleUpperCase('ru-RU')}</span>
                    <span className="dashboard-recent-copy"><strong>{name}</strong><small>{student.telegram_username ? '@' + student.telegram_username : 'Участник Telegram'}</small></span>
                    <time dateTime={student.registered_at}>{formatRegistrationDate(student.registered_at)}</time>
                  </div>
                })}
              </div>}
            </article>
          </section>

          <section className="dashboard-insights-grid dashboard-activity-analytics-grid" aria-label="Статусы участников и динамика завершения уроков">
            <article className="panel dashboard-insight-card">
              <div className="dashboard-panel-heading">
                <div>
                  <p className="eyebrow">СОСТОЯНИЕ АККАУНТОВ</p>
                  <h2>Статусы участников</h2>
                  <p>Активные, неактивные и заблокированные профили</p>
                </div>
                <span className="dashboard-panel-icon dashboard-panel-icon--amber"><Icon name="users" size={18} /></span>
              </div>
              {dashboardStatsState === 'loaded' && participantStatusTotal > 0 ? <>
                <div className="dashboard-mode-chart dashboard-status-chart">
                  <div className="dashboard-mode-donut dashboard-status-donut"
                    role="img"
                    aria-label={`Активные: ${activeStatusCount}, неактивные: ${inactiveStatusCount}, заблокированные: ${blockedStatusCount}`}
                    style={{ background: participantStatusDonut }}>
                    <div className="dashboard-mode-donut-center">
                      <strong>{formatDashboardNumber(participantStatusTotal)}</strong>
                      <span>профилей</span>
                    </div>
                  </div>
                  <div className="dashboard-insight-legend dashboard-mode-legend">
                    <span><i className="dashboard-legend-dot dashboard-legend-dot--green" /> Активные <strong>{formatDashboardNumber(activeStatusCount)} · {formatDashboardNumber(activeStatusPercentage)}%</strong></span>
                    <span><i className="dashboard-legend-dot dashboard-legend-dot--amber" /> Неактивные <strong>{formatDashboardNumber(inactiveStatusCount)} · {formatDashboardNumber(inactiveStatusPercentage)}%</strong></span>
                    <span><i className="dashboard-legend-dot dashboard-legend-dot--brand" /> Заблокированные <strong>{formatDashboardNumber(blockedStatusCount)} · {formatDashboardNumber(blockedStatusPercentage)}%</strong></span>
                  </div>
                </div>
              </> : <p className="dashboard-chart-loading">{dashboardStatsState === 'loaded' ? 'Пока нет участников.' : 'Статусы появятся после загрузки данных.'}</p>}
            </article>

            <article className="panel dashboard-insight-card dashboard-completion-insight-card">
              <div className="dashboard-panel-heading">
                <div>
                  <p className="eyebrow">УЧЕБНАЯ АКТИВНОСТЬ</p>
                  <h2>Завершение уроков</h2>
                  <p>Количество завершённых уроков за последние 14 дней</p>
                </div>
                <span className="dashboard-panel-icon dashboard-panel-icon--green"><Icon name="book" size={18} /></span>
              </div>
              {dashboardStatsState === 'loaded' ? <>
                <div className="dashboard-completion-total">
                  <strong>{formatDashboardNumber(lessonCompletionTotal)}</strong>
                  <span>уроков за 14 дней</span>
                </div>
                <div className="dashboard-registration-chart dashboard-completion-chart">
                  <div className="dashboard-registration-chart-grid dashboard-completion-chart-grid"
                    role="img"
                    aria-label={`Завершённые уроки: ${lessonCompletionBuckets.map((bucket) => `${bucket.title}: ${bucket.count}`).join(', ')}`}>
                    {lessonCompletionBuckets.map((bucket, index) => {
                      const height = lessonCompletionMax > 0 && bucket.count > 0
                        ? Math.max(7, bucket.count / lessonCompletionMax * 100) : 0
                      return <div className="dashboard-registration-bar-column" key={bucket.key} title={`${bucket.title}: ${bucket.count}`}>
                        <span className="dashboard-registration-bar-value">{bucket.count > 0 ? bucket.count : ''}</span>
                        <div className="dashboard-registration-bar-track">
                          <span style={{ height: `${height}%`, animationDelay: `${index * 30}ms` }} />
                        </div>
                        <span className="dashboard-registration-bar-label">{index % 2 === 0 ? bucket.label : ''}</span>
                      </div>
                    })}
                  </div>
                </div>
              </> : <p className="dashboard-chart-loading" role="status">Динамика появится после загрузки данных.</p>}
            </article>
          </section>

          <section className="dashboard-insights-grid" aria-label="Показатели обучения">
            <article className="panel dashboard-insight-card">
              <div className="dashboard-panel-heading">
                <div>
                  <p className="eyebrow">УЧАСТИЕ В ОБУЧЕНИИ</p>
                  <h2>Активность участников</h2>
                  <p>Есть ли у участника курс в процессе прохождения</p>
                </div>
                <span className="dashboard-panel-icon"><Icon name="layers" size={18} /></span>
              </div>
              {dashboardStatsState === 'loaded' && registeredStudentCount > 0 ? <>
                <DashboardRing percentage={activeLearningPercentage} title="Сейчас обучаются"
                  detail={`${formatDashboardNumber(learningStudentCount)} из ${formatDashboardNumber(registeredStudentCount)} участников`} accent="brand" />
                <div className="dashboard-insight-legend">
                  <span><i className="dashboard-legend-dot dashboard-legend-dot--brand" /> Есть активное обучение <strong>{formatDashboardNumber(learningStudentCount)}</strong></span>
                  <span><i className="dashboard-legend-dot dashboard-legend-dot--muted" /> Нет активного обучения <strong>{formatDashboardNumber(studentsWithoutActiveLearning)}</strong></span>
                </div>
              </> : <p className="dashboard-chart-loading">{dashboardStatsState === 'loaded' ? 'Пока нет участников для расчёта.' : 'Показатель появится после загрузки данных.'}</p>}
            </article>

            <article className="panel dashboard-insight-card">
              <div className="dashboard-panel-heading">
                <div>
                  <p className="eyebrow">ПРОГРЕСС УРОКОВ</p>
                  <h2>Выполнение текущих курсов</h2>
                  <p>Доля завершённых уроков в доступных активных курсах</p>
                </div>
                <span className="dashboard-panel-icon dashboard-panel-icon--green"><Icon name="book" size={18} /></span>
              </div>
              {dashboardStatsState === 'loaded' && activeCourseLessonProgress.total > 0 ? <>
                <DashboardRing percentage={lessonProgressPercentage} title="Уроки завершены"
                  detail={`${formatDashboardNumber(activeCourseLessonProgress.completed)} из ${formatDashboardNumber(activeCourseLessonProgress.total)} уроков`} accent="green" />
                <div className="dashboard-insight-footnote">
                  Учтены активные курсы у {formatDashboardNumber(activeCourseLessonProgress.students)} участников.
                </div>
              </> : <p className="dashboard-chart-loading">{dashboardStatsState === 'loaded' ? 'Нет данных о прогрессе активных курсов.' : 'Показатель появится после загрузки данных.'}</p>}
            </article>

            {isAdministrator && <article className="panel dashboard-insight-card">
              <div className="dashboard-panel-heading">
                <div>
                  <p className="eyebrow">РАСПРЕДЕЛЕНИЕ</p>
                  <h2>Назначение кураторов</h2>
                  <p>Участники с закреплённым куратором</p>
                </div>
                <span className="dashboard-panel-icon dashboard-panel-icon--amber"><Icon name="staff" size={18} /></span>
              </div>
              {dashboardStatsState === 'loaded' && registeredStudentCount > 0 ? <>
                <DashboardRing percentage={curatorAssignmentPercentage} title="Назначен куратор"
                  detail={`${formatDashboardNumber(curatorAssignedCount)} из ${formatDashboardNumber(registeredStudentCount)} участников`} accent="amber" />
                <div className="dashboard-insight-legend">
                  <span><i className="dashboard-legend-dot dashboard-legend-dot--amber" /> Назначен <strong>{formatDashboardNumber(curatorAssignedCount)}</strong></span>
                  <span><i className="dashboard-legend-dot dashboard-legend-dot--muted" /> Не назначен <strong>{formatDashboardNumber(Math.max(0, registeredStudentCount - curatorAssignedCount))}</strong></span>
                </div>
              </> : <p className="dashboard-chart-loading">{dashboardStatsState === 'loaded' ? 'Пока нет участников для расчёта.' : 'Показатель появится после загрузки данных.'}</p>}
            </article>}

            <article className="panel dashboard-insight-card">
              <div className="dashboard-panel-heading">
                <div>
                  <p className="eyebrow">ФОРМАТ ОБУЧЕНИЯ</p>
                  <h2>Как проходят курсы</h2>
                  <p>Распределение текущих запусков по формату</p>
                </div>
                <span className="dashboard-panel-icon dashboard-panel-icon--green"><Icon name="layers" size={18} /></span>
              </div>
              {dashboardStatsState === 'loaded' && courseModeTotal > 0 ? <>
                <div className="dashboard-mode-chart">
                  <div className="dashboard-mode-donut"
                    role="img"
                    aria-label={`Самостоятельно: ${selfStudyRuns}, с куратором: ${curatorStudyRuns}`}
                    style={{
                      background: `conic-gradient(#49372D 0% ${selfStudyShare}%, #B5A596 ${selfStudyShare}% 100%)`,
                    }}>
                    <div className="dashboard-mode-donut-center">
                      <strong>{formatDashboardNumber(courseModeTotal)}</strong>
                      <span>запусков</span>
                    </div>
                  </div>
                  <div className="dashboard-insight-legend dashboard-mode-legend">
                    <span><i className="dashboard-legend-dot dashboard-legend-dot--brand" /> Самостоятельно <strong>{formatDashboardNumber(selfStudyRuns)} · {formatDashboardNumber(selfStudyPercentage)}%</strong></span>
                    <span><i className="dashboard-legend-dot dashboard-legend-dot--green" /> С куратором <strong>{formatDashboardNumber(curatorStudyRuns)} · {formatDashboardNumber(curatorStudyPercentage)}%</strong></span>
                  </div>
                </div>
              </> : <p className="dashboard-chart-loading">{dashboardStatsState === 'loaded' ? 'Пока нет текущих запусков курсов.' : 'Распределение появится после загрузки данных.'}</p>}
            </article>
          </section>

          <section className="panel dashboard-course-progress-panel" aria-label="Прогресс по каждому курсу">
            <div className="dashboard-panel-heading">
              <div>
                <p className="eyebrow">УСПЕВАЕМОСТЬ</p>
                <h2>Прогресс по курсам</h2>
                <p>Завершённые уроки в текущих запусках участников</p>
              </div>
              <span className="dashboard-panel-icon dashboard-panel-icon--green"><Icon name="book" size={18} /></span>
            </div>
            {dashboardStatsState === 'loading' && <p className="dashboard-chart-loading" role="status">Загружаем прогресс курсов…</p>}
            {dashboardStatsState === 'loaded' && courseProgressItems.length === 0 && <p className="dashboard-empty-message">Пока нет текущих курсов с зафиксированными уроками.</p>}
            {dashboardStatsState === 'loaded' && courseProgressItems.length > 0 && <div className="dashboard-course-progress-list">
              {courseProgressItems.map((course) => (
                <div className="dashboard-course-progress-item" key={course.course_id}>
                  <div className="dashboard-course-progress-heading">
                    <strong>{course.course_title}</strong>
                    <span>{formatDashboardNumber(course.percentage)}%</span>
                  </div>
                  <div className="dashboard-course-progress-track"
                    role="progressbar"
                    aria-label={`Прогресс курса ${course.course_title}`}
                    aria-valuemin={0}
                    aria-valuemax={100}
                    aria-valuenow={course.percentage}>
                    <span style={{ width: `${Math.max(0, Math.min(100, course.percentage))}%` }} />
                  </div>
                  <div className="dashboard-course-progress-meta">
                    <span>{formatDashboardNumber(course.completed_lessons)} из {formatDashboardNumber(course.total_lessons)} уроков завершено</span>
                    <span>{formatDashboardNumber(course.participants)} участников</span>
                  </div>
                </div>
              ))}
            </div>}
          </section>

          {isAdministrator && <section className="panel dashboard-curator-performance-panel" aria-label="Операционные показатели кураторов">
            <div className="dashboard-panel-heading">
              <div>
                <p className="eyebrow">РАБОТА КУРАТОРОВ</p>
                <h2>Нагрузка и скорость проверок</h2>
                <p>Количество решений и медианное время проверки за последние {curatorPerformancePeriodDays} дней</p>
              </div>
              <span className="dashboard-panel-icon dashboard-panel-icon--amber"><Icon name="staff" size={18} /></span>
            </div>
            <div className="dashboard-curator-period-switch" role="group" aria-label="Период статистики кураторов">
              {curatorPerformancePeriodOptions.map((periodDays) => (
                <button
                  key={periodDays}
                  className={'dashboard-curator-period-button' + (curatorPerformancePeriodDays === periodDays ? ' dashboard-curator-period-button--active' : '')}
                  type="button"
                  aria-pressed={curatorPerformancePeriodDays === periodDays}
                  onClick={() => setCuratorPerformancePeriodDays(periodDays)}
                >
                  {periodDays} дней
                </button>
              ))}
            </div>
            {dashboardStatsState === 'loading' && <p className="dashboard-chart-loading" role="status">Загружаем показатели кураторов…</p>}
            {dashboardStatsState === 'loaded' && curatorPerformance.length === 0 && <p className="dashboard-empty-message">Нет действующих кураторов для отображения.</p>}
            {dashboardStatsState === 'loaded' && curatorPerformance.length > 0 && <div className="dashboard-curator-performance-list">
              {curatorPerformance.map((curator) => (
                <article className="dashboard-curator-performance-item" key={curator.curator_staff_id}>
                  <div className="dashboard-curator-performance-heading">
                    <strong>{curator.display_name}</strong>
                    <span>{formatDashboardNumber(curator.active_students)} активных учеников</span>
                  </div>
                  <div className="dashboard-curator-performance-metrics">
                    <div><strong>{formatDashboardNumber(curator.reviews_count)}</strong><span>Проверено ответов</span></div>
                    <div><strong>{formatDashboardNumber(curator.approved_reviews)}</strong><span>Одобрено</span></div>
                    <div><strong>{formatDashboardNumber(curator.revision_requests)}</strong><span>На доработку</span></div>
                    <div><strong>{curator.median_review_hours === undefined
                      ? '—'
                      : `${new Intl.NumberFormat('ru-RU', { maximumFractionDigits: 1 }).format(curator.median_review_hours)} ч`}</strong><span>Медиана до проверки</span></div>
                  </div>
                </article>
              ))}
            </div>}
          </section>}

          <section className="dashboard-shortcuts" aria-label="Быстрые переходы">
            <button className="dashboard-shortcut" type="button" onClick={() => navigate('students')}>
              <span className="dashboard-shortcut-icon dashboard-shortcut-icon--brand"><Icon name="users" size={18} /></span>
              <span><strong>Участники</strong><small>Профили и прогресс обучения</small></span>
              <Icon name="chevron" size={16} />
            </button>
            {isAdministrator && <button className="dashboard-shortcut" type="button" onClick={() => navigate('staff')}>
              <span className="dashboard-shortcut-icon dashboard-shortcut-icon--green"><Icon name="staff" size={18} /></span>
              <span><strong>Сотрудники</strong><small>Кураторы и администраторы</small></span>
              <Icon name="chevron" size={16} />
            </button>}
            <button className="dashboard-shortcut" type="button" onClick={() => navigate('courses')}>
              <span className="dashboard-shortcut-icon dashboard-shortcut-icon--amber"><Icon name="book" size={18} /></span>
              <span><strong>Курсы</strong><small>Учебные материалы платформы</small></span>
              <Icon name="chevron" size={16} />
            </button>
          </section>
        </>}
        {activePage === 'courses' && isAdministrator && <section className="section-page section-page--courses"><div className="welcome-row"><div><p className="eyebrow">УПРАВЛЕНИЕ КОНТЕНТОМ</p><h1>Курсы</h1><p className="page-subtitle">Все курсы, сохранённые в базе данных.</p></div><button className="primary-button" onClick={() => navigate('docx-import')}><Icon name="book" size={16} /> Управление курсами</button></div><div className="panel table-panel"><div className="panel-heading"><div><h2>Все курсы</h2><p>{courses.length} записей в базе</p></div><button className="icon-button" aria-label="Обновить список" onClick={() => setCoursesRevision((revision) => revision + 1)}><Icon name="refresh" /></button></div>{coursesState === 'loading' && <p className="catalog-message" role="status">Загружаем курсы…</p>}{coursesState === 'loaded' && <div className="table-scroll"><table><thead><tr><th>Название</th><th>Статус</th><th>Количество уроков</th><th /></tr></thead><tbody>{filteredCourses.map((course) => <tr key={course.id}><td><div className="table-course"><div className="course-thumb course-thumb--mint">{course.title.trim().slice(0, 2).toLocaleUpperCase('ru-RU')}</div><div><strong>{course.title}</strong><span>{course.category_title}{course.description ? ' · ' + course.description : ''}</span></div></div></td><td><span className={'course-state course-state--' + course.status}>{course.status === 'published' ? 'Опубликован' : course.status === 'draft' ? 'Черновик' : 'Архив'}</span></td><td>{course.lesson_count}</td><td><button className="row-action" aria-label={'Посмотреть уроки курса ' + course.title} disabled={course.status !== 'published'} onClick={() => { setSelectedCourseID(course.id); navigate('lessons') }}><Icon name="chevron" size={17} /></button></td></tr>)}{filteredCourses.length === 0 && <tr><td colSpan={4} className="empty-state">{searchTerm.trim() ? 'По запросу ничего не найдено.' : 'В базе пока нет курсов.'}</td></tr>}</tbody></table></div>}</div></section>}
        {activePage === 'courses' && !isAdministrator && <section className="section-page section-page--courses">
          <div className="welcome-row"><div><p className="eyebrow">УЧЕБНЫЕ МАТЕРИАЛЫ</p><h1>Курсы</h1><p className="page-subtitle">Нажмите на курс, чтобы посмотреть уроки внутри него.</p></div></div>
          <div className="panel table-panel">
            <div className="panel-heading"><div><h2>Список курсов</h2><p>{courses.length} курсов в библиотеке</p></div><button className="icon-button" aria-label="Обновить список" onClick={() => setCoursesRevision((revision) => revision + 1)}><Icon name="refresh" /></button></div>
            {coursesState === 'loading' && <p className="catalog-message" role="status">Загружаем курсы…</p>}
            {coursesState === 'loaded' && <div className="table-scroll"><table><thead><tr><th>Название курса</th><th>Количество уроков</th><th /></tr></thead><tbody>
              {filteredCourses.map((course) => <tr key={course.id}>
                <td><button className="course-title-toggle" type="button" aria-expanded={expandedCourseID === course.id} onClick={() => toggleCuratorCourse(course.id)}>{course.title}</button></td>
                <td>{course.lesson_count}</td>
                <td><button className="row-action" type="button" aria-label={(expandedCourseID === course.id ? 'Скрыть уроки курса ' : 'Посмотреть уроки курса ') + course.title} aria-expanded={expandedCourseID === course.id} onClick={() => toggleCuratorCourse(course.id)}><Icon name="chevron" size={17} /></button></td>
              </tr>)}
              {filteredCourses.length === 0 && <tr><td colSpan={3} className="empty-state">{searchTerm.trim() ? 'По запросу ничего не найдено.' : 'Опубликованных курсов пока нет.'}</td></tr>}
            </tbody></table></div>}
          </div>
          {expandedCourse && <div className="panel table-panel">
            <div className="panel-heading"><div><h2>{expandedCourse.title}</h2><p>{expandedCourse.lesson_count} уроков в курсе</p></div><button className="icon-button" type="button" aria-label="Свернуть курс" onClick={() => toggleCuratorCourse(expandedCourse.id)}><Icon name="x" /></button></div>
            {curatorLessonsState === 'loading' && <p className="catalog-message" role="status">Загружаем уроки курса…</p>}
            {curatorLessonsState === 'error' && <div className="catalog-error" role="alert"><span>{curatorLessonsError}</span><button className="secondary-button" type="button" onClick={() => setCuratorLessonsRevision((revision) => revision + 1)}>Повторить</button></div>}
            {curatorLessonsState === 'loaded' && curatorLessons.length === 0 && <p className="catalog-message">В этом курсе пока нет уроков.</p>}
            {curatorLessonsState === 'loaded' && curatorLessons.length > 0 && <div className="lesson-list">
              {curatorLessons.map((lesson) => <div className="lesson-row" key={lesson.id}>
                <div className="lesson-icon"><Icon name="book" /></div>
                <div className="lesson-copy"><strong>{lesson.position}. {lesson.title}</strong><span>{lesson.description || 'Урок курса'}</span></div>
                <span className="lesson-duration"><Icon name="layers" size={14} />{lesson.question_count} вопр.</span>
                <span className={lesson.version_status === 'published' ? 'status-pill' : 'status-pill status-pill--draft'}><i />{lesson.version_status === 'published' ? 'Опубликован' : lesson.version_status === 'draft' ? 'Черновик' : 'Архив'}</span>
              </div>)}
            </div>}
          </div>}
        </section>}

        {activePage === 'lessons' && isAdministrator && <section className="section-page section-page--lessons"><div className="welcome-row"><div><p className="eyebrow">УЧЕБНЫЕ МАТЕРИАЛЫ</p><h1>Уроки</h1><p className="page-subtitle">Опубликованные уроки выбранного курса.</p></div><span className="soft-pill">{lessonsState === 'loaded' ? lessons.length : '—'} уроков</span></div><div className="panel table-panel"><div className="panel-heading"><div><h2>Библиотека уроков</h2><p>Выберите опубликованный курс из базы данных.</p></div><label className="course-select-label"><span>Курс</span><select value={selectedCourseID ?? ''} onChange={(event) => setSelectedCourseID(event.target.value ? Number(event.target.value) : null)} disabled={publishedCourses.length === 0}><option value="">Выберите курс</option>{publishedCourses.map((course) => <option key={course.id} value={course.id}>{course.title}</option>)}</select></label></div>{publishedCourses.length === 0 && coursesState === 'loaded' && <p className="catalog-message">Пока нет опубликованных курсов. Черновые уроки можно импортировать в разделе «Импорт DOCX».</p>}{lessonsState === 'loading' && <p className="catalog-message" role="status">Загружаем уроки…</p>}{lessonsState === 'error' && <div className="catalog-error" role="alert"><span>{lessonsError}</span><button className="secondary-button" onClick={() => setCoursesRevision((revision) => revision + 1)}>Обновить данные</button></div>}{lessonsState === 'loaded' && selectedCourseID !== null && <div className="lesson-list">{filteredLessons.map((lesson) => <div className="lesson-row" key={lesson.id}><div className="lesson-icon"><Icon name="book" /></div><div className="lesson-copy"><strong>{lesson.title}</strong><span>{lesson.description || 'Опубликованный урок'}</span></div><span className="lesson-duration"><Icon name="layers" size={14} />{lesson.question_count} вопр.</span><span className="status-pill"><i />Опубликован</span></div>)}{filteredLessons.length === 0 && <p className="catalog-message">{searchTerm.trim() ? 'По запросу ничего не найдено.' : 'В выбранном курсе пока нет опубликованных уроков.'}</p>}</div>}</div></section>}

        {activePage === 'docx-import' && isAdministrator && <DocxImportPage staff={staff} onSessionExpired={onSessionExpired} />}
        {activePage === 'students' && <StudentsPage staff={staff} onSessionExpired={onSessionExpired}
          onOpenConversation={(conversationID, draft) => {
            setConversationDraft(draft)
            navigate('dialogs', conversationID)
          }} />}
        {activePage === 'dialogs' && (staff.roles.includes('curator') || staff.roles.includes('administrator')) && <ConversationsPage staff={staff}
          initialConversationID={initialConversationID} initialDraft={conversationDraft}
          onInitialDraftConsumed={() => setConversationDraft('')}
          onSessionExpired={onSessionExpired} onSelectConversation={(id) => navigate('dialogs', id)} />}
        {activePage === 'telegram' && (staff.roles.includes('curator') || staff.roles.includes('administrator')) && <TelegramSettingsPage staff={staff} onSessionExpired={onSessionExpired} />}
        {activePage === 'security' && <StaffSecurityPage staff={staff} onSessionExpired={onSessionExpired} />}
        {activePage === 'staff' && staff.roles.includes('administrator') && <StaffManagementPage staff={staff} onSessionExpired={onSessionExpired} />}

        <footer className="page-footer"><span>© 2026 Слово · Обучающая платформа</span><span>Вход выполнен: {staff.email}</span></footer>
      </div>
    </main>
    <nav className="mobile-nav" aria-label="Быстрая навигация">
      {navigation.filter((item) => item.id === 'overview' || item.id === 'courses' || item.id === 'students').map((item) => (
        <button key={item.id} className={'mobile-nav-item' + (activePage === item.id ? ' mobile-nav-item--active' : '')}
          aria-current={activePage === item.id ? 'page' : undefined} onClick={() => navigate(item.id)}>
          <Icon name={item.icon} size={19} /><span>{item.label}</span>
        </button>
      ))}
      <button className={'mobile-nav-item' + ((['overview', 'courses', 'students'] as Page[]).includes(activePage) ? '' : ' mobile-nav-item--active')}
        type="button" aria-label="Открыть все разделы" aria-expanded={sidebarOpen} onClick={() => setSidebarOpen(true)}>
        <Icon name="menu" size={19} /><span>Ещё</span>
      </button>
    </nav>
  </div>
}

export default App
