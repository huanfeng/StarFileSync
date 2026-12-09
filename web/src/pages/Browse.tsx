import { useEffect, useState } from 'react'
import { api, fileUrl, zipUrl, type DirEntry, type Repo, type RestoreResult, type Snapshot } from '../api'
import { formatBytes, formatTime } from '../components/format'
import { btnCls, ErrorBox, Field, inputCls, PageHeader, primaryBtnCls } from '../components/ui'

const PAGE = 200

function RestoreDialog({
  repoId,
  snap,
  path,
  onClose,
}: {
  repoId: string
  snap: string
  path: string
  onClose: () => void
}) {
  const [destDir, setDestDir] = useState('')
  const [overwrite, setOverwrite] = useState(false)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState<string | null>(null)
  const [result, setResult] = useState<RestoreResult | null>(null)

  async function submit() {
    setErr(null)
    setBusy(true)
    try {
      setResult(await api.restore(repoId, snap, { path, destDir, overwrite }))
    } catch (e) {
      setErr((e as Error).message)
    } finally {
      setBusy(false)
    }
  }

  return (
    <div role="dialog" aria-label="恢复到" className="fixed inset-0 z-10 flex items-center justify-center bg-black/30">
      <div className="w-full max-w-md rounded bg-white p-5 shadow">
        <h2 className="mb-3 text-lg font-semibold">恢复到…</h2>
        <p className="mb-3 break-all text-xs text-gray-500">源路径：/{path}</p>
        <ErrorBox message={err} />
        {result && (
          <div role="status" className="mb-3 rounded border border-green-200 bg-green-50 px-3 py-2 text-sm text-green-800">
            恢复完成：{result.files} 个文件，{result.dirs} 个目录，{formatBytes(result.bytes)}
          </div>
        )}
        <Field label="目标目录" htmlFor="restore-dest" hint="服务器上的绝对路径">
          <input id="restore-dest" className={inputCls} value={destDir} onChange={(e) => setDestDir(e.target.value)} />
        </Field>
        <label className="mb-4 flex items-center gap-2 text-sm">
          <input type="checkbox" checked={overwrite} onChange={(e) => setOverwrite(e.target.checked)} />
          覆盖已存在的文件
        </label>
        <div className="flex justify-end gap-2">
          <button className={btnCls} onClick={onClose}>
            关闭
          </button>
          <button className={primaryBtnCls} disabled={busy || destDir.trim() === ''} onClick={submit}>
            开始恢复
          </button>
        </div>
      </div>
    </div>
  )
}

function Directory({ repoId, snap }: { repoId: string; snap: Snapshot }) {
  const [path, setPath] = useState('')
  const [offset, setOffset] = useState(0)
  const [entries, setEntries] = useState<DirEntry[]>([])
  const [total, setTotal] = useState(0)
  const [err, setErr] = useState<string | null>(null)
  const [restorePath, setRestorePath] = useState<string | null>(null)

  useEffect(() => {
    api
      .lsSnapshot(repoId, snap.id, path, offset, PAGE)
      .then((r) => {
        setEntries(r.entries)
        setTotal(r.total)
      })
      .catch((e) => setErr(e.message))
  }, [repoId, snap.id, path, offset])

  function enter(p: string) {
    setErr(null)
    setPath(p)
    setOffset(0)
  }
  const join = (name: string) => (path ? `${path}/${name}` : name)
  const parts = path ? path.split('/') : []
  const pages = Math.max(1, Math.ceil(total / PAGE))

  return (
    <div>
      <ErrorBox message={err} />
      <nav aria-label="路径" className="mb-3 flex flex-wrap items-center gap-1 text-sm">
        <button className="text-blue-600 hover:underline" onClick={() => enter('')}>
          根目录
        </button>
        {parts.map((p, i) => (
          <span key={i} className="flex items-center gap-1">
            <span className="text-gray-400">/</span>
            <button className="text-blue-600 hover:underline" onClick={() => enter(parts.slice(0, i + 1).join('/'))}>
              {p}
            </button>
          </span>
        ))}
        <span className="ml-auto flex gap-2">
          <a className={btnCls} href={zipUrl(repoId, snap.id, path)}>
            打包下载当前目录
          </a>
          <button className={btnCls} onClick={() => setRestorePath(path)}>
            恢复当前目录到…
          </button>
        </span>
      </nav>
      <table className="w-full rounded border border-gray-200 bg-white text-left text-sm">
        <thead className="bg-gray-50 text-gray-600">
          <tr>
            <th className="px-3 py-2">名称</th>
            <th className="px-3 py-2">大小</th>
            <th className="px-3 py-2">修改时间</th>
            <th className="px-3 py-2" />
          </tr>
        </thead>
        <tbody>
          {entries.map((e) => (
            <tr key={e.name} className="border-t border-gray-100">
              <td className="px-3 py-2">
                {e.dir ? (
                  <button className="text-blue-600 hover:underline" onClick={() => enter(join(e.name))}>
                    {e.name}/
                  </button>
                ) : (
                  e.name
                )}
              </td>
              <td className="px-3 py-2">{e.dir ? '-' : formatBytes(e.size)}</td>
              <td className="px-3 py-2">{formatTime(e.modTime)}</td>
              <td className="space-x-3 px-3 py-2">
                {e.dir ? (
                  <a className="text-blue-600 hover:underline" href={zipUrl(repoId, snap.id, join(e.name))}>
                    下载 zip
                  </a>
                ) : (
                  <a className="text-blue-600 hover:underline" href={fileUrl(repoId, snap.id, join(e.name))}>
                    下载
                  </a>
                )}
                <button className="text-blue-600 hover:underline" onClick={() => setRestorePath(join(e.name))}>
                  恢复到…
                </button>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      {total > PAGE && (
        <div className="mt-3 flex items-center gap-2 text-sm">
          <button className={btnCls} disabled={offset === 0} onClick={() => setOffset(offset - PAGE)}>
            上一页
          </button>
          <span>
            第 {offset / PAGE + 1} / {pages} 页（共 {total} 项）
          </span>
          <button className={btnCls} disabled={offset + PAGE >= total} onClick={() => setOffset(offset + PAGE)}>
            下一页
          </button>
        </div>
      )}
      {restorePath !== null && (
        <RestoreDialog repoId={repoId} snap={snap.id} path={restorePath} onClose={() => setRestorePath(null)} />
      )}
    </div>
  )
}

export function Browse() {
  const [repos, setRepos] = useState<Repo[]>([])
  const [repoId, setRepoId] = useState('')
  const [snaps, setSnaps] = useState<Snapshot[]>([])
  const [snap, setSnap] = useState<Snapshot | null>(null)
  const [err, setErr] = useState<string | null>(null)

  useEffect(() => {
    api.listRepos().then(setRepos).catch((e) => setErr(e.message))
  }, [])

  function pickRepo(id: string) {
    setRepoId(id)
    setSnap(null)
    setSnaps([])
    setErr(null)
    // 带任务上下文（?task=<id>）时按任务过滤快照
    const taskId = new URLSearchParams(location.search).get('task') ?? undefined
    if (id) api.listSnapshots(id, taskId).then(setSnaps).catch((e) => setErr(e.message))
  }

  return (
    <>
      <PageHeader title="浏览" />
      <ErrorBox message={err} />
      <Field label="仓库" htmlFor="browse-repo">
        <select id="browse-repo" className={inputCls} value={repoId} onChange={(e) => pickRepo(e.target.value)}>
          <option value="">请选择仓库</option>
          {repos.map((r) => (
            <option key={r.id} value={r.id}>
              {r.name}
            </option>
          ))}
        </select>
      </Field>
      {repoId && !snap && (
        <table className="w-full rounded border border-gray-200 bg-white text-left text-sm">
          <thead className="bg-gray-50 text-gray-600">
            <tr>
              <th className="px-3 py-2">来源</th>
              <th className="px-3 py-2">时间</th>
              <th className="px-3 py-2">文件数</th>
              <th className="px-3 py-2">大小</th>
              <th className="px-3 py-2" />
            </tr>
          </thead>
          <tbody>
            {snaps.map((s) => (
              <tr key={s.id} className="border-t border-gray-100">
                <td className="px-3 py-2">
                  {s.source}
                  {s.partial && <span className="ml-2 rounded bg-yellow-100 px-2 py-0.5 text-xs text-yellow-800">部分</span>}
                </td>
                <td className="px-3 py-2">{formatTime(s.startTime)}</td>
                <td className="px-3 py-2">{s.files}</td>
                <td className="px-3 py-2">{formatBytes(s.bytes)}</td>
                <td className="px-3 py-2">
                  <button className="text-blue-600 hover:underline" onClick={() => setSnap(s)}>
                    浏览
                  </button>
                </td>
              </tr>
            ))}
            {snaps.length === 0 && (
              <tr>
                <td colSpan={5} className="px-3 py-4 text-gray-500">
                  暂无快照
                </td>
              </tr>
            )}
          </tbody>
        </table>
      )}
      {repoId && snap && (
        <>
          <button className="mb-3 text-sm text-blue-600 hover:underline" onClick={() => setSnap(null)}>
            ← 返回快照列表
          </button>
          <Directory repoId={repoId} snap={snap} />
        </>
      )}
    </>
  )
}
