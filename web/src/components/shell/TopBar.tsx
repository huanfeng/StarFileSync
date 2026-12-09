import { Menu } from 'lucide-react'
import { Button } from '../ui/button'

/** 仅窄屏显示：菜单按钮 + 当前页标题 */
export function TopBar({ title, onMenu }: { title: string; onMenu: () => void }) {
  return (
    <header className="flex h-11 items-center gap-2 border-b border-border bg-surface px-3 md:hidden">
      <Button variant="ghost" size="icon" aria-label="打开菜单" onClick={onMenu}>
        <Menu className="size-4" />
      </Button>
      <h1 className="text-sm font-semibold">{title}</h1>
    </header>
  )
}
