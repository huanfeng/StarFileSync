import { LogOut } from 'lucide-react'
import { NavLink } from 'react-router-dom'
import { cn } from '../../lib/cn'
import { Button } from '../ui/button'
import { Logo } from './Logo'
import { navGroups } from './nav'
import { ThemeToggle } from './ThemeToggle'

/** 侧栏内容；桌面常驻侧栏与移动抽屉共用 */
export function Sidebar({ onNavigate, onLogout }: { onNavigate?: () => void; onLogout: () => void }) {
  return (
    <div className="flex h-full flex-col gap-3 p-3">
      <Logo />
      <nav aria-label="主导航" className="flex flex-1 flex-col gap-3 overflow-y-auto">
        {navGroups.map((g, i) => (
          <div key={g.title ?? i} className="flex flex-col gap-0.5">
            {g.title && (
              <div data-group-title className="px-2 pb-0.5 text-xs font-medium text-muted">
                {g.title}
              </div>
            )}
            {g.items.map((n) => (
              <NavLink
                key={n.to}
                to={n.to}
                end={n.end}
                onClick={onNavigate}
                className={({ isActive }) =>
                  cn(
                    'flex items-center gap-2 rounded-sm px-2 py-1.5 text-sm transition-colors',
                    isActive ? 'bg-accent-soft font-medium text-accent' : 'text-muted hover:bg-surface-hover hover:text-text',
                  )
                }
              >
                <n.icon className="size-4" />
                {n.label}
              </NavLink>
            ))}
          </div>
        ))}
      </nav>
      <div className="flex items-center justify-between border-t border-border pt-2">
        <ThemeToggle />
        <Button variant="ghost" size="sm" onClick={onLogout}>
          <LogOut className="size-4" />
          退出登录
        </Button>
      </div>
    </div>
  )
}
