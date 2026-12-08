import type { Schedule } from '../api'
import { inputCls } from './ui'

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

export function ScheduleEditor({ value, onChange }: { value: Schedule; onChange: (s: Schedule) => void }) {
  return (
    <div className="flex flex-wrap items-center gap-2">
      <select
        aria-label="调度方式"
        className={inputCls + ' !w-auto'}
        value={value.kind}
        onChange={(e) => onChange(defaults(e.target.value as Schedule['kind']))}
      >
        {kinds.map((k) => (
          <option key={k.kind} value={k.kind}>
            {k.label}
          </option>
        ))}
      </select>
      {value.kind === 'weekly' && (
        <select
          aria-label="星期"
          className={inputCls + ' !w-auto'}
          value={value.weekday ?? 0}
          onChange={(e) => onChange({ ...value, weekday: Number(e.target.value) })}
        >
          {weekdays.map((w, i) => (
            <option key={i} value={i}>
              {w}
            </option>
          ))}
        </select>
      )}
      {(value.kind === 'daily' || value.kind === 'weekly') && (
        <input
          aria-label="时间"
          type="time"
          className={inputCls + ' !w-auto'}
          value={value.at ?? '04:00'}
          onChange={(e) => onChange({ ...value, at: e.target.value })}
        />
      )}
      {value.kind === 'interval' && (
        <>
          <span className="text-sm text-gray-600">每</span>
          <input
            aria-label="间隔小时数"
            type="number"
            min={1}
            className={inputCls + ' !w-20'}
            value={value.hours ?? 1}
            onChange={(e) => onChange({ ...value, hours: Number(e.target.value) })}
          />
          <span className="text-sm text-gray-600">小时</span>
        </>
      )}
      {value.kind === 'cron' && (
        <input
          aria-label="cron 表达式"
          className={inputCls + ' !w-56 font-mono'}
          value={value.cron ?? ''}
          onChange={(e) => onChange({ ...value, cron: e.target.value })}
        />
      )}
    </div>
  )
}
