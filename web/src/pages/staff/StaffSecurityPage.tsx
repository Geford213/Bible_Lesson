import { useCallback, useEffect, useState, type FormEvent } from 'react'
import { QRCodeSVG } from 'qrcode.react'
import {
  cancelStaffMFADeviceRotation, completeStaffMFADeviceRotation, getStaffMFASecurityStatus,
  rotateStaffMFARecoveryCodes, startStaffMFADeviceRotation,
} from '@/features/staff-security'
import type { StaffIdentity, StaffMFASecurityStatus, StaffMFADeviceRotationStart } from '@/entities/staff'
import './security.css'

type Props = {
  staff: StaffIdentity
  onSessionExpired: () => void
}

const messageOf = (error: unknown, fallback: string) =>
  error instanceof Error ? error.message : fallback

function isSessionExpired(error: unknown): boolean {
  const message = messageOf(error, '').toLowerCase()
  return message.includes('сессия завершена') || message.includes('unauthorized') || message.includes('401')
}

function localDate(value?: string): string {
  return value ? new Date(value).toLocaleString('ru-RU') : 'Нет данных'
}

function MFAReauthenticationFields({
  currentPassword, currentTOTP, busy,
  onPasswordChange, onTOTPChange,
}: {
  currentPassword: string
  currentTOTP: string
  busy: boolean
  onPasswordChange: (value: string) => void
  onTOTPChange: (value: string) => void
}) {
  return <>
    <label className="docx-field">
      <span>Текущий пароль</span>
      <input className="docx-input" type="password" autoComplete="current-password"
        value={currentPassword} onChange={(event) => onPasswordChange(event.target.value)}
        maxLength={1024} required disabled={busy} />
    </label>
    <label className="docx-field">
      <span>Текущий код из аутентификатора</span>
      <input className="docx-input" type="text" inputMode="numeric" autoComplete="one-time-code"
        pattern="[0-9]{6}" maxLength={6} value={currentTOTP}
        onChange={(event) => onTOTPChange(event.target.value.replace(/\D/g, '').slice(0, 6))}
        required disabled={busy} />
    </label>
  </>
}

function RecoveryCodesPanel({
  codes, title, onDismiss,
}: {
  codes: string[]
  title: string
  onDismiss: () => void
}) {
  const [copied, setCopied] = useState(false)
  const [copyError, setCopyError] = useState('')

  async function copyCodes() {
    try {
      await navigator.clipboard.writeText(codes.join('\n'))
      setCopied(true)
      setCopyError('')
    } catch {
      setCopyError('Не удалось скопировать автоматически. Выделите коды и скопируйте их вручную.')
    }
  }

  return <section className="panel security-recovery-panel" aria-live="polite">
    <p className="eyebrow">ПОКАЗЫВАЮТСЯ ТОЛЬКО ОДИН РАЗ</p>
    <h2>{title}</h2>
    <p>Сохраните эти коды в менеджере паролей или другом безопасном месте. После закрытия этого экрана повторно получить их будет нельзя.</p>
    <ol className="security-recovery-codes">
      {codes.map((code) => <li key={code}><code>{code}</code></li>)}
    </ol>
    {copyError && <p className="security-error" role="alert">{copyError}</p>}
    <div className="security-actions">
      <button className="secondary-button" type="button" onClick={() => void copyCodes()}>
        {copied ? 'Скопировано' : 'Скопировать коды'}
      </button>
      <button className="primary-button" type="button" onClick={onDismiss}>Я сохранил коды</button>
    </div>
    <p className="security-warning">Никому не отправляйте резервные коды. Каждый код можно использовать только один раз.</p>
  </section>
}

export default function StaffSecurityPage({ staff, onSessionExpired }: Props) {
  const [status, setStatus] = useState<StaffMFASecurityStatus | null>(null)
  const [loading, setLoading] = useState(true)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')

  const [currentPassword, setCurrentPassword] = useState('')
  const [currentTOTP, setCurrentTOTP] = useState('')
  const [rotation, setRotation] = useState<StaffMFADeviceRotationStart | null>(null)
  const [newTOTP, setNewTOTP] = useState('')
  const [recoveryCodes, setRecoveryCodes] = useState<string[]>([])
  const [recoveryTitle, setRecoveryTitle] = useState('Новые резервные коды MFA')

  const refreshStatus = useCallback(async (signal?: AbortSignal) => {
    try {
      const result = await getStaffMFASecurityStatus(signal)
      setStatus(result)
      setError('')
    } catch (reason: unknown) {
      if (signal?.aborted) return
      setError(messageOf(reason, 'Не удалось получить состояние MFA.'))
      if (isSessionExpired(reason)) onSessionExpired()
    } finally {
      if (!signal?.aborted) setLoading(false)
    }
  }, [onSessionExpired])

  useEffect(() => {
    const controller = new AbortController()
    void refreshStatus(controller.signal)
    return () => controller.abort()
  }, [refreshStatus])

  async function startRotation(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (busy) return
    setBusy(true)
    setError('')
    setNotice('')
    try {
      const started = await startStaffMFADeviceRotation(currentPassword, currentTOTP)
      setRotation(started)
      setNewTOTP('')
      setCurrentPassword('')
      setCurrentTOTP('')
      setNotice('Создан временный секрет. Старое устройство продолжает работать до подтверждения нового.')
      await refreshStatus()
    } catch (reason: unknown) {
      setError(messageOf(reason, 'Не удалось начать замену MFA-устройства.'))
      if (isSessionExpired(reason)) onSessionExpired()
    } finally {
      setBusy(false)
    }
  }

  async function completeRotation(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!rotation || busy || newTOTP.length !== 6) return
    setBusy(true)
    setError('')
    try {
      const codes = await completeStaffMFADeviceRotation(rotation.rotation_id, newTOTP)
      setRotation(null)
      setNewTOTP('')
      setRecoveryCodes(codes)
      setRecoveryTitle('Новые резервные коды после замены устройства')
      setNotice('')
      await refreshStatus()
    } catch (reason: unknown) {
      setError(messageOf(reason, 'Не удалось подтвердить новое MFA-устройство.'))
      if (isSessionExpired(reason)) onSessionExpired()
    } finally {
      setBusy(false)
    }
  }

  async function cancelRotation(rotationID: number) {
    if (busy) return
    setBusy(true)
    setError('')
    try {
      await cancelStaffMFADeviceRotation(rotationID)
      setRotation(null)
      setNewTOTP('')
      setNotice('Незавершённая замена устройства отменена. Текущее устройство продолжает работать.')
      await refreshStatus()
    } catch (reason: unknown) {
      setError(messageOf(reason, 'Не удалось отменить замену устройства.'))
      if (isSessionExpired(reason)) onSessionExpired()
    } finally {
      setBusy(false)
    }
  }

  async function rotateRecoveryCodes(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (busy) return
    setBusy(true)
    setError('')
    setNotice('')
    try {
      const codes = await rotateStaffMFARecoveryCodes(currentPassword, currentTOTP)
      setCurrentPassword('')
      setCurrentTOTP('')
      setRecoveryCodes(codes)
      setRecoveryTitle('Новые резервные коды MFA')
      await refreshStatus()
    } catch (reason: unknown) {
      setError(messageOf(reason, 'Не удалось перевыпустить резервные коды.'))
      if (isSessionExpired(reason)) onSessionExpired()
    } finally {
      setBusy(false)
    }
  }

  function dismissRecoveryCodes() {
    setRecoveryCodes([])
    setNotice('Новые резервные коды сохранены. Старые коды уже недействительны.')
    void refreshStatus()
  }

  return <section className="section-page staff-security-page">
    <div className="welcome-row">
      <div>
        <p className="eyebrow">ЗАЩИТА УЧЁТНОЙ ЗАПИСИ</p>
        <h1>Безопасность</h1>
        <p className="page-subtitle">Настройки двухфакторной аутентификации для {staff.email}.</p>
      </div>
      <button className="secondary-button" type="button" disabled={loading || busy} onClick={() => void refreshStatus()}>
        Обновить
      </button>
    </div>

    {error && <p className="security-error" role="alert">{error}</p>}
    {notice && <p className="security-notice" role="status">{notice}</p>}
    {loading && <section className="panel security-panel"><p>Загружаем состояние защиты…</p></section>}

    {!loading && status && <>
      <section className="panel security-panel">
        <div className="security-panel-heading">
          <div>
            <p className="eyebrow">ДВУХФАКТОРНАЯ АУТЕНТИФИКАЦИЯ</p>
            <h2>Приложение-аутентификатор</h2>
          </div>
          <span className={'security-state' + (status.mfa_enabled && status.totp_device_connected ? ' security-state--active' : '')}>
            {status.mfa_enabled && status.totp_device_connected ? 'Включена' : 'Не настроена'}
          </span>
        </div>
        <div className="security-facts">
          <div><span>Устройство подключено</span><strong>{status.totp_device_connected ? 'Да' : 'Нет'}</strong></div>
          <div><span>Дата настройки</span><strong>{localDate(status.configured_at)}</strong></div>
          <div><span>Резервных кодов осталось</span><strong>{status.recovery_codes_remaining}</strong></div>
          <div><span>Последний перевыпуск кодов</span><strong>{localDate(status.recovery_codes_last_rotated_at)}</strong></div>
        </div>
      </section>

      {status.device_rotation_pending && !rotation && status.device_rotation_id && <>
        <section className="panel security-warning-panel">
          <h2>Есть незавершённая замена устройства</h2>
          <p>Временная настройка действует до {localDate(status.device_rotation_expires_at)}. Старое устройство остаётся основным. Секрет незавершённой процедуры намеренно нельзя получить повторно.</p>
          <button className="secondary-button" type="button" disabled={busy}
            onClick={() => void cancelRotation(status.device_rotation_id!)}>
            Отменить незавершённую замену
          </button>
        </section>
      </>}

      {!rotation && !status.device_rotation_pending && !recoveryCodes.length && <section className="panel security-action-panel">
        <h2>Заменить устройство MFA</h2>
        <p>Подключите новый телефон без обращения к администратору. Для начала потребуется текущий пароль и код с действующего устройства.</p>
        <form className="security-form" onSubmit={(event) => void startRotation(event)}>
          <MFAReauthenticationFields currentPassword={currentPassword} currentTOTP={currentTOTP}
            busy={busy} onPasswordChange={setCurrentPassword} onTOTPChange={setCurrentTOTP} />
          <div className="security-actions">
            <button className="primary-button" type="submit" disabled={busy || !currentPassword || currentTOTP.length !== 6}>
              {busy ? 'Проверяем…' : 'Начать замену устройства'}
            </button>
          </div>
        </form>
      </section>}

      {rotation && <section className="panel security-action-panel">
        <p className="eyebrow">ВРЕМЕННАЯ НАСТРОЙКА · ДО {localDate(rotation.expires_at)}</p>
        <h2>Подключите новое устройство</h2>
        <p>Отсканируйте QR-код в Google Authenticator, Aegis или 2FAS. QR-код формируется в этом браузере локально; секрет не отправляется QR-сервисам.</p>
        <div className="security-qr">
          <QRCodeSVG value={rotation.totp_uri} size={224} level="M" includeMargin />
        </div>
        <div className="security-secret">
          <span>Новый секрет (для ручного ввода)</span>
          <code>{rotation.totp_secret}</code>
        </div>
        <p className="security-warning">Не удаляйте старую запись аутентификатора. Она остаётся действующей, пока новый код не будет подтверждён.</p>
        <form className="security-form" onSubmit={(event) => void completeRotation(event)}>
          <label className="docx-field"><span>Код с нового устройства</span>
            <input className="docx-input" inputMode="numeric" autoComplete="one-time-code" pattern="[0-9]{6}" maxLength={6}
              value={newTOTP} onChange={(event) => setNewTOTP(event.target.value.replace(/\D/g, '').slice(0, 6))}
              disabled={busy} required />
          </label>
          <div className="security-actions">
            <button className="primary-button" type="submit" disabled={busy || newTOTP.length !== 6}>
              {busy ? 'Проверяем…' : 'Подтвердить новое устройство'}
            </button>
            <button className="secondary-button" type="button" disabled={busy}
              onClick={() => void cancelRotation(rotation.rotation_id)}>Отменить замену</button>
          </div>
        </form>
      </section>}

      {!rotation && !status.device_rotation_pending && !recoveryCodes.length && <section className="panel security-action-panel">
        <h2>Перевыпустить резервные коды</h2>
        <p>Все прежние резервные коды будут немедленно аннулированы. Для операции нужны текущий пароль и свежий TOTP-код.</p>
        <form className="security-form" onSubmit={(event) => void rotateRecoveryCodes(event)}>
          <MFAReauthenticationFields currentPassword={currentPassword} currentTOTP={currentTOTP}
            busy={busy} onPasswordChange={setCurrentPassword} onTOTPChange={setCurrentTOTP} />
          <div className="security-actions">
            <button className="secondary-button" type="submit" disabled={busy || !currentPassword || currentTOTP.length !== 6}>
              {busy ? 'Перевыпускаем…' : 'Перевыпустить резервные коды'}
            </button>
          </div>
        </form>
      </section>}
    </>}

    {recoveryCodes.length > 0 && <RecoveryCodesPanel codes={recoveryCodes} title={recoveryTitle} onDismiss={dismissRecoveryCodes} />}
  </section>
}
