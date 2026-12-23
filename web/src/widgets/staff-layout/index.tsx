import type { ReactNode } from 'react'
import type { StaffIdentity } from '@/entities/staff'
import { Icon, type IconName } from '@/shared/ui/icon'

type NavigationItem = { id: string; label: string; icon: IconName }
type StaffLayoutProps = {
  staff: StaffIdentity
  activePage: string
  pageTitles: Partial<Record<string, string>>
  navigation: NavigationItem[]
  isAdministrator: boolean
  sidebarOpen: boolean
  searchTerm: string
  logoutBusy: boolean
  onCloseSidebar: () => void
  onOpenSidebar: () => void
  onNavigate: (page: string) => void
  onSearchTermChange: (value: string) => void
  onLogout: () => void
  children: ReactNode
}

export function StaffLayout({ staff, activePage, pageTitles, navigation, isAdministrator, sidebarOpen, searchTerm, logoutBusy, onCloseSidebar, onOpenSidebar, onNavigate, onSearchTermChange, onLogout, children }: StaffLayoutProps) {
  const mobileNavigation = navigation.filter((item) => item.id === 'overview' || item.id === 'courses' || item.id === 'students')
  const hasMoreActive = !(['overview', 'courses', 'students'] as string[]).includes(activePage)
  const avatarLetter = (staff.display_name || staff.email).trim().slice(0, 1).toLocaleUpperCase('ru-RU')

  return <div className="app-shell">
    {sidebarOpen && <button className="sidebar-backdrop" aria-label="Закрыть меню" onClick={onCloseSidebar} />}
    <aside className={'sidebar' + (sidebarOpen ? ' sidebar--open' : '')}>
      <div className="brand"><div className="brand-mark" aria-hidden="true"><span /><span /><span /></div><div className="brand-copy"><strong>Слово</strong><span>ОБУЧАЮЩАЯ ПЛАТФОРМА</span></div><button className="icon-button sidebar-close" aria-label="Закрыть меню" onClick={onCloseSidebar}><Icon name="x" /></button></div>
      <div className="workspace-switcher"><div className="workspace-avatar">С</div><div className="workspace-copy"><span>Рабочее пространство</span><strong>Библейская платформа</strong></div><span className="workspace-chevron"><Icon name="chevron" size={15} /></span></div>
      <nav className="primary-nav" aria-label="Основная навигация"><p className="nav-caption">МЕНЮ</p>{navigation.map((item) => <button key={item.id} className={'nav-item' + (activePage === item.id ? ' nav-item--active' : '')} aria-current={activePage === item.id ? 'page' : undefined} onClick={() => onNavigate(item.id)}><Icon name={item.icon} /><span>{item.label}</span></button>)}</nav>
      <div className="sidebar-spacer" />
      {isAdministrator && <div className="help-card"><strong>Работа с курсами</strong><p>Создайте категорию и курс, добавьте уроки и опубликуйте их одной кнопкой.</p><button onClick={() => onNavigate('docx-import')}>Управление курсами <Icon name="chevron" size={14} /></button></div>}
      <div className="sidebar-user"><div className="avatar avatar--dark">{avatarLetter}</div><div className="sidebar-user-copy"><strong>{staff.display_name || staff.email}</strong><span>{staff.email}</span></div></div>
    </aside>
    <main className="main-area">
      <header className="topbar">
        <div className="topbar-left"><button className="icon-button mobile-menu" aria-label="Открыть меню" onClick={onOpenSidebar}><Icon name="menu" /></button><div className="breadcrumbs"><span>Рабочее пространство</span><Icon name="chevron" size={14} /><strong>{pageTitles[activePage]}</strong></div></div>
        <div className="topbar-actions">
          <label className="search-box"><Icon name="search" size={17} /><input value={searchTerm} onChange={(event) => onSearchTermChange(event.target.value)} placeholder={isAdministrator ? "Поиск по курсам и урокам" : "Поиск по курсам"} aria-label={isAdministrator ? "Поиск по курсам и урокам" : "Поиск по курсам"} /></label>
          <span className="topbar-divider" />
          <div className="topbar-user"><div className="avatar avatar--dark">{avatarLetter}</div><div><strong>{staff.display_name || staff.email}</strong><span>{staff.email}</span></div></div>
          <button className="secondary-button auth-logout" type="button" onClick={onLogout} disabled={logoutBusy}><Icon name="logout" size={15} />{logoutBusy ? 'Выходим…' : 'Выйти'}</button>
        </div>
      </header>
      {children}
    </main>
    <nav className="mobile-nav" aria-label="Быстрая навигация">
      {mobileNavigation.map((item) => <button key={item.id} className={'mobile-nav-item' + (activePage === item.id ? ' mobile-nav-item--active' : '')}
        aria-current={activePage === item.id ? 'page' : undefined} onClick={() => onNavigate(item.id)}>
        <Icon name={item.icon} size={19} /><span>{item.label}</span>
      </button>)}
      <button className={'mobile-nav-item' + (hasMoreActive ? ' mobile-nav-item--active' : '')} type="button" aria-label="Открыть все разделы" aria-expanded={sidebarOpen} onClick={onOpenSidebar}>
        <Icon name="menu" size={19} /><span>Ещё</span>
      </button>
    </nav>
  </div>
}
