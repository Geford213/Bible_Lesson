import { useEffect, useRef, useState } from 'react'
import { QRCodeCanvas } from 'qrcode.react'
import { listCourseLessons, listCourses, type Course, type Lesson } from '@/entities/course'
import type { StaffLessonReferralLink, StaffReferralLink } from '@/entities/staff'
import {
  createStaffLessonReferralLink, createStaffReferralLink, getStaffReferralLink,
} from './api'

const messageOf = (error: unknown, fallback: string) => error instanceof Error ? error.message : fallback

export function StaffReferralLinks() {
  const [links, setLinks] = useState<StaffReferralLink | null>(null)
  const [loading, setLoading] = useState(true)
  const [creating, setCreating] = useState(false)
  const [notice, setNotice] = useState('')
  const [error, setError] = useState('')
  const choiceQR = useRef<HTMLDivElement>(null)
  const curatorQR = useRef<HTMLDivElement>(null)
  const [courses, setCourses] = useState<Course[]>([])
  const [coursesLoading, setCoursesLoading] = useState(true)
  const [selectedCourseID, setSelectedCourseID] = useState('')
  const [lessons, setLessons] = useState<Lesson[]>([])
  const [lessonsLoading, setLessonsLoading] = useState(false)
  const [selectedLessonID, setSelectedLessonID] = useState('')
  const [lessonLink, setLessonLink] = useState<StaffLessonReferralLink | null>(null)
  const [creatingLessonLink, setCreatingLessonLink] = useState(false)

  useEffect(() => {
    const controller = new AbortController()
    void getStaffReferralLink(controller.signal).then((result) => {
      if (!controller.signal.aborted) setLinks(result)
    }).catch((reason: unknown) => {
      if (!controller.signal.aborted) {
        setError(messageOf(reason, 'Не удалось загрузить реферальные ссылки.'))
      }
    }).finally(() => {
      if (!controller.signal.aborted) setLoading(false)
    })
    return () => controller.abort()
  }, [])

  useEffect(() => {
    const controller = new AbortController()
    void listCourses(controller.signal).then((result) => {
      if (!controller.signal.aborted) setCourses(result)
    }).catch((reason: unknown) => {
      if (!controller.signal.aborted) {
        setError(messageOf(reason, 'Не удалось загрузить список курсов.'))
      }
    }).finally(() => {
      if (!controller.signal.aborted) setCoursesLoading(false)
    })
    return () => controller.abort()
  }, [])

  useEffect(() => {
    setSelectedLessonID('')
    setLessonLink(null)
    if (!selectedCourseID) {
      setLessons([])
      return
    }
    const controller = new AbortController()
    setLessonsLoading(true)
    void listCourseLessons(Number(selectedCourseID), controller.signal).then((result) => {
      if (!controller.signal.aborted) setLessons(result)
    }).catch((reason: unknown) => {
      if (!controller.signal.aborted) {
        setLessons([])
        setError(messageOf(reason, 'Не удалось загрузить уроки выбранного курса.'))
      }
    }).finally(() => {
      if (!controller.signal.aborted) setLessonsLoading(false)
    })
    return () => controller.abort()
  }, [selectedCourseID])

  async function createLessonLink() {
    if (!selectedCourseID || !selectedLessonID) return
    setCreatingLessonLink(true)
    setError('')
    setNotice('')
    try {
      const result = await createStaffLessonReferralLink(Number(selectedCourseID), Number(selectedLessonID))
      setLessonLink(result)
      setNotice('Персональное приглашение на выбранный урок создано.')
    } catch (reason: unknown) {
      setError(messageOf(reason, 'Не удалось создать приглашение на урок.'))
    } finally {
      setCreatingLessonLink(false)
    }
  }

  async function createLinks() {
    setCreating(true)
    setError('')
    setNotice('')
    try {
      setLinks(await createStaffReferralLink())
      setNotice('Обе персональные ссылки созданы.')
    } catch (reason: unknown) {
      setError(messageOf(reason, 'Не удалось создать реферальные ссылки.'))
    } finally {
      setCreating(false)
    }
  }

  async function copyLink(value: string) {
    try {
      await navigator.clipboard.writeText(value)
      setNotice('Ссылка скопирована.')
      setError('')
    } catch {
      setError('Не удалось скопировать ссылку. Выделите её и скопируйте вручную.')
    }
  }

  function downloadQR(container: HTMLDivElement | null, fileName: string) {
    const canvas = container?.querySelector('canvas')
    if (!canvas) {
      setError('QR-код пока недоступен.')
      return
    }
    const anchor = document.createElement('a')
    anchor.href = canvas.toDataURL('image/png')
    anchor.download = fileName
    anchor.click()
  }

  function referralCard(
    title: string,
    description: string,
    code: string,
    url: string | undefined,
    container: { readonly current: HTMLDivElement | null },
    fileName: string,
  ) {
    return <article className="staff-referral-card">
      <div className="staff-referral-card-copy">
        <h3>{title}</h3>
        <p>{description}</p>
        <label>Персональная ссылка</label>
        {url
          ? <input readOnly value={url} onFocus={(event) => event.currentTarget.select()} aria-label={title + ': ссылка'} />
          : <p className="staff-referral-missing-url">Код приглашения: {code}. Не удалось получить адрес Telegram-бота.</p>}
        <div className="staff-referral-actions">
          <button className="secondary-button" type="button" disabled={!url}
            onClick={() => url && void copyLink(url)}>Скопировать ссылку</button>
          <button className="secondary-button" type="button" disabled={!url}
            onClick={() => downloadQR(container.current, fileName)}>Скачать QR PNG</button>
        </div>
      </div>
      <div className="staff-referral-qr" ref={container}>
        {url
          ? <QRCodeCanvas value={url} size={156} level="M" includeMargin />
          : <span>QR появится после подключения Telegram-бота</span>}
      </div>
    </article>
  }

  return <section className="panel staff-referral-panel" aria-labelledby="staff-referral-title">
    <div className="staff-referral-heading">
      <div>
        <p className="eyebrow">ПЕРСОНАЛЬНЫЕ ПРИГЛАШЕНИЯ</p>
        <h2 id="staff-referral-title">Реферальные ссылки</h2>
        <p>Обе ссылки сразу закрепляют нового ученика за вами.</p>
      </div>
      {!links && <button className="primary-button" type="button" onClick={() => void createLinks()}
        disabled={loading || creating}>
        {creating ? 'Создаём…' : loading ? 'Загружаем…' : 'Создать ссылки'}
      </button>}
    </div>
    {error && <p className="auth-inline-error" role="alert">{error}</p>}
    {notice && <p className="management-notice" role="status">{notice}</p>}
    {links && <div className="staff-referral-grid">
      {referralCard(
        '1. С выбором режима',
        'После перехода ученик выбирает для каждого курса: самостоятельно с ИИ или с вами.',
        links.code, links.url, choiceQR, 'referral-choice-qr.png',
      )}
      {referralCard(
        '2. Только с куратором',
        'Ученик сразу закрепляется за вами. Все новые курсы запускаются с куратором, выбора ИИ нет.',
        links.curator_only_code, links.curator_only_url, curatorQR, 'referral-curator-only-qr.png',
      )}
    </div>}
    <article className="staff-lesson-referral-card">
      <div>
        <p className="eyebrow">ПЕРСОНАЛЬНОЕ ПРИГЛАШЕНИЕ</p>
        <h3>3. Ссылка на конкретный урок</h3>
        <p>Выберите курс и урок. Новый ученик закрепится за вами как за куратором, увидит приветствие и сможет сразу открыть выбранный урок.</p>
      </div>
      <div className="staff-lesson-referral-form">
        <div className="staff-lesson-referral-field">
          <label htmlFor="staff-referral-course">Курс</label>
          <select id="staff-referral-course" value={selectedCourseID}
            onChange={(event) => {
              setSelectedCourseID(event.target.value)
              setSelectedLessonID('')
              setLessons([])
              setLessonLink(null)
            }} disabled={coursesLoading || courses.length === 0}>
            <option value="">{coursesLoading ? 'Загружаем курсы…' : courses.length ? 'Выберите курс' : 'Нет опубликованных курсов'}</option>
            {courses.map((course) => <option key={course.id} value={course.id}>{course.title}</option>)}
          </select>
        </div>
        <div className="staff-lesson-referral-field">
          <label htmlFor="staff-referral-lesson">Урок</label>
          <select id="staff-referral-lesson" value={selectedLessonID}
            onChange={(event) => { setSelectedLessonID(event.target.value); setLessonLink(null) }}
            disabled={!selectedCourseID || lessonsLoading || lessons.length === 0}>
            <option value="">{lessonsLoading ? 'Загружаем уроки…' : lessons.length ? 'Выберите урок' : 'Нет доступных уроков'}</option>
            {lessons.map((lesson) => <option key={lesson.id} value={lesson.id}>{lesson.position}. {lesson.title}</option>)}
          </select>
        </div>
        <button className="primary-button" type="button"
          disabled={!selectedCourseID || !selectedLessonID || creatingLessonLink}
          onClick={() => void createLessonLink()}>
          {creatingLessonLink ? 'Создаём ссылку…' : 'Создать приглашение'}
        </button>
      </div>
      {lessonLink && <div className="staff-lesson-referral-result" role="status">
        <p><strong>{lessonLink.lesson_title}</strong> · {lessonLink.course_title}</p>
        {lessonLink.url
          ? <input readOnly value={lessonLink.url}
              onFocus={(event) => event.currentTarget.select()} aria-label="Ссылка на выбранный урок" />
          : <p className="staff-referral-missing-url">Код приглашения: {lessonLink.code}. Не удалось получить адрес Telegram-бота.</p>}
        <div className="staff-referral-actions">
          <button className="secondary-button" type="button" disabled={!lessonLink.url}
            onClick={() => lessonLink.url && void copyLink(lessonLink.url)}>Скопировать ссылку</button>
        </div>
      </div>}
    </article>
  </section>
}

