import { useId } from 'react'
import type { Schedule } from '../../../api'
import { Input } from '../../../components/ui/input'
import { Label } from '../../../components/ui/label'
import { Switch } from '../../../components/ui/switch'
import { NativeSelect } from './controls'

const kinds: { kind: Schedule['kind']; label: string }[] = [
  { kind: 'manual', label: '手动' },
  { kind: 'daily', label: '每天' },
  { kind: 'weekly', label: '每周' },
  { kind: 'interval', label: '每 N 小时' },
  { kind: 'cron', label: '高级 cron' },
]
const weekdays = ['周日', '周一', '周二', '周三', '周四', '周五', '周六']

function defaults(kind: Schedule['kind']): Schedule {
  switch (kind) {
    case 'daily':
      return { kind, at: '04:00' }
    case 'weekly':
      return { kind, weekday: 0, at: '04:00' }
    case 'interval':
      return { kind, hours: 6 }
    case 'cron':
      return { kind, cron: '0 4 * * *' }
    default:
      return { kind: 'manual' }
  }
}

export function ScheduleEditor({ value, onChange }: { value: Schedule; onChange(s: Schedule): void }) {
  return (
    <div className="flex flex-wrap items-center gap-2">
      <NativeSelect
        aria-label="调度方式"
        className="w-auto"
        value={value.kind}
        onChange={(e) => onChange(defaults(e.target.value as Schedule['kind']))}
      >
        {kinds.map((k) => (
          <option key={k.kind} value={k.kind}>
            {k.label}
          </option>
        ))}
      </NativeSelect>
      {value.kind === 'weekly' && (
        <NativeSelect
          aria-label="星期"
          className="w-auto"
          value={value.weekday ?? 0}
          onChange={(e) => onChange({ ...value, weekday: Number(e.target.value) })}
        >
          {weekdays.map((w, i) => (
            <option key={i} value={i}>
              {w}
            </option>
          ))}
        </NativeSelect>
      )}
      {(value.kind === 'daily' || value.kind === 'weekly') && (
        <Input
          aria-label="时间"
          type="time"
          className="w-auto"
          value={value.at ?? '04:00'}
          onChange={(e) => onChange({ ...value, at: e.target.value })}
        />
      )}
      {value.kind === 'interval' && (
        <>
          <span className="text-sm text-muted">每</span>
          <Input
            aria-label="间隔小时数"
            type="number"
            min={1}
            className="w-20"
            value={value.hours ?? 1}
            onChange={(e) => onChange({ ...value, hours: Number(e.target.value) })}
          />
          <span className="text-sm text-muted">小时</span>
        </>
      )}
      {value.kind === 'cron' && (
        <Input
          aria-label="cron 表达式"
          className="w-56 font-mono"
          value={value.cron ?? ''}
          onChange={(e) => onChange({ ...value, cron: e.target.value })}
        />
      )}
    </div>
  )
}

export interface ScheduleSectionProps {
  schedule: Schedule
  onScheduleChange(s: Schedule): void
  watch: boolean
  onWatchChange(w: boolean): void
  /** 本机源才支持监听文件变化 */
  localSource: boolean
}

/** 第 4 步：什么时候跑 */
export function ScheduleSection({ schedule, onScheduleChange, watch, onWatchChange, localSource }: ScheduleSectionProps) {
  const watchId = useId()
  return (
    <div className="flex flex-col gap-3">
      <ScheduleEditor value={schedule} onChange={onScheduleChange} />
      {localSource ? (
        <div className="flex items-start gap-2">
          <Switch id={watchId} checked={watch} onCheckedChange={onWatchChange} className="mt-0.5" />
          <div>
            <Label htmlFor={watchId}>文件变化时自动运行</Label>
            <p className="text-xs text-muted">监听本机源目录，有改动时稍后自动运行一次；可与上面的计划同时使用</p>
          </div>
        </div>
      ) : (
        <p className="text-xs text-muted">源在存储位置上，不支持「文件变化时自动运行」。</p>
      )}
    </div>
  )
}
