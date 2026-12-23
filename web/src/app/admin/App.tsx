import { useEffect, useState } from 'react'
import { listCourseLessons, listCuratorBrowseCourseLessons, listCuratorBrowseCourses, listStaffCourses, type Course, type Lesson, type StaffLesson } from '@/entities/course'
import { getDashboardStatistics, type DashboardStatistics } from '@/entities/learning'
import CourseManagementPage from '@/pages/course-management'
import { DashboardPage, type RegistrationPeriod, type CuratorPerformancePeriodDays } from '@/pages/dashboard'
import { CoursesPage } from '@/pages/courses'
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

  const isAdministrator = staff?.roles.includes('administrator') ?? false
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

        {activePage === 'overview' && <DashboardPage
          stats={dashboardStats}
          statsState={dashboardStatsState}
          statsError={dashboardStatsError}
          isAdministrator={isAdministrator}
          registrationPeriod={registrationPeriod}
          curatorPerformancePeriodDays={curatorPerformancePeriodDays}
          onRefresh={() => setDashboardStatsRevision((revision) => revision + 1)}
          onNavigateStudents={() => navigate('students')}
          onNavigateStaff={() => navigate('staff')}
          onNavigateCourses={() => navigate('courses')}
          onRegistrationPeriodChange={setRegistrationPeriod}
          onCuratorPerformancePeriodChange={setCuratorPerformancePeriodDays}
        />}
        {(activePage === 'courses' || activePage === 'lessons') && <CoursesPage
          page={activePage}
          isAdministrator={isAdministrator}
          courses={courses}
          coursesState={coursesState}
          searchTerm={searchTerm}
          selectedCourseID={selectedCourseID}
          onSelectedCourseChange={setSelectedCourseID}
          onRefreshCourses={() => setCoursesRevision((revision) => revision + 1)}
          onOpenCourseManagement={() => navigate('docx-import')}
          onOpenLessonLibrary={(courseID) => { setSelectedCourseID(courseID); navigate('lessons') }}
          expandedCourseID={expandedCourseID}
          onToggleCuratorCourse={toggleCuratorCourse}
          curatorLessons={curatorLessons}
          curatorLessonsState={curatorLessonsState}
          curatorLessonsError={curatorLessonsError}
          onRetryCuratorLessons={() => setCuratorLessonsRevision((revision) => revision + 1)}
          lessons={lessons}
          lessonsState={lessonsState}
          lessonsError={lessonsError}
        />}

        {activePage === 'docx-import' && isAdministrator && <CourseManagementPage staff={staff} onSessionExpired={onSessionExpired} />}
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
