import { Moon, Sun } from 'lucide-react'
import { useState } from 'react'
import { getTheme, setTheme } from '../../lib/theme'
import { Button } from '../ui/button'

/** 在浅色/深色间翻转；以 <html> 上实际的 dark 类为准（初始「跟随系统」时也能正确翻转） */
export function ThemeToggle({ className }: { className?: string }) {
  const [, setT] = useState(getTheme)
  const dark = document.documentElement.classList.contains('dark')
  function flip() {
    const n = dark ? 'light' : 'dark'
    setTheme(n)
    setT(n)
  }
  const Icon = dark ? Sun : Moon
  return (
    <Button variant="ghost" size="icon" className={className} aria-label="切换主题" title={dark ? '切换到浅色' : '切换到深色'} onClick={flip}>
      <Icon className="size-4" />
    </Button>
  )
}
