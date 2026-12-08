import { useState } from 'react'
import type { Repo, Retention, Schedule, Task, TaskInput } from '../api'
import { ScheduleEditor } from './ScheduleEditor'
import { btnCls, ErrorBox, Field, inputCls, primaryBtnCls } from './ui'

const defaultRetention: Retention = { keepLatest: 10, keepDaily: 7, keepWeekly: 4, keepMonthly: 12 }
const retentionFields: { key: keyof Retention; label: string }[] = [
  { key: 'keepLatest', label: '保留最近 N 个' },
  { key: 'keepDaily', label: '保留每日 N 个' },
  { key: 'keepWeekly', label: '保留每周 N 个' },
  { key: 'keepMonthly', label: '保留每月 N 个' },
]

export function TaskForm({
  initial,
  repos,
  onSubmit,
  onCancel,
  error,
}: {
  initial?: Task
  repos: Repo[]
  onSubmit: (t: TaskInput) => void
  onCancel: () => void
  error?: string | null
}) {
  const [name, setName] = useState(initial?.name ?? '')
  const [sourcePath, setSourcePath] = useState(initial?.sourcePath ?? '')
  const [targets, setTargets] = useState<string[]>(initial?.targetRepoIds ?? [])
  const [schedule, setSchedule] = useState<Schedule>(initial?.schedule ?? { kind: 'manual' })
  const [excludes, setExcludes] = useState((initial?.excludes ?? []).join('\n'))
  const [retain, setRetain] = useState(initial?.retention != null)
  const [retention, setRetention] = useState<Retention>(initial?.retention ?? defaultRetention)
  const [enabled, setEnabled] = useState(initial?.enabled ?? true)

  function toggleTarget(id: string) {
    setTargets(targets.includes(id) ? targets.filter((t) => t !== id) : [...targets, id])
  }

  function submit(ev: React.FormEvent) {
    ev.preventDefault()
    onSubmit({
      name: name.trim(),
      sourcePath: sourcePath.trim(),
      targetRepoIds: targets,
      schedule,
      excludes: excludes
        .split('\n')
        .map((l) => l.trim())
        .filter(Boolean),
      retention: retain ? retention : null,
      enabled,
    })
  }

  return (
    <form onSubmit={submit} className="max-w-xl rounded border border-gray-200 bg-white p-4">
      <ErrorBox message={error ?? null} />
      <Field label="名称" htmlFor="task-name">
        <input id="task-name" required className={inputCls} value={name} onChange={(e) => setName(e.target.value)} />
      </Field>
      <Field label="源路径" htmlFor="task-src" hint="服务器上的绝对路径">
        <input id="task-src" required className={inputCls} value={sourcePath} onChange={(e) => setSourcePath(e.target.value)} />
      </Field>
      <Field label="目标仓库">
        {repos.length === 0 && <p className="text-sm text-gray-500">暂无仓库，请先到「仓库」页创建</p>}
        {repos.map((r) => (
          <label key={r.id} className="mb-1 flex items-center gap-2 text-sm">
            <input type="checkbox" checked={targets.includes(r.id)} onChange={() => toggleTarget(r.id)} />
            {r.name}
          </label>
        ))}
      </Field>
      <Field label="调度">
        <ScheduleEditor value={schedule} onChange={setSchedule} />
      </Field>
      <Field label="排除规则" htmlFor="task-ex" hint="每行一条">
        <textarea id="task-ex" rows={4} className={inputCls + ' font-mono'} value={excludes} onChange={(e) => setExcludes(e.target.value)} />
      </Field>
      <div className="mb-3">
        <label className="flex items-center gap-2 text-sm font-medium text-gray-700">
          <input type="checkbox" checked={retain} onChange={(e) => setRetain(e.target.checked)} />
          启用保留策略
        </label>
        {!retain && <p className="mt-1 text-xs text-gray-500">未启用时永久保留所有快照</p>}
        {retain && (
          <div className="mt-2 grid grid-cols-2 gap-2">
            {retentionFields.map((f) => (
              <Field key={f.key} label={f.label} htmlFor={`ret-${f.key}`}>
                <input
                  id={`ret-${f.key}`}
                  type="number"
                  min={0}
                  className={inputCls}
                  value={retention[f.key]}
                  onChange={(e) => setRetention({ ...retention, [f.key]: Number(e.target.value) })}
                />
              </Field>
            ))}
          </div>
        )}
      </div>
      <label className="mb-4 flex items-center gap-2 text-sm">
        <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />
        启用任务
      </label>
      <div className="flex gap-2">
        <button type="submit" className={primaryBtnCls}>
          保存
        </button>
        <button type="button" className={btnCls} onClick={onCancel}>
          取消
        </button>
      </div>
    </form>
  )
}
