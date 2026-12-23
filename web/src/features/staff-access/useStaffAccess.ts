import { useCallback, useEffect, useState, type FormEvent } from 'react'
import { getStaffSession, loginStaff, logoutStaff, verifyStaffMFA } from './api'
import type { StaffIdentity, StaffLoginChallenge } from '@/entities/staff'

export type StaffAuthState = 'checking' | 'signed-out' | 'signed-in'

export function useStaffAccess() {
  const [authState, setAuthState] = useState<StaffAuthState>('checking')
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

  const onSessionExpired = useCallback((message = 'Сессия завершена. Войдите в систему ещё раз.') => {
    setStaff(null)
    setAuthError(message)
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

  async function handleLogout(): Promise<boolean> {
    setLogoutError('')
    setLogoutBusy(true)
    let succeeded = false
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
      succeeded = true
    } catch (error: unknown) {
      setLogoutError(error instanceof Error ? error.message : 'Не удалось завершить сессию.')
    } finally {
      setLogoutBusy(false)
    }
    return succeeded
  }

  function completePasswordChange() {
    setStaff(null)
    setPassword('')
    setAuthError('Пароль изменён. Войдите с новым паролем.')
    setAuthState('signed-out')
  }

  return { authState, staff, authError, email, password, loginBusy, mfaChallenge, mfaCode, mfaRecoveryCodes, logoutBusy, logoutError,
    onSessionExpired, handleLogin, cancelMFA, completeMFAEnrollment, handleLogout, completePasswordChange, setEmail, setPassword, setMfaCode }
}
