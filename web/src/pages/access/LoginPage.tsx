import { useEffect, useState, type FormEvent } from 'react'
import { QRCodeSVG } from 'qrcode.react'
import type { StaffLoginChallenge } from '@/entities/staff'
import '@/auth.css'

export default function LoginPage({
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
