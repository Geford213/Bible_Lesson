import type { Course, Lesson, StaffLesson } from '@/entities/course'
import { Icon } from '@/shared/ui/icon'

export type CourseCatalogPage = 'courses' | 'lessons'
type CoursesPageProps = {
  page: CourseCatalogPage
  isAdministrator: boolean
  courses: Course[]
  coursesState: 'loading' | 'loaded' | 'error'
  searchTerm: string
  selectedCourseID: number | null
  onSelectedCourseChange: (id: number | null) => void
  onRefreshCourses: () => void
  onOpenCourseManagement: () => void
  onOpenLessonLibrary: (courseID: number) => void
  expandedCourseID: number | null
  onToggleCuratorCourse: (courseID: number) => void
  curatorLessons: StaffLesson[]
  curatorLessonsState: 'idle' | 'loading' | 'loaded' | 'error'
  curatorLessonsError: string
  onRetryCuratorLessons: () => void
  lessons: Lesson[]
  lessonsState: 'idle' | 'loading' | 'loaded' | 'error'
  lessonsError: string
}

export function CoursesPage({ page, isAdministrator, courses, coursesState, searchTerm, selectedCourseID, onSelectedCourseChange, onRefreshCourses, onOpenCourseManagement, onOpenLessonLibrary, expandedCourseID, onToggleCuratorCourse, curatorLessons, curatorLessonsState, curatorLessonsError, onRetryCuratorLessons, lessons, lessonsState, lessonsError }: CoursesPageProps) {
  const query = searchTerm.trim().toLocaleLowerCase('ru-RU')
  const filteredCourses = query ? courses.filter((course) => (course.title + ' ' + course.category_title + ' ' + (course.description ?? '')).toLocaleLowerCase('ru-RU').includes(query)) : courses
  const filteredLessons = query ? lessons.filter((lesson) => (lesson.title + ' ' + (lesson.description ?? '')).toLocaleLowerCase('ru-RU').includes(query)) : lessons
  const publishedCourses = courses.filter((course) => course.status === 'published')
  const expandedCourse = courses.find((course) => course.id === expandedCourseID) ?? null
  return <>
{page === 'courses' && isAdministrator && <section className="section-page section-page--courses"><div className="welcome-row"><div><p className="eyebrow">УПРАВЛЕНИЕ КОНТЕНТОМ</p><h1>Курсы</h1><p className="page-subtitle">Все курсы, сохранённые в базе данных.</p></div><button className="primary-button" onClick={() => onOpenCourseManagement()}><Icon name="book" size={16} /> Управление курсами</button></div><div className="panel table-panel"><div className="panel-heading"><div><h2>Все курсы</h2><p>{courses.length} записей в базе</p></div><button className="icon-button" aria-label="Обновить список" onClick={() => onRefreshCourses()}><Icon name="refresh" /></button></div>{coursesState === 'loading' && <p className="catalog-message" role="status">Загружаем курсы…</p>}{coursesState === 'loaded' && <div className="table-scroll"><table><thead><tr><th>Название</th><th>Статус</th><th>Количество уроков</th><th /></tr></thead><tbody>{filteredCourses.map((course) => <tr key={course.id}><td><div className="table-course"><div className="course-thumb course-thumb--mint">{course.title.trim().slice(0, 2).toLocaleUpperCase('ru-RU')}</div><div><strong>{course.title}</strong><span>{course.category_title}{course.description ? ' · ' + course.description : ''}</span></div></div></td><td><span className={'course-state course-state--' + course.status}>{course.status === 'published' ? 'Опубликован' : course.status === 'draft' ? 'Черновик' : 'Архив'}</span></td><td>{course.lesson_count}</td><td><button className="row-action" aria-label={'Посмотреть уроки курса ' + course.title} disabled={course.status !== 'published'} onClick={() => { onOpenLessonLibrary(course.id) }}><Icon name="chevron" size={17} /></button></td></tr>)}{filteredCourses.length === 0 && <tr><td colSpan={4} className="empty-state">{searchTerm.trim() ? 'По запросу ничего не найдено.' : 'В базе пока нет курсов.'}</td></tr>}</tbody></table></div>}</div></section>}

{page === 'courses' && !isAdministrator && <section className="section-page section-page--courses">
          <div className="welcome-row"><div><p className="eyebrow">УЧЕБНЫЕ МАТЕРИАЛЫ</p><h1>Курсы</h1><p className="page-subtitle">Нажмите на курс, чтобы посмотреть уроки внутри него.</p></div></div>
          <div className="panel table-panel">
            <div className="panel-heading"><div><h2>Список курсов</h2><p>{courses.length} курсов в библиотеке</p></div><button className="icon-button" aria-label="Обновить список" onClick={() => onRefreshCourses()}><Icon name="refresh" /></button></div>
            {coursesState === 'loading' && <p className="catalog-message" role="status">Загружаем курсы…</p>}
            {coursesState === 'loaded' && <div className="table-scroll"><table><thead><tr><th>Название курса</th><th>Количество уроков</th><th /></tr></thead><tbody>
              {filteredCourses.map((course) => <tr key={course.id}>
                <td><button className="course-title-toggle" type="button" aria-expanded={expandedCourseID === course.id} onClick={() => onToggleCuratorCourse(course.id)}>{course.title}</button></td>
                <td>{course.lesson_count}</td>
                <td><button className="row-action" type="button" aria-label={(expandedCourseID === course.id ? 'Скрыть уроки курса ' : 'Посмотреть уроки курса ') + course.title} aria-expanded={expandedCourseID === course.id} onClick={() => onToggleCuratorCourse(course.id)}><Icon name="chevron" size={17} /></button></td>
              </tr>)}
              {filteredCourses.length === 0 && <tr><td colSpan={3} className="empty-state">{searchTerm.trim() ? 'По запросу ничего не найдено.' : 'Курсов пока нет.'}</td></tr>}
            </tbody></table></div>}
          </div>
          {expandedCourse && <div className="panel table-panel">
            <div className="panel-heading"><div><h2>{expandedCourse.title}</h2><p>{expandedCourse.lesson_count} уроков в курсе</p></div><button className="icon-button" type="button" aria-label="Свернуть курс" onClick={() => onToggleCuratorCourse(expandedCourse.id)}><Icon name="x" /></button></div>
            {curatorLessonsState === 'loading' && <p className="catalog-message" role="status">Загружаем уроки курса…</p>}
            {curatorLessonsState === 'error' && <div className="catalog-error" role="alert"><span>{curatorLessonsError}</span><button className="secondary-button" type="button" onClick={() => onRetryCuratorLessons()}>Повторить</button></div>}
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

{page === 'lessons' && isAdministrator && <section className="section-page section-page--lessons"><div className="welcome-row"><div><p className="eyebrow">УЧЕБНЫЕ МАТЕРИАЛЫ</p><h1>Уроки</h1><p className="page-subtitle">Опубликованные уроки выбранного курса.</p></div><span className="soft-pill">{lessonsState === 'loaded' ? lessons.length : '—'} уроков</span></div><div className="panel table-panel"><div className="panel-heading"><div><h2>Библиотека уроков</h2><p>Выберите опубликованный курс из базы данных.</p></div><label className="course-select-label"><span>Курс</span><select value={selectedCourseID ?? ''} onChange={(event) => onSelectedCourseChange(event.target.value ? Number(event.target.value) : null)} disabled={publishedCourses.length === 0}><option value="">Выберите курс</option>{publishedCourses.map((course) => <option key={course.id} value={course.id}>{course.title}</option>)}</select></label></div>{publishedCourses.length === 0 && coursesState === 'loaded' && <p className="catalog-message">Пока нет опубликованных курсов. Черновые уроки можно импортировать в разделе «Импорт DOCX».</p>}{lessonsState === 'loading' && <p className="catalog-message" role="status">Загружаем уроки…</p>}{lessonsState === 'error' && <div className="catalog-error" role="alert"><span>{lessonsError}</span><button className="secondary-button" onClick={() => onRefreshCourses()}>Обновить данные</button></div>}{lessonsState === 'loaded' && selectedCourseID !== null && <div className="lesson-list">{filteredLessons.map((lesson) => <div className="lesson-row" key={lesson.id}><div className="lesson-icon"><Icon name="book" /></div><div className="lesson-copy"><strong>{lesson.title}</strong><span>{lesson.description || 'Опубликованный урок'}</span></div><span className="lesson-duration"><Icon name="layers" size={14} />{lesson.question_count} вопр.</span><span className="status-pill"><i />Опубликован</span></div>)}{filteredLessons.length === 0 && <p className="catalog-message">{searchTerm.trim() ? 'По запросу ничего не найдено.' : 'В выбранном курсе пока нет опубликованных уроков.'}</p>}</div>}</div></section>}
  </>
}
