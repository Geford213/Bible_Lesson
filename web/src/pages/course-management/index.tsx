import { useEffect, useMemo, useRef, useState, type FormEvent } from 'react'
import { createStaffCourseCategory, createStaffDraftCourse, publishStaffCourse } from '@/features/course-authoring'
import { importDOCXToDraft } from '@/features/docx-import'
import { listStaffCourseCategories, listStaffCourses, listStaffLessonsForCourse, type Course, type CourseCategory, type StaffLesson } from '@/entities/course'
import type { StaffIdentity } from '@/entities/staff'
import '@/docx-import.css'

type RequestState = 'idle' | 'loading' | 'loaded' | 'error'
const maxDOCXBytes = 8 * 1024 * 1024
const errorText = (error: unknown, fallback: string) => error instanceof Error ? error.message : fallback

export default function CourseManagementPage({ staff, onSessionExpired }: { staff: StaffIdentity; onSessionExpired: () => void }) {
  const [categories, setCategories] = useState<CourseCategory[]>([])
  const [courses, setCourses] = useState<Course[]>([])
  const [selectedCategoryID, setSelectedCategoryID] = useState<number | null>(null)
  const [selectedCourseID, setSelectedCourseID] = useState<number | null>(null)
  const [catalogState, setCatalogState] = useState<RequestState>('idle')
  const [catalogError, setCatalogError] = useState('')
  const [catalogRevision, setCatalogRevision] = useState(0)

  const [newCategoryTitle, setNewCategoryTitle] = useState('')
  const [creatingCategory, setCreatingCategory] = useState(false)
  const [categoryMessage, setCategoryMessage] = useState('')
  const [newCourseTitle, setNewCourseTitle] = useState('')
  const [creatingCourse, setCreatingCourse] = useState(false)
  const [courseMessage, setCourseMessage] = useState('')

  const [lessons, setLessons] = useState<StaffLesson[]>([])
  const [lessonsState, setLessonsState] = useState<RequestState>('idle')
  const [lessonsError, setLessonsError] = useState('')
  const [lessonsRevision, setLessonsRevision] = useState(0)
  const [files, setFiles] = useState<File[]>([])
  const [importBusy, setImportBusy] = useState(false)
  const [importMessage, setImportMessage] = useState('')
  const [importError, setImportError] = useState('')
  const [publishingCourse, setPublishingCourse] = useState(false)
  const [publishMessage, setPublishMessage] = useState('')
  const [publishError, setPublishError] = useState('')
  const fileInput = useRef<HTMLInputElement>(null)

  const categoryCourses = useMemo(
    () => courses.filter((course) => course.category_id === selectedCategoryID),
    [courses, selectedCategoryID],
  )
  const selectedCourse = courses.find((course) => course.id === selectedCourseID) ?? null
  const draftLessonCount = lessons.filter((lesson) => lesson.version_status === 'draft').length
  const publishedLessonCount = lessons.filter((lesson) => lesson.version_status === 'published').length
  const canAddLessons = Boolean(selectedCourse && selectedCourse.status !== 'archived')

  const refreshCatalog = () => setCatalogRevision((revision) => revision + 1)

  useEffect(() => {
    if (!staff) return
    const controller = new AbortController()
    setCatalogState('loading')
    setCatalogError('')
    void Promise.all([
      listStaffCourseCategories(controller.signal),
      listStaffCourses(controller.signal),
    ]).then(([nextCategories, nextCourses]) => {
      if (controller.signal.aborted) return
      setCategories(nextCategories)
      setCourses(nextCourses)
      setSelectedCategoryID((current) =>
        current !== null && nextCategories.some((category) => category.id === current)
          ? current
          : nextCategories[0]?.id ?? null,
      )
      setCatalogState('loaded')
    }).catch((error: unknown) => {
      if (controller.signal.aborted) return
      const message = errorText(error, 'Не удалось загрузить категории и курсы.')
      setCatalogError(message)
      setCatalogState('error')
      if (message.includes('Сессия завершена')) onSessionExpired()
    })
    return () => controller.abort()
  }, [staff, catalogRevision, onSessionExpired])

  useEffect(() => {
    if (catalogState !== 'loaded' || selectedCourseID === null) {
      setLessons([])
      setLessonsState('idle')
      setLessonsError('')
      return
    }
    const controller = new AbortController()
    setLessonsState('loading')
    setLessonsError('')
    void listStaffLessonsForCourse(selectedCourseID, controller.signal).then((items) => {
      if (controller.signal.aborted) return
      setLessons(items)
      setLessonsState('loaded')
    }).catch((error: unknown) => {
      if (controller.signal.aborted) return
      const message = errorText(error, 'Не удалось загрузить уроки курса.')
      setLessonsError(message)
      setLessonsState('error')
      if (message.includes('Сессия завершена')) onSessionExpired()
    })
    return () => controller.abort()
  }, [catalogState, selectedCourseID, lessonsRevision, onSessionExpired])

  async function handleCreateCategory(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const title = newCategoryTitle.trim()
    if (!title || title.length > 120) {
      setCategoryMessage('Название категории должно содержать от 1 до 120 символов.')
      return
    }
    setCreatingCategory(true)
    setCategoryMessage('')
    try {
      const created = await createStaffCourseCategory(title)
      setCategories((current) => [...current, created].sort((a, b) => a.sort_order - b.sort_order))
      setSelectedCategoryID(created.id)
      setSelectedCourseID(null)
      setNewCategoryTitle('')
      setCategoryMessage('Категория создана.')
    } catch (error: unknown) {
      const message = errorText(error, 'Не удалось создать категорию.')
      setCategoryMessage(message)
      if (message.includes('Сессия завершена')) onSessionExpired()
    } finally {
      setCreatingCategory(false)
    }
  }

  async function handleCreateCourse(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (selectedCategoryID === null) {
      setCourseMessage('Сначала выберите или создайте категорию.')
      return
    }
    const title = newCourseTitle.trim()
    if (!title || title.length > 200) {
      setCourseMessage('Название курса должно содержать от 1 до 200 символов.')
      return
    }
    setCreatingCourse(true)
    setCourseMessage('')
    try {
      const created = await createStaffDraftCourse(selectedCategoryID, title)
      setCourses((current) => [created, ...current.filter((course) => course.id !== created.id)])
      setCategories((current) => current.map((category) =>
        category.id === selectedCategoryID ? { ...category, course_count: category.course_count + 1 } : category,
      ))
      setSelectedCourseID(created.id)
      setNewCourseTitle('')
      setCourseMessage('Черновик курса создан и сохранён. Ученики его пока не видят.')
    } catch (error: unknown) {
      const message = errorText(error, 'Не удалось создать черновик курса.')
      setCourseMessage(message)
      if (message.includes('Сессия завершена')) onSessionExpired()
    } finally {
      setCreatingCourse(false)
    }
  }

  function chooseFiles(list: FileList | null) {
    const selected = Array.from(list ?? [])
    const invalid = selected.find((file) =>
      !file.name.toLocaleLowerCase('en-US').endsWith('.docx') ||
      file.size <= 0 || file.size > maxDOCXBytes,
    )
    if (invalid) {
      setFiles([])
      setImportError(
        !invalid.name.toLocaleLowerCase('en-US').endsWith('.docx')
          ? `«${invalid.name}»: выберите файл DOCX.`
          : invalid.size <= 0
            ? `«${invalid.name}»: файл пуст.`
            : `«${invalid.name}»: размер превышает 8 МБ.`,
      )
      return
    }
    setFiles(selected)
    setImportError('')
    setImportMessage('')
    setPublishError('')
    setPublishMessage('')
  }

  async function handleImportBatch() {
    if (!selectedCourse || !canAddLessons || files.length === 0 || importBusy) return
    setImportBusy(true)
    setImportError('')
    setImportMessage('')
    setPublishError('')
    setPublishMessage('')
    const successful: string[] = []
    const failed: string[] = []
    for (const file of files) {
      try {
        await importDOCXToDraft(selectedCourse.id, file)
        successful.push(file.name)
      } catch (error: unknown) {
        failed.push(`${file.name}: ${errorText(error, 'ошибка импорта')}`)
      }
    }
    setFiles([])
    if (fileInput.current) fileInput.current.value = ''
    setImportMessage(
      successful.length
        ? `Сохранено черновиков уроков: ${successful.length}. ${successful.join(', ')}`
        : 'Ни один урок не был импортирован.',
    )
    if (failed.length) setImportError(`Не удалось импортировать (${failed.length}): ${failed.join(' · ')}`)
    setImportBusy(false)
    setLessonsRevision((revision) => revision + 1)
    refreshCatalog()
  }

  async function handlePublishCourse() {
    if (!selectedCourse || (draftLessonCount === 0 && !(selectedCourse.status === 'draft' && publishedLessonCount > 0)) ||
      importBusy || publishingCourse || lessonsState !== 'loaded') return
    setPublishingCourse(true)
    setPublishError('')
    setPublishMessage('')
    try {
      await publishStaffCourse(selectedCourse.id)
      setPublishMessage(
        selectedCourse.status === 'draft'
          ? draftLessonCount > 0
            ? `Курс «${selectedCourse.title}» опубликован вместе с ${draftLessonCount} подготовленными уроками.`
            : `Курс «${selectedCourse.title}» опубликован.`
          : `В опубликованный курс «${selectedCourse.title}» добавлено ${draftLessonCount} новых уроков. Они войдут в следующие прохождения; текущие прохождения сохраняют прежнюю программу и прогресс.`,
      )
      setLessonsRevision((revision) => revision + 1)
      refreshCatalog()
    } catch (error: unknown) {
      const message = errorText(error, 'Не удалось опубликовать курс и подготовленные уроки.')
      setPublishError(message)
      if (message.includes('Сессия завершена')) onSessionExpired()
    } finally {
      setPublishingCourse(false)
    }
  }

  return <section className="section-page docx-import-page">
    <div className="welcome-row">
      <div>
        <p className="eyebrow">УПРАВЛЕНИЕ КОНТЕНТОМ</p>
        <h1>Курсы и уроки</h1>
        <p className="page-subtitle">Сначала создайте категорию, выберите в ней курс и добавляйте уроки. Категории сохраняются сразу, а курсы и новые уроки становятся видны ученикам после публикации.</p>
      </div>
    </div>
    <div className="docx-session-line"><span className="docx-session-dot" /><span>Вход выполнен: <strong>{staff.display_name || staff.email}</strong>. Черновики доступны только сотрудникам.</span></div>

    {catalogError && <div className="docx-message docx-message--error" role="alert"><span>{catalogError}</span><button className="secondary-button" type="button" onClick={refreshCatalog}>Повторить загрузку</button></div>}
    {catalogState === 'loading' && <p className="catalog-message" role="status">Загружаем категории и курсы…</p>}

    <div className="panel docx-panel">
      <div className="docx-panel-heading">
        <div><h2>1. Категория курса</h2><p>Создайте категорию один раз. В ней можно хранить любое количество курсов.</p></div>
        <span className="soft-pill">{categories.length} категорий</span>
      </div>
      <div className="docx-form">
        <label className="docx-field"><span>Выбрать категорию</span>
          <select className="docx-input" value={selectedCategoryID ?? ''} disabled={catalogState !== 'loaded' || importBusy} onChange={(event) => {
            setSelectedCategoryID(event.target.value ? Number(event.target.value) : null)
            setSelectedCourseID(null)
            setCourseMessage('')
          }}>
            <option value="">Выберите категорию</option>
            {categories.map((category) => <option key={category.id} value={category.id}>{category.title} · {category.course_count} курсов</option>)}
          </select>
        </label>
        <form className="docx-form docx-course-form" onSubmit={(event) => void handleCreateCategory(event)}>
          <label className="docx-field"><span>Новая категория</span><input className="docx-input" required maxLength={120} value={newCategoryTitle} disabled={importBusy} onChange={(event) => setNewCategoryTitle(event.target.value)} placeholder="Например, Основы веры" /></label>
          <button className="secondary-button" type="submit" disabled={creatingCategory || importBusy}>{creatingCategory ? 'Создаём…' : 'Создать категорию'}</button>
        </form>
        {categoryMessage && <p className="docx-message docx-message--info" role="status">{categoryMessage}</p>}
      </div>
    </div>

    <div className="panel docx-panel">
      <div className="docx-panel-heading"><div><h2>2. Курс</h2><p>Выберите существующий курс или создайте новый черновик. Slug, ID и другие технические поля система заполнит сама.</p></div>
        {selectedCourse && <span className={'course-state course-state--' + selectedCourse.status}>{selectedCourse.status === 'published' ? 'Опубликован' : selectedCourse.status === 'draft' ? 'Черновик' : 'Архив'}</span>}
      </div>
      <div className="docx-form">
        <label className="docx-field"><span>Курс в выбранной категории</span>
          <select className="docx-input" value={selectedCourseID ?? ''} disabled={catalogState !== 'loaded' || selectedCategoryID === null || importBusy} onChange={(event) => {
            setSelectedCourseID(event.target.value ? Number(event.target.value) : null)
            setCourseMessage('')
            setImportMessage('')
            setPublishMessage('')
          }}>
            <option value="">Выберите курс</option>
            {categoryCourses.map((course) => <option key={course.id} value={course.id}>{course.title} · {course.lesson_count} уроков · {course.status === 'published' ? 'опубликован' : course.status === 'draft' ? 'черновик' : 'архив'}</option>)}
          </select>
        </label>
        <form className="docx-form docx-course-form" onSubmit={(event) => void handleCreateCourse(event)}>
          <label className="docx-field"><span>Название нового курса</span><input className="docx-input" required maxLength={200} value={newCourseTitle} disabled={importBusy} onChange={(event) => setNewCourseTitle(event.target.value)} placeholder="Например, Евангелие от Иоанна" /></label>
          <button className="secondary-button" type="submit" disabled={creatingCourse || selectedCategoryID === null || importBusy}>{creatingCourse ? 'Создаём…' : 'Создать черновик курса'}</button>
        </form>
        {courseMessage && <p className="docx-message docx-message--info" role="status">{courseMessage}</p>}
        {selectedCourse && <div className="docx-message docx-message--info" role="status">
          <strong>{selectedCourse.title}</strong>
          <span>{selectedCourse.category_title} · {selectedCourse.lesson_count} уроков · {selectedCourse.status === 'draft' ? 'Черновик: ученики пока не видят курс.' : selectedCourse.status === 'published' ? 'Опубликован. Новые уроки попадут в новые прохождения; начатые ранее сохраняют свой список уроков и прогресс.' : 'Архивный курс нельзя изменять.'}</span>
        </div>}
      </div>
    </div>

    <div className="panel docx-panel">
      <div className="docx-panel-heading">
        <div><h2>3. Добавить уроки</h2><p>Можно выбрать сразу 20–30 DOCX-файлов. Каждый файл импортируется отдельно и сохраняется как черновик.</p></div>
        <span className="soft-pill">До 8 МБ на файл</span>
      </div>
      <div className="docx-form">
        <label className="docx-field"><span>Файлы уроков DOCX</span>
          <input ref={fileInput} className="docx-input docx-file-input" type="file" multiple accept=".docx,application/vnd.openxmlformats-officedocument.wordprocessingml.document" disabled={!canAddLessons || importBusy} onChange={(event) => chooseFiles(event.target.files)} />
        </label>
        {files.length > 0 && <p className="docx-file-meta"><strong>Выбрано файлов: {files.length}</strong><span>{(files.reduce((sum, file) => sum + file.size, 0) / (1024 * 1024)).toFixed(2)} МБ всего</span></p>}
        {files.length > 0 && <ul className="docx-batch-file-list">{files.map((file) => <li key={file.name}>{file.name}</li>)}</ul>}
        <div className="docx-actions">
          <button className="primary-button" type="button" onClick={() => void handleImportBatch()} disabled={!canAddLessons || files.length === 0 || importBusy}>
            {importBusy ? 'Импортируем по очереди…' : `Сохранить ${files.length || ''} уроков как черновики`}
          </button>
        </div>
        {!selectedCourse && <p className="docx-footnote">Сначала выберите курс.</p>}
        {selectedCourse?.status === 'archived' && <p className="docx-footnote">Архивный курс нельзя расширять.</p>}
        {selectedCourse?.status === 'published' && <p className="docx-footnote">Опубликованный курс останется доступен ученикам. После публикации новые уроки войдут в следующие прохождения курса. Уже начатые прохождения сохраняют свой список уроков и прогресс.</p>}
        <p className="docx-footnote">Импорт проверяет структуру и вопросы на сервере. Ошибка одного файла не отменяет успешно сохранённые остальные уроки.</p>
      </div>
      {importError && <p className="docx-message docx-message--error" role="alert">{importError}</p>}
      {importMessage && <p className="docx-message docx-message--success" role="status">{importMessage}</p>}
    </div>

    {selectedCourse && <div className="panel docx-panel">
      <div className="docx-panel-heading">
        <div><h2>4. Уроки выбранного курса</h2><p>Черновики не видны ученикам. Публикация курса выпускает сразу все подготовленные черновые уроки.</p></div>
        <span className="soft-pill">{lessonsState === 'loaded' ? lessons.length : '—'} уроков</span>
      </div>
      {lessonsState === 'loading' && <p className="catalog-message" role="status">Загружаем уроки курса…</p>}
      {lessonsState === 'error' && <div className="catalog-error" role="alert"><span>{lessonsError}</span><button className="secondary-button" type="button" onClick={() => setLessonsRevision((revision) => revision + 1)}>Повторить</button></div>}
      {lessonsState === 'loaded' && lessons.length === 0 && <p className="catalog-message">В этом курсе пока нет уроков.</p>}
      {lessonsState === 'loaded' && lessons.length > 0 && <div className="publish-lesson-list">
        {lessons.map((lesson) => <div className="publish-lesson-row" key={lesson.lesson_version_id}>
          <div className="publish-lesson-copy"><strong>{lesson.position}. {lesson.title}</strong><span>Версия {lesson.version_number} · {lesson.question_count} вопросов</span></div>
          <span className={'course-state course-state--' + lesson.version_status}>{lesson.version_status === 'published' ? 'Опубликован' : lesson.version_status === 'draft' ? 'Черновик' : 'Архив'}</span>
        </div>)}
      </div>}
      {draftLessonCount > 0 && <div className="publish-course-footer">
        <p className="docx-footnote">{draftLessonCount} черновых уроков готовы к публикации. Уже опубликованные уроки останутся без изменений.</p>
        <button className="primary-button" type="button" disabled={importBusy || publishingCourse || lessonsState !== 'loaded'} onClick={() => void handlePublishCourse()}>
          {publishingCourse ? 'Публикуем…' : selectedCourse.status === 'draft' ? 'Опубликовать курс и все черновики' : 'Опубликовать новые уроки'}
        </button>
      </div>}
      {selectedCourse.status === 'published' && draftLessonCount === 0 && lessonsState === 'loaded' && <p className="docx-footnote">Курс опубликован. Когда добавите новые уроки, здесь появится кнопка их публикации.</p>}
      {selectedCourse.status === 'draft' && draftLessonCount === 0 && publishedLessonCount > 0 && <div className="publish-course-footer">
        <p className="docx-footnote">В курсе уже есть опубликованные уроки. Теперь можно сделать доступным сам курс.</p>
        <button className="primary-button" type="button" disabled={importBusy || publishingCourse || lessonsState !== 'loaded'} onClick={() => void handlePublishCourse()}>
          {publishingCourse ? 'Публикуем…' : 'Опубликовать курс'}
        </button>
      </div>}
      {publishError && <p className="docx-message docx-message--error" role="alert">{publishError}</p>}
      {publishMessage && <p className="docx-message docx-message--success" role="status">{publishMessage}</p>}
    </div>}
  </section>
}
