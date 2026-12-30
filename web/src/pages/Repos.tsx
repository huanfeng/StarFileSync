import { useQueryClient } from '@tanstack/react-query'
import { Download, Link2, ShieldCheck, Unplug } from 'lucide-react'
import { useState } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { toast } from 'sonner'
import { Badge, Button, Card, Tooltip, TopBar, useConfirm } from '@star/ui'
import { api, type Repo, type RepoInput } from '../api'
import { RepoForm } from '../components/RepoForm'
import { formatTime } from '../components/format'
import { qk, useEndpoints, useRepos } from '../lib/queries'

export function Repos() {
  const qc = useQueryClient()
  const navigate = useNavigate()
  const { confirm: ask, confirmNode } = useConfirm()
  const repos = useRepos()
  const endpoints = useEndpoints()
  const [adding, setAdding] = useState(false)
  const [busy, setBusy] = useState(false)
  const [formErr, setFormErr] = useState<string | null>(null)

  async function submitRepo(input: RepoInput) {
    setFormErr(null)
    setBusy(true)
    try {
      await api.createRepo(input)
      setAdding(false)
      toast.success(`${input.mode === 'create' ? '已新建' : '已连接'}备份库「${input.name}」`)
      await qc.invalidateQueries({ queryKey: qk.repos })
    } catch (e) {
      setFormErr((e as Error).message)
    } finally {
      setBusy(false)
    }
  }

  async function remove(r: Repo) {
    const ok = await ask({
      title: `断开备份库「${r.name}」？`,
      body: '只断开本机与它的连接，存储位置上的数据不会被删除。',
      confirmLabel: '断开',
      danger: true,
    })
    if (!ok) return
    try {
      await api.deleteRepo(r.id)
      toast.success(`已断开「${r.name}」`)
      await qc.invalidateQueries({ queryKey: qk.repos })
    } catch (e) {
      toast.error(`无法断开「${r.name}」：${(e as Error).message}`)
    }
  }

  async function verify(r: Repo) {
    try {
      await api.verifyRepo(r.id)
      toast.success(`已开始校验「${r.name}」，数据较多时需要一段时间`)
      await qc.invalidateQueries({ queryKey: qk.repos })
    } catch (e) {
      toast.error(`无法校验「${r.name}」：${(e as Error).message}`)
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
      toast.error(`导出恢复信息失败：${(e as Error).message}`)
    }
  }

  const epName = (id: string) => endpoints.data?.find((e) => e.id === id)?.name ?? id
  const list = repos.data ?? []
  const loadError = repos.error ?? endpoints.error

  return (
    <div className="flex flex-col gap-4">
      <TopBar title="备份库" />
      {confirmNode}
      <div className="flex items-center justify-between gap-x-4 gap-y-3 max-sm:flex-col max-sm:items-start">
        <p className="text-sm text-muted">
          备份库是存储位置上加密、去重、保留多个版本的备份数据。新建备份任务时会自动创建；这里可以新建备份库，或连接已有的备份库。
        </p>
        <Button
          variant="primary"
          onClick={() => {
            setFormErr(null)
            setAdding(true)
          }}
        >
          <Link2 className="size-4" />
          新建 / 连接备份库
        </Button>
      </div>
      {loadError && (
        <div role="alert" className="rounded-xl bg-danger-soft px-3 py-2 text-sm text-danger">
          加载失败：{loadError.message}
        </div>
      )}
      {repos.isPending ? (
        <p className="text-sm text-muted">加载中…</p>
      ) : list.length === 0 ? (
        <Card className="p-8 text-center text-sm text-muted">暂无备份库</Card>
      ) : (
        <Card className="overflow-x-auto">
          <table className="w-full whitespace-nowrap text-sm">
            <thead className="border-b border-border text-left text-xs text-muted">
              <tr>
                <th className="px-3 py-2 font-medium">名称</th>
                <th className="px-3 py-2 font-medium">存储位置</th>
                <th className="px-3 py-2 font-medium">子路径</th>
                <th className="px-3 py-2 font-medium">完整性校验</th>
                <th className="px-3 py-2" />
              </tr>
            </thead>
            <tbody>
              {list.map((r) => (
                <tr
                  key={r.id}
                  className="cursor-pointer border-b border-border last:border-0 hover:bg-surface-hover"
                  onClick={(e) => {
                    // 点行内按钮/链接时由它们自己处理
                    if (!(e.target as HTMLElement).closest('a,button')) navigate(`/repos/${encodeURIComponent(r.id)}`)
                  }}
                >
                  <td className="px-3 py-2">
                    <Link to={`/repos/${encodeURIComponent(r.id)}`} className="font-medium hover:text-accent hover:underline">
                      {r.name}
                    </Link>
                    {r.retentionWarning && (
                      <Tooltip content="用 kopia CLI 创建或修改过全局策略的备份库可能如此；其他来源的版本会按全局策略过期">
                        <Badge tone="warning" className="ml-2 whitespace-normal rounded-xl">
                          该备份库的全局保留策略不是永久保留；starfilesync 任务仍按任务设置保留
                        </Badge>
                      </Tooltip>
                    )}
                  </td>
                  <td className="px-3 py-2">{epName(r.endpointId)}</td>
                  <td className="px-3 py-2 font-mono text-xs">{r.subPath || '/'}</td>
                  <td className="px-3 py-2 text-xs">
                    <VerifyState repo={r} />
                  </td>
                  <td className="px-3 py-2">
                    <div className="flex justify-end gap-2">
                      <Button size="sm" disabled={r.busy} onClick={() => verify(r)}>
                        <ShieldCheck className="size-3.5" />
                        立即校验
                      </Button>
                      <Button size="sm" onClick={() => exportRecovery(r)}>
                        <Download className="size-3.5" />
                        导出恢复信息
                      </Button>
                      <Button size="sm" onClick={() => remove(r)}>
                        <Unplug className="size-3.5" />
                        断开
                      </Button>
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </Card>
      )}
      <RepoForm
        open={adding}
        onOpenChange={setAdding}
        endpoints={endpoints.data ?? []}
        onSubmit={submitRepo}
        error={formErr}
        busy={busy}
      />
    </div>
  )
}

/** 最近一次完整性校验的结果；悬停看详情 */
function VerifyState({ repo }: { repo: Repo }) {
  if (repo.busy) return <Badge tone="accent">维护或校验中…</Badge>
  const v = repo.lastVerify
  if (!v) return <span className="text-muted">{repo.maintainer ? '尚未校验，每周自动进行' : '尚未校验'}</span>
  return (
    <Tooltip content={v.message}>
      <span className="inline-flex items-center gap-1.5 whitespace-nowrap">
        <Badge tone={v.ok ? 'success' : 'danger'}>{v.ok ? '通过' : '未通过'}</Badge>
        <span className="text-muted">{formatTime(v.at)}</span>
      </span>
    </Tooltip>
  )
}
