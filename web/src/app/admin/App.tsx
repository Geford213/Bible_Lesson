import { useEffect, useMemo, useState } from 'react'
import {
  getDashboardStatistics, listCourseLessons, listCuratorBrowseCourseLessons, listCuratorBrowseCourses, listStaffCourses,
  type Course, type DashboardStatistics, type Lesson, type StaffLesson,
} from '@/api'
import DocxImportPage from '@/DocxImportPage'
import StudentsPage from '@/StudentsPage'
import StaffManagementPage from '@/StaffManagementPage'
import ConversationsPage from '@/ConversationsPage'
import TelegramSettingsPage from '@/TelegramSettingsPage'
import StaffSecurityPage from '@/StaffSecurityPage'
import { LoginPage, PasswordChangePage } from '@/pages/access'
import { useStaffAccess } from '@/features/staff-access'
import { StaffLayout } from '@/widgets/staff-layout'
import { Icon } from '@/shared/ui/icon'
import { adminPageTitles, getInitialAdminLocation, getVisibleAdminNavigation, syncAdminLocation, type AdminPage } from './navigation'
import '@/catalog.css'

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

function AdminApp() {
  const {
    authState, staff, authError, email, password, loginBusy, mfaChallenge, mfaCode, mfaRecoveryCodes,
    logoutBusy, logoutError, onSessionExpired, handleLogin, cancelMFA, completeMFAEnrollment,
    handleLogout: logout, completePasswordChange, setEmail, setPassword, setMfaCode,
  } = useStaffAccess()
  const [activePage, setActivePage] = useState<AdminPage>(() => getInitialAdminLocation().page)
  const [initialConversationID, setInitialConversationID] = useState<number | null>(() => getInitialAdminLocation().conversationID)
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
      if (message.includes('Сессия завершена')) onSessionExpired(message)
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

  async function handleLogout() {
    if (await logout()) {
      setCourses([])
      setLessons([])
      setActivePage('overview')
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

  const navigate = (page: AdminPage, conversationID?: number | null) => {
    const locationUpdate = syncAdminLocation(page, conversationID)
    if (locationUpdate.initialConversationID !== undefined) setInitialConversationID(locationUpdate.initialConversationID)
    if (locationUpdate.clearConversationDraft) setConversationDraft('')
    setActivePage(page)
    setSidebarOpen(false)
    setSearchTerm('')
  }

  if (authState === 'checking') {
    return <main className="auth-shell"><div className="auth-loading" role="status">Проверяем сессию…</div></main>
  }
  if (authState === 'signed-in' && staff?.must_change_password) {
    return <PasswordChangePage staff={staff} onComplete={completePasswordChange} />
  }
  if (authState === 'signed-out' || !staff) {
    return <LoginPage error={authError} email={email} password={password} busy={loginBusy}
      onEmailChange={setEmail} onPasswordChange={setPassword} onSubmit={handleLogin}
      mfaChallenge={mfaChallenge} mfaCode={mfaCode} recoveryCodes={mfaRecoveryCodes}
      onMfaCodeChange={setMfaCode} onCancelMFA={cancelMFA} onContinue={completeMFAEnrollment} />
  }

  return <StaffLayout
    staff={staff}
    activePage={activePage}
    pageTitles={adminPageTitles}
    navigation={getVisibleAdminNavigation(staff.roles)}
    isAdministrator={isAdministrator}
    sidebarOpen={sidebarOpen}
    searchTerm={searchTerm}
    logoutBusy={logoutBusy}
    onCloseSidebar={() => setSidebarOpen(false)}
    onOpenSidebar={() => setSidebarOpen(true)}
    onNavigate={(page) => navigate(page as AdminPage)}
    onSearchTermChange={setSearchTerm}
    onLogout={() => { void handleLogout() }}
  >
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
              {filteredCourses.length === 0 && <tr><td colSpan={3} className="empty-state">{searchTerm.trim() ? 'По запросу ничего не найдено.' : 'Курсов пока нет.'}</td></tr>}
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
  </StaffLayout>
}

export default AdminApp
