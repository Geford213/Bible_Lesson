import { useEffect, useRef, useState, type FormEvent } from 'react'
import { createStaffAccount, listStaffAccounts, resetStaffMFA, resetStaffPassword, setStaffAccountStatus, type StaffAccount, type StaffIdentity } from './api'
import './management.css'

const messageOf = (error: unknown, fallback: string) => error instanceof Error ? error.message : fallback

function newStaffCreateIdempotencyKey(): string {
  const bytes = new Uint8Array(32)
  window.crypto.getRandomValues(bytes)
  return Array.from(bytes, (value) => value.toString(16).padStart(2, '0')).join('')
}

export default function StaffManagementPage({ staff, onSessionExpired }: { staff: StaffIdentity; onSessionExpired: () => void }) {
  const [accounts, setAccounts] = useState<StaffAccount[]>([])
  const [loading, setLoading] = useState(true)
  const [name, setName] = useState('')
  const [email, setEmail] = useState('')
  const [role, setRole] = useState<'curator' | 'administrator'>('curator')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [createdPassword, setCreatedPassword] = useState('')
  const [createdPasswordFingerprint, setCreatedPasswordFingerprint] = useState<string | null>(null)
  const [createdPasswordResetTarget, setCreatedPasswordResetTarget] = useState<number | null>(null)
  const [passwordResetCandidate, setPasswordResetCandidate] = useState<StaffAccount | null>(null)
  const [passwordResetEmail, setPasswordResetEmail] = useState('')
  const [mfaResetCandidate, setMfaResetCandidate] = useState<StaffAccount | null>(null)
  const [mfaResetEmail, setMfaResetEmail] = useState('')
  const [mfaResetReason, setMfaResetReason] = useState('')
  const [mfaResetCurrentPassword, setMfaResetCurrentPassword] = useState('')
  const [mfaResetTOTP, setMfaResetTOTP] = useState('')
  const [revision, setRevision] = useState(0)
  const createRequest = useRef<{ fingerprint: string; key: string } | null>(null)

  const resetEmailMatches = passwordResetCandidate !== null &&
    passwordResetEmail.trim().toLowerCase() === passwordResetCandidate.email.trim().toLowerCase()
  const mfaResetEmailMatches = mfaResetCandidate !== null &&
    mfaResetEmail.trim().toLowerCase() === mfaResetCandidate.email.trim().toLowerCase()

  useEffect(() => {
    const controller = new AbortController()
    setLoading(true)
    void listStaffAccounts(controller.signal).then((value) => {
      if (controller.signal.aborted) return
      setAccounts(value)
      setLoading(false)
    }).catch((reason: unknown) => {
      if (controller.signal.aborted) return
      const message = messageOf(reason, 'Не удалось загрузить сотрудников.')
      setError(message)
      setLoading(false)
      if (message.includes('Сессия завершена')) onSessionExpired()
    })
    return () => controller.abort()
  }, [revision, onSessionExpired])

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setError('')
    setNotice('')
    setCreatedPassword('')
    setCreatedPasswordFingerprint(null)
    setBusy(true)
    try {
      // Bind the browser-side retry identity to the authenticated administrator.
      // Shared persistent storage must never let a different admin replay this operation.
      const fingerprintInput = [String(staff.id), name.trim(), email.trim().toLowerCase(), role].join('\n')
      const fingerprintBytes = await window.crypto.subtle.digest(
        'SHA-256',
        new TextEncoder().encode(fingerprintInput),
      )
      const fingerprint = Array.from(new Uint8Array(fingerprintBytes), (value) => value.toString(16).padStart(2, '0')).join('')

      let pending = createRequest.current
      let savedRequests: Record<string, string> = {}
      let saved: string | null = null
      try {
        saved = window.localStorage.getItem('staff-create-pending-v1')
      } catch {
        // Continue with the legacy session store or the in-memory key.
      }
      if (!saved) {
        try {
          saved = window.sessionStorage.getItem('staff-create-pending-v1')
          if (saved) {
            // Migrate pending operations from the old per-tab store so reloads
            // and browser restarts can still resume an ambiguous request.
            try {
              window.localStorage.setItem('staff-create-pending-v1', saved)
              window.sessionStorage.removeItem('staff-create-pending-v1')
            } catch {
              // Keep the legacy session value when persistent storage is blocked.
            }
          }
        } catch {
          // The in-memory key still protects retries in this tab.
        }
      }
      if (saved) {
        try {
          const parsed = JSON.parse(saved) as Record<string, unknown>
          for (const [savedFingerprint, savedKey] of Object.entries(parsed)) {
            if (/^[0-9a-f]{64}$/.test(savedFingerprint) && typeof savedKey === 'string' && /^[0-9a-f]{64}$/.test(savedKey)) {
              savedRequests[savedFingerprint] = savedKey
            }
          }
        } catch {
          savedRequests = {}
        }
      }
      if (!pending || pending.fingerprint !== fingerprint) {
        const savedKey = savedRequests[fingerprint]
        pending = { fingerprint, key: savedKey ?? newStaffCreateIdempotencyKey() }
      }
      createRequest.current = pending
      savedRequests[fingerprint] = pending.key
      const savedEntries = Object.entries(savedRequests)
        .filter(([savedFingerprint]) => savedFingerprint !== fingerprint)
      savedEntries.push([fingerprint, pending.key])
      const boundedSavedRequests = Object.fromEntries(savedEntries.slice(-20))
      try {
        window.localStorage.setItem('staff-create-pending-v1', JSON.stringify(boundedSavedRequests))
        window.sessionStorage.removeItem('staff-create-pending-v1')
      } catch {
        try {
          window.sessionStorage.setItem('staff-create-pending-v1', JSON.stringify(boundedSavedRequests))
        } catch {
          // Keep the key in memory if both browser storage areas are unavailable.
        }
      }

      const created = await createStaffAccount(name, email, role, pending.key)
      // Keep the durable key until the administrator explicitly confirms that
      // the temporary password was safely handed over. If the tab closes after
      // the 201 response but before the password is retained, the same request
      // can be replayed and Auth will return the original credential.
      setCreatedPassword(created.temporary_password)
      setCreatedPasswordFingerprint(fingerprint)
      setNotice(`Учётная запись ${created.account.email} создана. Передайте временный пароль сотруднику лично; он должен сменить его при первом входе.`)
      setName('')
      setEmail('')
      setRevision((value) => value + 1)
    } catch (reason: unknown) {
      const message = messageOf(reason, 'Не удалось создать учётную запись.')
      setError(message)
      if (message.includes('Сессия завершена')) onSessionExpired()
    } finally {
      setBusy(false)
    }
  }


  function requestPasswordReset(account: StaffAccount) {
    setMfaResetCandidate(null)
    setMfaResetEmail('')
    setMfaResetReason('')
    setError('')
    setNotice('')
    setCreatedPassword('')
    setPasswordResetEmail('')
    setPasswordResetCandidate(account)
  }

  function cancelPasswordReset() {
    if (busy) return
    setPasswordResetCandidate(null)
    setPasswordResetEmail('')
  }

  async function resetPassword() {
    const account = passwordResetCandidate
    if (!account || !resetEmailMatches || busy) return

    setError('')
    setCreatedPassword('')
    setBusy(true)
    try {
      const storageKey = 'staff-password-reset-pending-v1'
      const operationKey = String(staff.id) + ':' + String(account.id)
      let pending: Record<string, string> = {}
      try {
        const raw = window.localStorage.getItem(storageKey)
        if (raw) {
          const parsed = JSON.parse(raw) as Record<string, unknown>
          for (const [key, value] of Object.entries(parsed)) {
            if (/^\\d+:\\d+$/.test(key) && typeof value === 'string' && /^[0-9a-f]{64}$/.test(value)) pending[key] = value
          }
        }
      } catch {
        pending = {}
      }
      const idempotencyKey = pending[operationKey] ?? newStaffCreateIdempotencyKey()
      pending[operationKey] = idempotencyKey
      try {
        window.localStorage.setItem(storageKey, JSON.stringify(pending))
      } catch {
        throw new Error('Не удалось сохранить ключ операции. Разрешите локальное хранилище браузера и повторите сброс.')
      }
      const temporaryPassword = await resetStaffPassword(account.id, idempotencyKey)
      setPasswordResetCandidate(null)
      setPasswordResetEmail('')
      setCreatedPassword(temporaryPassword)
      setCreatedPasswordFingerprint(null)
      setCreatedPasswordResetTarget(account.id)
      setNotice(`Пароль для ${account.email} сброшен. Передайте новый временный пароль лично; при следующем входе его нужно сменить.`)
      setRevision((value) => value + 1)
    } catch (reason: unknown) {
      const message = messageOf(reason, 'Не удалось сбросить пароль.')
      setError(message)
      if (message.includes('Сессия завершена')) onSessionExpired()
    } finally {
      setBusy(false)
    }
  }

  function requestMFAReset(account: StaffAccount) {
    setPasswordResetCandidate(null)
    setPasswordResetEmail('')
    setCreatedPassword('')
    setMfaResetEmail('')
    setMfaResetReason('')
    setMfaResetCurrentPassword('')
    setMfaResetTOTP('')
    setError('')
    setNotice('')
    setMfaResetCandidate(account)
  }

  function cancelMFAReset() {
    if (busy) return
    setMfaResetCandidate(null)
    setMfaResetEmail('')
    setMfaResetReason('')
    setMfaResetCurrentPassword('')
    setMfaResetTOTP('')
  }

  async function resetMFA() {
    const account = mfaResetCandidate
    if (!account || !mfaResetEmailMatches || !mfaResetCurrentPassword ||
        !/^\d{6}$/.test(mfaResetTOTP.trim()) || mfaResetReason.trim().length < 10 || busy) return
    setError('')
    setBusy(true)
    try {
      await resetStaffMFA(
        account.id, mfaResetCurrentPassword, mfaResetTOTP, mfaResetEmail, mfaResetReason,
      )
      setMfaResetCandidate(null)
      setMfaResetEmail('')
      setMfaResetReason('')
      setMfaResetCurrentPassword('')
      setMfaResetTOTP('')
      setNotice(`MFA для ${account.email} сброшена. Все его сессии отозваны. При следующем входе потребуется настроить новый TOTP и сохранить новые резервные коды.`)
      setRevision((value) => value + 1)
    } catch (reason: unknown) {
      const message = messageOf(reason, 'Не удалось сбросить MFA сотрудника.')
      setError(message)
      setMfaResetCurrentPassword('')
      setMfaResetTOTP('')
      if (message.includes('Сессия завершена')) onSessionExpired()
    } finally {
      setBusy(false)
    }
  }

  async function toggleStatus(account: StaffAccount) {
    const nextStatus = account.account_status === 'active' ? 'inactive' : 'active'
    if (!window.confirm(nextStatus === 'inactive'
      ? `Отключить доступ для ${account.email}? Его текущие сессии будут отозваны.`
      : `Повторно активировать ${account.email}?`)) return
    setError('')
    setNotice('')
    setBusy(true)
    try {
      await setStaffAccountStatus(account.id, nextStatus)
      setNotice(nextStatus === 'inactive' ? `Доступ для ${account.email} отключён.` : `Доступ для ${account.email} восстановлен.`)
      setRevision((value) => value + 1)
    } catch (reason: unknown) {
      const message = messageOf(reason, 'Не удалось изменить статус сотрудника.')
      setError(message)
      if (message.includes('Сессия завершена')) onSessionExpired()
    } finally {
      setBusy(false)
    }
  }

  function finishStaffCreateOperation(fingerprint: string) {
    let saved: string | null = null
    try {
      saved = window.localStorage.getItem('staff-create-pending-v1')
    } catch {
      // Continue with the legacy session store.
    }
    if (!saved) {
      try {
        saved = window.sessionStorage.getItem('staff-create-pending-v1')
      } catch {
        // There may be no persistent storage available.
      }
    }

    let savedRequests: Record<string, string> = {}
    if (saved) {
      try {
        const parsed = JSON.parse(saved) as Record<string, unknown>
        for (const [savedFingerprint, savedKey] of Object.entries(parsed)) {
          if (/^[0-9a-f]{64}$/.test(savedFingerprint) && typeof savedKey === 'string' && /^[0-9a-f]{64}$/.test(savedKey)) {
            savedRequests[savedFingerprint] = savedKey
          }
        }
      } catch {
        savedRequests = {}
      }
    }
    delete savedRequests[fingerprint]
    const remaining = JSON.stringify(savedRequests)
    try {
      if (Object.keys(savedRequests).length === 0) window.localStorage.removeItem('staff-create-pending-v1')
      else window.localStorage.setItem('staff-create-pending-v1', remaining)
      window.sessionStorage.removeItem('staff-create-pending-v1')
    } catch {
      try {
        if (Object.keys(savedRequests).length === 0) window.sessionStorage.removeItem('staff-create-pending-v1')
        else window.sessionStorage.setItem('staff-create-pending-v1', remaining)
      } catch {
        // The operation has been explicitly acknowledged; stale entries are harmless.
      }
    }
    if (createRequest.current?.fingerprint === fingerprint) createRequest.current = null
    setCreatedPasswordFingerprint(null)
  }

  function finishPasswordResetOperation(targetID: number) {
    const storageKey = 'staff-password-reset-pending-v1'
    const operationKey = String(staff.id) + ':' + String(targetID)
    try {
      const raw = window.localStorage.getItem(storageKey)
      const pending = raw ? JSON.parse(raw) as Record<string, unknown> : {}
      delete pending[operationKey]
      if (Object.keys(pending).length === 0) window.localStorage.removeItem(storageKey)
      else window.localStorage.setItem(storageKey, JSON.stringify(pending))
    } catch {
      // The completed operation remains safe to replay; stale keys are harmless.
    }
    setCreatedPasswordResetTarget(null)
  }

  async function copyPassword() {
    try {
      await navigator.clipboard.writeText(createdPassword)
      setNotice('Временный пароль скопирован. После безопасной передачи сотруднику нажмите «Скрыть и завершить выдачу».')
    } catch {
      setError('Автоматическое копирование не поддерживается. Выделите пароль и скопируйте вручную.')
    }
  }

  return <section className="section-page section-page--staff">
    <div className="welcome-row"><div><p className="eyebrow">ДОСТУП И ПОЛНОМОЧИЯ</p><h1>Сотрудники</h1><p className="page-subtitle">Создавайте администраторов и кураторов без email-рассылки.</p></div></div>
    {error && <p className="auth-inline-error" role="alert">{error}</p>}
    {notice && <p className="management-notice" role="status">{notice}</p>}
    {passwordResetCandidate && <div className="management-confirm-backdrop">
      <section className="panel management-confirm-dialog" role="dialog" aria-modal="true" aria-labelledby="password-reset-title" aria-describedby="password-reset-description">
        <p className="eyebrow">ПРОВЕРКА ДЕЙСТВИЯ</p>
        <h2 id="password-reset-title">Сбросить пароль сотрудника?</h2>
        <p id="password-reset-description">Вы собираетесь сбросить пароль именно этой учётной записи. Это действие завершит все её активные сессии и потребует задать новый пароль при следующем входе.</p>
        <div className="management-confirm-identity">
          <span>Сотрудник</span>
          <strong>{passwordResetCandidate.display_name}</strong>
          <span>Email — введите его ниже для подтверждения</span>
          <code>{passwordResetCandidate.email}</code>
        </div>
        <form className="management-confirm-form" onSubmit={(event) => { event.preventDefault(); void resetPassword() }}>
          <label className="docx-field management-confirm-email">
            <span>Введите email этого сотрудника</span>
            <input
              className="docx-input"
              type="email"
              value={passwordResetEmail}
              onChange={(event) => setPasswordResetEmail(event.target.value)}
              autoComplete="off"
              autoCapitalize="none"
              spellCheck={false}
              aria-describedby="password-reset-email-hint"
              placeholder={passwordResetCandidate.email}
              disabled={busy}
              required
              autoFocus
            />
          </label>
          <p id="password-reset-email-hint" className={passwordResetEmail && !resetEmailMatches ? 'management-confirm-hint is-mismatch' : 'management-confirm-hint'}>
            {resetEmailMatches ? 'Email совпадает. Сброс можно подтвердить.' : 'Адрес должен совпасть с email выбранного сотрудника.'}
          </p>
          <div className="management-confirm-actions">
            <button className="secondary-button" type="button" onClick={cancelPasswordReset} disabled={busy}>Отмена</button>
            <button className="primary-button management-danger-button" type="submit" disabled={!resetEmailMatches || busy}>
              {busy ? 'Сбрасываем…' : 'Да, сбросить пароль'}
            </button>
          </div>
        </form>
      </section>
    </div>}
    {mfaResetCandidate && <div className="management-confirm-backdrop">
      <section className="panel management-confirm-dialog" role="dialog" aria-modal="true" aria-labelledby="mfa-reset-title" aria-describedby="mfa-reset-description">
        <p className="eyebrow">КРИТИЧЕСКОЕ ДЕЙСТВИЕ</p>
        <h2 id="mfa-reset-title">Сбросить MFA сотрудника?</h2>
        <p id="mfa-reset-description">Будет удалён старый TOTP-секрет и все резервные коды. Все активные сессии сотрудника будут отозваны. При следующем входе он обязан настроить новый аутентификатор. Старые коды восстановить нельзя.</p>
        <div className="management-confirm-identity">
          <span>Целевая учётная запись</span>
          <strong>{mfaResetCandidate.display_name}</strong>
          <span>Для подтверждения введите email сотрудника</span>
          <code>{mfaResetCandidate.email}</code>
        </div>
        <form className="management-confirm-form" onSubmit={(event) => { event.preventDefault(); void resetMFA() }}>
          <label className="docx-field management-confirm-email">
            <span>Email сотрудника</span>
            <input
              className="docx-input"
              type="email"
              value={mfaResetEmail}
              onChange={(event) => setMfaResetEmail(event.target.value)}
              autoComplete="off"
              autoCapitalize="none"
              spellCheck={false}
              placeholder={mfaResetCandidate.email}
              disabled={busy}
              required
              autoFocus
            />
          </label>
          <p className={mfaResetEmail && !mfaResetEmailMatches ? 'management-confirm-hint is-mismatch' : 'management-confirm-hint'}>
            {mfaResetEmailMatches ? 'Email совпадает. Дополните причину сброса.' : 'Email должен точно соответствовать выбранному сотруднику.'}
          </p>
          <label className="docx-field management-confirm-email">
            <span>Причина сброса (10–500 символов)</span>
            <textarea
              className="docx-input"
              value={mfaResetReason}
              onChange={(event) => setMfaResetReason(event.target.value)}
              minLength={10}
              maxLength={500}
              rows={3}
              disabled={busy}
              required
            />
          </label>
          <label className="docx-field management-confirm-email">
            <span>Текущий пароль администратора</span>
            <input
              className="docx-input"
              type="password"
              value={mfaResetCurrentPassword}
              onChange={(event) => setMfaResetCurrentPassword(event.target.value)}
              autoComplete="current-password"
              maxLength={1024}
              disabled={busy}
              required
            />
          </label>
          <label className="docx-field management-confirm-email">
            <span>Текущий код TOTP</span>
            <input
              className="docx-input"
              type="text"
              inputMode="numeric"
              autoComplete="one-time-code"
              pattern="[0-9]{6}"
              minLength={6}
              maxLength={6}
              value={mfaResetTOTP}
              onChange={(event) => setMfaResetTOTP(event.target.value.replace(/\D/g, '').slice(0, 6))}
              disabled={busy}
              required
            />
          </label>
          <p className="management-confirm-hint">Пароль и TOTP проверяются сервером. Код нельзя использовать повторно.</p>
          <p className="management-confirm-hint">Причина попадёт в аудит. Не указывайте пароли или коды в поле причины.</p>
          <div className="management-confirm-actions">
            <button className="secondary-button" type="button" onClick={cancelMFAReset} disabled={busy}>Отмена</button>
            <button className="primary-button management-danger-button" type="submit" disabled={!mfaResetEmailMatches || !mfaResetCurrentPassword || !/^\d{6}$/.test(mfaResetTOTP.trim()) || mfaResetReason.trim().length < 10 || busy}>
              {busy ? 'Сбрасываем…' : 'Да, сбросить MFA'}
            </button>
          </div>
        </form>
      </section>
    </div>}
    {createdPassword && <div className="panel management-password">
      <div><h2>Временный пароль</h2><p>Он показывается только в этом окне после создания. Скопируйте и передайте сотруднику лично. Не отправляйте его в общие чаты.</p></div>
      <code>{createdPassword}</code>
      <div className="management-actions"><button className="primary-button" type="button" onClick={() => void copyPassword()}>Скопировать пароль</button><button className="text-button" type="button" onClick={() => {
        if (createdPasswordFingerprint) finishStaffCreateOperation(createdPasswordFingerprint)
        if (createdPasswordResetTarget !== null) finishPasswordResetOperation(createdPasswordResetTarget)
        setCreatedPassword('')
      }}>{createdPasswordFingerprint || createdPasswordResetTarget !== null ? 'Скрыть и завершить выдачу' : 'Скрыть пароль'}</button></div>
    </div>}
    <div className="panel management-create-panel">
      <div className="panel-heading"><div><h2>Новый сотрудник</h2><p>Пароль генерируется случайно, хранится в БД только в виде хеша и меняется при первом входе.</p></div></div>
      <form className="management-form" onSubmit={(event) => void submit(event)}>
        <label className="docx-field"><span>Имя сотрудника</span><input className="docx-input" value={name} onChange={(event) => setName(event.target.value)} maxLength={200} autoComplete="name" required /></label>
        <label className="docx-field"><span>Email для входа</span><input className="docx-input" type="email" value={email} onChange={(event) => setEmail(event.target.value)} maxLength={254} autoComplete="email" required /></label>
        <label className="docx-field"><span>Роль</span><select className="docx-input" value={role} onChange={(event) => setRole(event.target.value as 'curator' | 'administrator')}><option value="curator">Куратор</option><option value="administrator">Администратор</option></select></label>
        <button className="primary-button" type="submit" disabled={busy}>{busy ? 'Создаём…' : 'Создать сотрудника'}</button>
      </form>
    </div>
    <div className="panel table-panel management-staff-list">
      <div className="panel-heading"><div><h2>Учётные записи</h2><p>{loading ? 'Загружаем список…' : `${accounts.length} сотрудников`}</p></div><button className="secondary-button" type="button" onClick={() => setRevision((value) => value + 1)} disabled={loading}>Обновить</button></div>
      {loading && <p className="catalog-message" role="status">Загружаем сотрудников…</p>}
      {!loading && <div className="table-scroll"><table><thead><tr><th>Сотрудник</th><th>Роль</th><th>Статус</th><th>Первый вход</th><th>MFA</th><th>Создан</th><th>Действия</th></tr></thead><tbody>
        {accounts.map((account) => <tr key={account.id}><td><div className="management-person"><strong>{account.display_name}</strong><span>{account.email}</span></div></td><td>{account.roles.map((item) => item === 'administrator' ? 'Администратор' : 'Куратор').join(', ') || 'Без роли'}</td><td>{account.account_status}</td><td>{account.must_change_password ? 'Требуется смена' : 'Выполнено'}</td><td><div className="management-person"><strong>{account.mfa_enabled ? 'Включена' : 'Требуется настройка'}</strong>{account.mfa_last_reset_at && <span>Сброс: {new Date(account.mfa_last_reset_at).toLocaleString('ru-RU')}{account.mfa_last_reset_by ? ` · ${account.mfa_last_reset_by}` : ''}</span>}</div></td><td>{new Date(account.created_at).toLocaleDateString('ru-RU')}</td><td><div className="management-actions"><button className="text-button" type="button" disabled={busy || account.id === staff.id || account.account_status !== 'active'} onClick={() => requestPasswordReset(account)}>Сбросить пароль</button><button className="text-button" type="button" disabled={busy || account.id === staff.id || account.account_status !== 'active' || !account.mfa_enabled} onClick={() => requestMFAReset(account)}>Сбросить MFA</button><button className="text-button" type="button" disabled={busy || account.id === staff.id} onClick={() => void toggleStatus(account)}>{account.account_status === 'active' ? 'Отключить' : 'Активировать'}</button></div></td></tr>)}
        {accounts.length === 0 && <tr><td colSpan={7} className="empty-state">Сотрудников пока нет.</td></tr>}
      </tbody></table></div>}
    </div>
  </section>
}
