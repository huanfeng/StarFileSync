import { useEffect, useState } from 'react'
import { Outlet, useLocation, useNavigate } from 'react-router-dom'
import { api } from '../../api'
import { useConfirm } from '../ui/confirm'
import { navItems } from './nav'
import { MobileDrawer } from './MobileDrawer'
import { Sidebar } from './Sidebar'
import { TopBar } from './TopBar'

function titleOf(pathname: string): string {
  const hit = navItems.find((n) => (n.end ? pathname === n.to : pathname === n.to || pathname.startsWith(n.to + '/')))
  return hit?.label ?? 'wind-filesync'
}

export function AppShell() {
  const navigate = useNavigate()
  const { pathname } = useLocation()
  const [ready, setReady] = useState(false)
  const [drawer, setDrawer] = useState(false)
  const confirm = useConfirm()

  // 用一次受保护请求探测登录态；401 由 api.ts 统一跳转到登录页
  useEffect(() => {
    api.listTasks().catch(() => {}).finally(() => setReady(true))
  }, [])

  async function logout() {
    if (!(await confirm({ title: '确定退出登录？', confirmText: '退出' }))) return
    await api.logout()
    navigate('/login')
  }

  return (
    <div className="flex min-h-screen bg-bg text-text">
      <aside className="sticky top-0 hidden h-screen w-52 shrink-0 border-r border-border bg-surface md:block">
        <Sidebar onLogout={logout} />
      </aside>
      <MobileDrawer open={drawer} onOpenChange={setDrawer}>
        <Sidebar onNavigate={() => setDrawer(false)} onLogout={logout} />
      </MobileDrawer>
      <div className="flex min-w-0 flex-1 flex-col">
        <TopBar title={titleOf(pathname)} onMenu={() => setDrawer(true)} />
        <main className="flex-1 p-4 md:p-6">{ready ? <Outlet /> : null}</main>
      </div>
    </div>
  )
}
