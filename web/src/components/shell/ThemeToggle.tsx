import { Monitor, Moon, Sun } from 'lucide-react'
import { useState } from 'react'
import { getTheme, setTheme, type Theme } from '../../lib/theme'
import { Button } from '../ui/button'

const NEXT: Record<Theme, Theme> = { system: 'light', light: 'dark', dark: 'system' }
const META: Record<Theme, { icon: typeof Sun; label: string }> = {
  system: { icon: Monitor, label: '跟随系统' },
  light: { icon: Sun, label: '浅色' },
  dark: { icon: Moon, label: '深色' },
}

/** 在 跟随系统 → 浅色 → 深色 之间循环 */
export function ThemeToggle({ className }: { className?: string }) {
  const [theme, setThemeState] = useState<Theme>(getTheme)
  function next() {
    const n = NEXT[theme]
    setTheme(n)
    setThemeState(n)
  }
  const { icon: Icon, label } = META[theme]
  return (
    <Button variant="ghost" size="icon" className={className} aria-label="切换主题" title={`主题：${label}（点击切换到${META[NEXT[theme]].label}）`} onClick={next}>
      <Icon className="size-4" />
    </Button>
  )
}
