import { useQuery } from '@tanstack/react-query'
import { Download, RotateCcw } from 'lucide-react'
import { useState } from 'react'
import { api, fileUrl, zipUrl, type Snapshot } from '../../api'
import { formatBytes, formatTime } from '../../components/format'
import { Button } from '../../components/ui/button'
import { Card } from '../../components/ui/card'
import { ErrorBar } from './ErrorBar'
import { RestoreDialog } from './RestoreDialog'

const PAGE = 200

const linkCls = 'text-accent hover:underline'

export function FileBrowser({ repoId, snap }: { repoId: string; snap: Snapshot }) {
  const [path, setPath] = useState('')
  const [offset, setOffset] = useState(0)
  const [restorePath, setRestorePath] = useState<string | null>(null)
  const ls = useQuery({
    queryKey: ['ls', repoId, snap.id, path, offset],
    queryFn: () => api.lsSnapshot(repoId, snap.id, path, offset, PAGE),
  })

  function enter(p: string) {
    setPath(p)
    setOffset(0)
  }
  const entries = ls.data?.entries ?? []
  const total = ls.data?.total ?? 0
  const join = (name: string) => (path ? `${path}/${name}` : name)
  const parts = path ? path.split('/') : []
  const pages = Math.max(1, Math.ceil(total / PAGE))

  return (
    <div className="flex flex-col gap-3">
      <ErrorBar message={ls.error?.message} />
      <nav aria-label="路径" className="flex flex-wrap items-center gap-1 text-sm">
        <button className={linkCls} onClick={() => enter('')}>
          根目录
        </button>
        {parts.map((p, i) => (
          <span key={i} className="flex items-center gap-1">
            <span className="text-muted">/</span>
            <button className={linkCls} onClick={() => enter(parts.slice(0, i + 1).join('/'))}>
              {p}
            </button>
          </span>
        ))}
        <span className="ml-auto flex gap-2">
          <Button size="sm" asChild>
            <a href={zipUrl(repoId, snap.id, path)}>
              <Download className="size-3.5" />
              打包下载当前目录
            </a>
          </Button>
          <Button size="sm" onClick={() => setRestorePath(path)}>
            <RotateCcw className="size-3.5" />
            恢复当前目录到…
          </Button>
        </span>
      </nav>
      <Card className="overflow-x-auto">
        <table className="w-full text-sm">
          <thead className="border-b border-border text-left text-xs text-muted">
            <tr>
              <th className="px-3 py-2 font-medium">名称</th>
              <th className="px-3 py-2 font-medium">大小</th>
              <th className="px-3 py-2 font-medium">修改时间</th>
              <th className="px-3 py-2" />
            </tr>
          </thead>
          <tbody>
            {entries.map((e) => (
              <tr key={e.name} className="border-b border-border last:border-0 hover:bg-surface-hover">
                <td className="px-3 py-1.5">
                  {e.dir ? (
                    <button className={linkCls} onClick={() => enter(join(e.name))}>
                      {e.name}/
                    </button>
                  ) : (
                    e.name
                  )}
                </td>
                <td className="px-3 py-1.5">{e.dir ? '-' : formatBytes(e.size)}</td>
                <td className="px-3 py-1.5">{formatTime(e.modTime)}</td>
                <td className="flex justify-end gap-3 px-3 py-1.5">
                  {e.dir ? (
                    <a className={linkCls} href={zipUrl(repoId, snap.id, join(e.name))}>
                      下载 zip
                    </a>
                  ) : (
                    <a className={linkCls} href={fileUrl(repoId, snap.id, join(e.name))}>
                      下载
                    </a>
                  )}
                  <button className={linkCls} onClick={() => setRestorePath(join(e.name))}>
                    恢复到…
                  </button>
                </td>
              </tr>
            ))}
            {!ls.isPending && entries.length === 0 && (
              <tr>
                <td colSpan={4} className="px-3 py-6 text-center text-muted">
                  目录为空
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </Card>
      {total > PAGE && (
        <div className="flex items-center gap-2 text-sm">
          <Button disabled={offset === 0} onClick={() => setOffset(offset - PAGE)}>
            上一页
          </Button>
          <span>
            第 {offset / PAGE + 1} / {pages} 页（共 {total} 项）
          </span>
          <Button disabled={offset + PAGE >= total} onClick={() => setOffset(offset + PAGE)}>
            下一页
          </Button>
        </div>
      )}
      {restorePath !== null && (
        <RestoreDialog repoId={repoId} snap={snap.id} path={restorePath} onClose={() => setRestorePath(null)} />
      )}
    </div>
  )
}
