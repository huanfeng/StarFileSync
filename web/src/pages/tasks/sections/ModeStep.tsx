import { cn } from '@star/ui'
import { Archive, Copy, type LucideIcon } from 'lucide-react'

const modes: { value: 'backup' | 'mirror'; title: string; desc: string; icon: LucideIcon }[] = [
  {
    value: 'backup',
    title: '备份',
    desc: '加密、去重后存入备份库，保留多个历史版本，可找回旧文件。备份库是专用格式，需在这里浏览和恢复。',
    icon: Archive,
  },
  {
    value: 'mirror',
    title: '镜像',
    desc: '目标里就是原样文件，用资源管理器可直接打开和复制，不加密、没有历史版本。目标与源保持一致，多余的文件会移入回收站，默认保留 30 天。',
    icon: Copy,
  },
]

/** 第 1 步：任务类型 */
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
              'flex flex-col gap-2 rounded-2xl border p-4 text-left transition-colors',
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
