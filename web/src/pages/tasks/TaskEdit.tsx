import { useQueryClient } from '@tanstack/react-query'
import { Loader2 } from 'lucide-react'
import { useId, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { toast } from 'sonner'
import { api, type Task } from '../../api'
import { Badge } from '../../components/ui/badge'
import { Button } from '../../components/ui/button'
import { Field } from '../../components/ui/field'
import { Input } from '../../components/ui/input'
import { Label } from '../../components/ui/label'
import { Switch } from '../../components/ui/switch'
import { qk, useEndpoints, useRepos, useTasks } from '../../lib/queries'
import { AdvancedSection } from './sections/AdvancedSection'
import { SectionCard } from './sections/controls'
import { ScheduleSection } from './sections/ScheduleSection'
import { SourceSection } from './sections/SourceSection'
import { MirrorTargets } from './sections/TargetSection'
import {
  buildTaskInput,
  endpointLabel,
  isAdvancedValid,
  isMirrorTargetsValid,
  isScheduleValid,
  isSourceValid,
  stateFromTask,
  type WizardState,
} from './wizardModel'

/** 编辑任务：与向导相同的分组纵向排列，模式不可更改 */
export function TaskEdit() {
  const { id } = useParams()
  const tasks = useTasks()
  if (tasks.isPending) return <p className="text-sm text-muted">加载中…</p>
  if (tasks.error) {
    return (
      <p role="alert" className="text-sm text-danger">
        加载失败：{tasks.error.message}
      </p>
    )
  }
  const task = tasks.data.find((t) => t.id === id)
  if (!task) {
    return (
      <div className="flex flex-col items-start gap-2 text-sm">
        <p className="text-muted">任务不存在或已被删除</p>
        <Link to="/tasks" className="text-accent hover:underline">
          返回任务列表
        </Link>
      </div>
    )
  }
  // 以任务 id 为 key：只在首次进入时用服务端数据初始化表单，后台刷新不覆盖正在编辑的内容
  return <EditForm key={task.id} task={task} />
}

function EditForm({ task }: { task: Task }) {
  const navigate = useNavigate()
  const qc = useQueryClient()
  const endpoints = useEndpoints()
  const repos = useRepos()
  const enabledId = useId()
  const [s, setS] = useState<WizardState>(() => stateFromTask(task))
  const [remote, setRemote] = useState(task.sourceEndpointId !== '')
  const [enabled, setEnabled] = useState(task.enabled)
  const [repoIds, setRepoIds] = useState<string[]>(task.targetRepoIds ?? [])
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const patch = (p: Partial<WizardState>) => setS((prev) => ({ ...prev, ...p }))
  const backup = s.mode === 'backup'

  const valid =
    s.name.trim() !== '' &&
    isSourceValid(s, remote) &&
    isAdvancedValid(s) &&
    isScheduleValid(s.schedule) &&
    (backup ? repoIds.length > 0 : isMirrorTargetsValid(s))

  async function save() {
    setSaving(true)
    setError(null)
    try {
      const input = { ...buildTaskInput(s, null), enabled }
      if (backup) input.targetRepoIds = repoIds
      await api.updateTask(task.id, input)
      void qc.invalidateQueries({ queryKey: qk.tasks })
      void qc.invalidateQueries({ queryKey: qk.status })
      toast.success(`已保存任务「${s.name.trim()}」`)
      navigate('/tasks')
    } catch (e) {
      setError((e as Error).message)
    } finally {
      setSaving(false)
    }
  }

  function toggleRepo(id: string) {
    setRepoIds(repoIds.includes(id) ? repoIds.filter((x) => x !== id) : [...repoIds, id])
  }

  const endpointList = endpoints.data ?? []

  return (
    <div className="mx-auto flex max-w-3xl flex-col gap-4">
      <h1 className="text-lg font-semibold">编辑任务</h1>

      <SectionCard title="基本">
        <div className="grid gap-3 sm:grid-cols-[minmax(0,1fr)_auto] sm:items-end">
          <Field label="任务名称">
            <Input value={s.name} onChange={(e) => patch({ name: e.target.value })} />
          </Field>
          <div className="flex h-8 items-center gap-2">
            <Switch id={enabledId} checked={enabled} onCheckedChange={setEnabled} />
            <Label htmlFor={enabledId}>启用</Label>
          </div>
        </div>
        <div className="flex items-center gap-2 text-sm">
          <span className="text-muted">类型</span>
          <Badge tone="accent">{backup ? '备份' : '镜像'}</Badge>
          <span className="text-xs text-muted">类型不能更改；需要另一种类型请新建任务</span>
        </div>
      </SectionCard>

      <SectionCard title="源">
        <SourceSection source={s.source} onChange={(source) => patch({ source })} remote={remote} onRemoteChange={setRemote} />
      </SectionCard>

      <SectionCard
        title="目标"
        description={backup ? '备份库位置不可更改；如需备份到其他位置，请新建任务，向导将创建或连接备份库。' : '目标目录会与源保持一致。'}
      >
        {backup ? (
          (repos.data ?? []).length === 0 ? (
            <p className="text-sm text-muted">{repos.isPending ? '加载中…' : '暂无备份库'}</p>
          ) : (
            <ul className="flex flex-col gap-1.5">
              {(repos.data ?? []).map((r) => (
                <li key={r.id}>
                  <label className="flex items-center gap-2 text-sm">
                    <input
                      type="checkbox"
                      className="size-4 accent-[var(--accent)]"
                      checked={repoIds.includes(r.id)}
                      onChange={() => toggleRepo(r.id)}
                    />
                    <span>{r.name}</span>
                    <span className="text-xs text-muted">
                      {endpointLabel(endpointList, r.endpointId)} <span className="font-mono">/{r.subPath}</span>
                    </span>
                  </label>
                </li>
              ))}
            </ul>
          )
        ) : (
          <MirrorTargets targets={s.mirrorTargets} onChange={(mirrorTargets) => patch({ mirrorTargets })} />
        )}
      </SectionCard>

      <SectionCard title="运行计划">
        <ScheduleSection
          schedule={s.schedule}
          onScheduleChange={(schedule) => patch({ schedule })}
          watch={s.watch}
          onWatchChange={(watch) => patch({ watch })}
          localSource={!remote}
        />
      </SectionCard>

      <SectionCard title="高级选项">
        <AdvancedSection state={s} onChange={patch} />
      </SectionCard>

      {error && (
        <p role="alert" className="rounded-sm bg-danger-soft px-3 py-2 text-sm text-danger">
          {error}
        </p>
      )}

      <div className="flex justify-end gap-2">
        <Button onClick={() => navigate('/tasks')}>取消</Button>
        <Button variant="primary" disabled={!valid || saving} onClick={save}>
          {saving && <Loader2 className="size-4 motion-safe:animate-spin" />}
          保存
        </Button>
      </div>
    </div>
  )
}
