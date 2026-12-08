import { useCallback, useEffect, useState } from 'react'
import { api, ApiError, type Endpoint, type Repo, type RepoInput } from '../api'
import { RepoForm } from '../components/RepoForm'
import { btnCls, dangerBtnCls, ErrorBox, PageHeader, primaryBtnCls } from '../components/ui'

export function Repos() {
  const [repos, setRepos] = useState<Repo[]>([])
  const [endpoints, setEndpoints] = useState<Endpoint[]>([])
  const [adding, setAdding] = useState(false)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState<string | null>(null)

  const load = useCallback(() => {
    Promise.all([api.listRepos(), api.listEndpoints()])
      .then(([r, e]) => {
        setRepos(r)
        setEndpoints(e)
      })
      .catch((e) => setErr(e.message))
  }, [])
  useEffect(load, [load])

  async function create(input: RepoInput) {
    setErr(null)
    setBusy(true)
    try {
      await api.createRepo(input)
      setAdding(false)
      load()
    } catch (e) {
      if (e instanceof ApiError && e.status === 409 && input.mode === 'create') {
        setErr('目标位置已有仓库，请改用“连接已有”')
      } else {
        setErr((e as Error).message)
      }
    } finally {
      setBusy(false)
    }
  }
  async function remove(r: Repo) {
    if (!confirm(`断开仓库「${r.name}」？远端数据不会被删除。`)) return
    try {
      await api.deleteRepo(r.id)
      load()
    } catch (e) {
      setErr((e as Error).message)
    }
  }
  async function exportRecovery(r: Repo) {
    try {
      const text = await api.repoRecovery(r.id)
      const url = URL.createObjectURL(new Blob([text], { type: 'text/plain;charset=utf-8' }))
      const a = document.createElement('a')
      a.href = url
      a.download = `recovery-${r.name}.txt`
      a.click()
      URL.revokeObjectURL(url)
    } catch (e) {
      setErr((e as Error).message)
    }
  }

  const epName = (id: string) => endpoints.find((e) => e.id === id)?.name ?? id

  if (adding) {
    return (
      <>
        <PageHeader title="添加仓库" />
        <RepoForm
          endpoints={endpoints}
          onSubmit={create}
          onCancel={() => {
            setAdding(false)
            setErr(null)
          }}
          error={err}
          busy={busy}
        />
      </>
    )
  }
  return (
    <>
      <PageHeader
        title="仓库"
        action={
          <button className={primaryBtnCls} onClick={() => setAdding(true)}>
            添加仓库
          </button>
        }
      />
      <ErrorBox message={err} />
      {repos.length === 0 ? (
        <p className="text-sm text-gray-500">还没有仓库</p>
      ) : (
        <table className="w-full rounded border border-gray-200 bg-white text-sm">
          <thead className="bg-gray-50 text-left text-gray-600">
            <tr>
              <th className="p-2">名称</th>
              <th className="p-2">端点</th>
              <th className="p-2">子路径</th>
              <th className="p-2">操作</th>
            </tr>
          </thead>
          <tbody>
            {repos.map((r) => (
              <tr key={r.id} className="border-t border-gray-100">
                <td className="p-2">
                  {r.name}
                  {r.retentionWarning && (
                    <span
                      className="ml-2 inline-block rounded bg-amber-100 px-1.5 py-0.5 text-xs text-amber-800"
                      title="用 kopia CLI 创建或修改过全局策略的仓库可能如此；其他来源的快照会按全局策略过期"
                    >
                      该仓库全局保留策略不是永久保留；wfs 任务仍按任务设置保留
                    </span>
                  )}
                </td>
                <td className="p-2">{epName(r.endpointId)}</td>
                <td className="p-2 font-mono">{r.subPath}</td>
                <td className="p-2">
                  <div className="flex gap-2">
                    <button className={btnCls} onClick={() => exportRecovery(r)}>
                      导出恢复信息
                    </button>
                    <button className={dangerBtnCls} onClick={() => remove(r)}>
                      断开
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
