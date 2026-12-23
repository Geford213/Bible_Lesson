import type { IconName } from '@/shared/ui/icon'

export type AdminPage = 'overview' | 'courses' | 'lessons' | 'docx-import' | 'students' | 'staff' | 'dialogs' | 'telegram' | 'security'
export type AdminNavigationItem = { id: AdminPage; label: string; icon: IconName }

export const adminNavigation: AdminNavigationItem[] = [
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

export const adminPageTitles: Record<AdminPage, string> = {
  overview: 'Обзор', courses: 'Курсы', lessons: 'Уроки', 'docx-import': 'Управление курсами',
  students: 'Ученики', staff: 'Сотрудники', dialogs: 'Диалоги', telegram: 'Уведомления', security: 'Безопасность',
}

export function getVisibleAdminNavigation(roles: readonly string[]): AdminNavigationItem[] {
  return adminNavigation.filter((item) => {
    if (item.id === 'staff' || item.id === 'lessons' || item.id === 'docx-import') return roles.includes('administrator')
    if (item.id === 'dialogs' || item.id === 'telegram') return roles.includes('curator') || roles.includes('administrator')
    if (item.id === 'security') return true
    return true
  })
}

export function getInitialAdminLocation(search = window.location.search): { page: AdminPage; conversationID: number | null } {
  const params = new URLSearchParams(search)
  const page = params.get('page')
  const conversationID = Number(params.get('conversation_id'))
  return {
    page: page === 'dialogs' || page === 'telegram' || page === 'security' ? page : 'overview',
    conversationID: Number.isSafeInteger(conversationID) && conversationID > 0 ? conversationID : null,
  }
}

export function syncAdminLocation(page: AdminPage, conversationID?: number | null): {
  initialConversationID?: number | null
  clearConversationDraft: boolean
} {
  const url = new URL(window.location.href)
  let initialConversationID: number | null | undefined
  if (page === 'dialogs') {
    url.searchParams.set('page', 'dialogs')
    if (conversationID && conversationID > 0) {
      url.searchParams.set('conversation_id', String(conversationID))
      initialConversationID = conversationID
    } else if (conversationID === null) {
      url.searchParams.delete('conversation_id')
      initialConversationID = null
    }
  } else {
    if (page === 'security' || page === 'telegram') url.searchParams.set('page', page)
    else url.searchParams.delete('page')
    url.searchParams.delete('conversation_id')
    initialConversationID = null
  }
  window.history.replaceState({}, '', url.toString())
  return { initialConversationID, clearConversationDraft: page !== 'dialogs' }
}
