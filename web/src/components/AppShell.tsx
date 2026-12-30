import { AppShell as StarAppShell, SidebarAccount, TruncateText } from '@star/ui'
import { useEffect, useState } from 'react'
import { Outlet, useNavigate } from 'react-router-dom'
import { api } from '../api'
import { useInfo } from '../lib/queries'
import { Logo } from './Logo'
import { navGroups } from './nav'

/** 侧栏顶部：图标 + 名称 + 版本号（加载中不显示版本） */
function Brand() {
  const info = useInfo()
  return (
    <div className="min-w-0">
      <Logo />
      {info.data?.version && (
        <TruncateText className="mt-1 truncate pl-[42px] text-xs text-muted">{info.data.version}</TruncateText>
      )}
    </div>
  )
}

export function AppShell() {
  const navigate = useNavigate()
  const [ready, setReady] = useState(false)
  const [leaving, setLeaving] = useState(false)

  // 用一次受保护请求探测登录态；401 由 api.ts 统一跳转到登录页
  useEffect(() => {
    api.listTasks().catch(() => {}).finally(() => setReady(true))
  }, [])

  async function logout() {
    setLeaving(true)
    try {
      await api.logout()
      navigate('/login')
    } finally {
      setLeaving(false)
    }
  }

  return (
    <StarAppShell
      brand={<Brand />}
      nav={navGroups}
      // 本应用只有一个管理员账号，没有用户名可显示
      sidebarFooter={
        <SidebarAccount username="管理员" onLogout={() => void logout()} pending={leaving} confirmBody="确定退出登录？" />
      }
    >
      <div className="p-4 md:p-6">{ready ? <Outlet /> : null}</div>
    </StarAppShell>
  )
}
