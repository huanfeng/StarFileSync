import { Archive, Copy, type LucideIcon } from 'lucide-react'
import { cn } from '../../../lib/cn'

const modes: { value: 'backup' | 'mirror'; title: string; desc: string; icon: LucideIcon }[] = [
  {
    value: 'backup',
    title: '备份',
    desc: '把源加密存进备份库，保留多个历史版本，可以随时浏览和恢复旧版本。',
    icon: Archive,
  },
  {
    value: 'mirror',
    title: '镜像',
    desc: '让目标目录与源保持一模一样，包括删除目标里多余的文件；只保留最新状态。',
    icon: Copy,
  },
]

/** 第 1 步：做什么 */
export function ModeStep({ value, onChange }: { value: 'backup' | 'mirror'; onChange(v: 'backup' | 'mirror'): void }) {
  return (
    <div role="radiogroup" aria-label="任务类型" className="grid gap-3 sm:grid-cols-2">
      {modes.map((m) => {
        const Icon = m.icon
        const on = value === m.value
        return (
          <button
            key={m.value}
            type="button"
            role="radio"
            aria-checked={on}
            onClick={() => onChange(m.value)}
            className={cn(
              'flex flex-col gap-2 rounded-md border p-4 text-left transition-colors',
              on ? 'border-accent bg-accent-soft' : 'border-border bg-surface hover:bg-surface-hover',
            )}
          >
            <span className="flex items-center gap-2 text-sm font-semibold">
              <Icon className={cn('size-4', on ? 'text-accent' : 'text-muted')} />
              {m.title}
            </span>
            <span className="text-xs leading-relaxed text-muted">{m.desc}</span>
          </button>
        )
      })}
    </div>
  )
}
