import { useEffect, useState } from 'react'
import { NavLink, Outlet, useNavigate } from 'react-router-dom'
import { api } from '../api'

const nav = [
  { to: '/', label: '概览', end: true },
  { to: '/tasks', label: '任务' },
  { to: '/repos', label: '仓库' },
  { to: '/endpoints', label: '端点' },
  { to: '/runs', label: '运行记录' },
  { to: '/browse', label: '浏览' },
  { to: '/notify', label: '通知' },
]

export function Layout() {
  const navigate = useNavigate()
  const [ready, setReady] = useState(false)

  // 用一次受保护请求探测登录态；401 由 api.ts 统一跳转到登录页
  useEffect(() => {
    api.listTasks().catch(() => {}).finally(() => setReady(true))
  }, [])

  async function logout() {
    await api.logout()
    navigate('/login')
  }

  return (
    <div className="flex min-h-screen bg-gray-50 text-gray-800">
      <aside className="flex w-48 shrink-0 flex-col border-r border-gray-200 bg-white p-3">
        <div className="mb-4 px-2 text-base font-semibold text-gray-900">wind-filesync</div>
        <nav className="flex flex-1 flex-col gap-1">
          {nav.map((n) => (
            <NavLink
              key={n.to}
              to={n.to}
              end={n.end}
              className={({ isActive }) =>
                'rounded px-2 py-1.5 text-sm ' + (isActive ? 'bg-blue-50 font-medium text-blue-700' : 'text-gray-700 hover:bg-gray-100')
              }
            >
              {n.label}
            </NavLink>
          ))}
        </nav>
        <button onClick={logout} className="rounded px-2 py-1.5 text-left text-sm text-gray-500 hover:bg-gray-100">
          退出登录
        </button>
      </aside>
      <main className="flex-1 p-6">{ready ? <Outlet /> : null}</main>
    </div>
  )
}
