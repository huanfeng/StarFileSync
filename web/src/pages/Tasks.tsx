import { useCallback, useEffect, useState } from 'react'
import { api, type Endpoint, type Repo, type Schedule, type Task, type TaskInput } from '../api'
import { TaskForm } from '../components/TaskForm'
import { btnCls, dangerBtnCls, ErrorBox, PageHeader, primaryBtnCls } from '../components/ui'

const weekdays = ['周日', '周一', '周二', '周三', '周四', '周五', '周六']

function describeSchedule(s: Schedule): string {
  switch (s.kind) {
    case 'daily':
      return `每天 ${s.at}`
    case 'weekly':
      return `每${weekdays[s.weekday ?? 0]} ${s.at}`
    case 'interval':
      return `每 ${s.hours} 小时`
    case 'cron':
      return `cron: ${s.cron}`
    default:
      return '手动'
  }
}

export function Tasks() {
  const [tasks, setTasks] = useState<Task[]>([])
  const [repos, setRepos] = useState<Repo[]>([])
  const [endpoints, setEndpoints] = useState<Endpoint[]>([])
  const [editing, setEditing] = useState<Task | 'new' | null>(null)
  const [err, setErr] = useState<string | null>(null)
  const [info, setInfo] = useState<string | null>(null)

  const load = useCallback(() => {
    Promise.all([api.listTasks(), api.listRepos(), api.listEndpoints()])
      .then(([t, r, e]) => {
        setTasks(t)
        setRepos(r)
        setEndpoints(e)
      })
      .catch((e) => setErr(e.message))
  }, [])
  useEffect(load, [load])

  async function save(input: TaskInput) {
    setErr(null)
    try {
      if (editing === 'new') await api.createTask(input)
      else if (editing) await api.updateTask(editing.id, input)
      setEditing(null)
      load()
    } catch (e) {
      setErr((e as Error).message)
    }
  }
  async function remove(t: Task) {
    if (!confirm(`删除任务「${t.name}」？`)) return
    try {
      await api.deleteTask(t.id)
      load()
    } catch (e) {
      setErr((e as Error).message)
    }
  }
  async function run(t: Task) {
    setErr(null)
    try {
      await api.runTask(t.id)
      setInfo(`已触发任务「${t.name}」`)
    } catch (e) {
      setErr((e as Error).message)
    }
  }

  const repoName = (id: string) => repos.find((r) => r.id === id)?.name ?? id
  const endpointName = (id: string) => endpoints.find((e) => e.id === id)?.name ?? id
  const sourceLabel = (t: Task) => (t.sourceEndpointId ? `${endpointName(t.sourceEndpointId)}:/${t.sourcePath}` : t.sourcePath)
  const targetLabel = (t: Task) =>
    t.mode === 'mirror'
      ? t.mirrorTargets.map((m) => `${endpointName(m.endpointId)}:/${m.subPath}`).join('、')
      : t.targetRepoIds.map(repoName).join('、')

  if (editing) {
    return (
      <>
        <PageHeader title={editing === 'new' ? '新建任务' : '编辑任务'} />
        <TaskForm
          key={editing === 'new' ? 'new' : editing.id}
          initial={editing === 'new' ? undefined : editing}
          repos={repos}
          endpoints={endpoints}
          onSubmit={save}
          onCancel={() => {
            setEditing(null)
            setErr(null)
          }}
          error={err}
        />
      </>
    )
  }
  return (
    <>
      <PageHeader
        title="任务"
        action={
          <button className={primaryBtnCls} onClick={() => setEditing('new')}>
            新建任务
          </button>
        }
      />
      <ErrorBox message={err} />
      {info && <p className="mb-3 text-sm text-green-700">{info}</p>}
      {tasks.length === 0 ? (
        <p className="text-sm text-gray-500">还没有任务</p>
      ) : (
        <table className="w-full rounded border border-gray-200 bg-white text-sm">
          <thead className="bg-gray-50 text-left text-gray-600">
            <tr>
              <th className="p-2">名称</th>
              <th className="p-2">模式</th>
              <th className="p-2">源路径</th>
              <th className="p-2">目标</th>
              <th className="p-2">调度</th>
              <th className="p-2">操作</th>
            </tr>
          </thead>
          <tbody>
            {tasks.map((t) => (
              <tr key={t.id} className="border-t border-gray-100">
                <td className="p-2">
                  {t.name}
                  {!t.enabled && <span className="ml-1 text-xs text-gray-400">（已停用）</span>}
                </td>
                <td className="p-2">{t.mode === 'mirror' ? '镜像' : '备份'}</td>
                <td className="p-2 font-mono">{sourceLabel(t)}</td>
                <td className="p-2">{targetLabel(t)}</td>
                <td className="p-2">{describeSchedule(t.schedule)}</td>
                <td className="p-2">
                  <div className="flex gap-2">
                    <button className={btnCls} onClick={() => run(t)}>
                      立即运行
                    </button>
                    <button className={btnCls} onClick={() => setEditing(t)}>
                      编辑
                    </button>
                    <button className={dangerBtnCls} onClick={() => remove(t)}>
                      删除
                    </button>
                  </div>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </>
  )
}
