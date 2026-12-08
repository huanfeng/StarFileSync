import { useCallback, useEffect, useState } from 'react'
import { api, type Endpoint, type EndpointInput } from '../api'
import { EndpointForm } from '../components/EndpointForm'
import { btnCls, dangerBtnCls, ErrorBox, PageHeader, primaryBtnCls } from '../components/ui'

export function Endpoints() {
  const [list, setList] = useState<Endpoint[]>([])
  const [editing, setEditing] = useState<Endpoint | 'new' | null>(null)
  const [err, setErr] = useState<string | null>(null)
  const [msg, setMsg] = useState<Record<string, string>>({})

  const load = useCallback(() => {
    api.listEndpoints().then(setList).catch((e) => setErr(e.message))
  }, [])
  useEffect(load, [load])

  async function save(input: EndpointInput) {
    setErr(null)
    try {
      if (editing === 'new') await api.createEndpoint(input)
      else if (editing) await api.updateEndpoint(editing.id, input)
      setEditing(null)
      load()
    } catch (e) {
      setErr((e as Error).message)
    }
  }
  async function remove(e: Endpoint) {
    if (!confirm(`删除端点「${e.name}」？`)) return
    try {
      await api.deleteEndpoint(e.id)
      load()
    } catch (x) {
      setErr((x as Error).message)
    }
  }
  async function probe(e: Endpoint) {
    setMsg((m) => ({ ...m, [e.id]: '测试中…' }))
    try {
      const r = await api.probeEndpoint(e.id)
      setMsg((m) => ({ ...m, [e.id]: r.ok ? '连接正常' : `连接失败：${r.error}` }))
    } catch (x) {
      setMsg((m) => ({ ...m, [e.id]: `连接失败：${(x as Error).message}` }))
    }
  }

  if (editing) {
    return (
      <>
        <PageHeader title={editing === 'new' ? '新建端点' : '编辑端点'} />
        <EndpointForm
          key={editing === 'new' ? 'new' : editing.id}
          initial={editing === 'new' ? undefined : editing}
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
        title="端点"
        action={
          <button className={primaryBtnCls} onClick={() => setEditing('new')}>
            新建端点
          </button>
        }
      />
      <ErrorBox message={err} />
      {list.length === 0 ? (
        <p className="text-sm text-gray-500">还没有端点</p>
      ) : (
        <table className="w-full rounded border border-gray-200 bg-white text-sm">
          <thead className="bg-gray-50 text-left text-gray-600">
            <tr>
              <th className="p-2">名称</th>
              <th className="p-2">类型</th>
              <th className="p-2">路径</th>
              <th className="p-2">操作</th>
            </tr>
          </thead>
          <tbody>
            {list.map((e) => (
              <tr key={e.id} className="border-t border-gray-100">
                <td className="p-2">{e.name}</td>
                <td className="p-2">{e.kind}</td>
                <td className="p-2 font-mono">{e.path}</td>
                <td className="p-2">
                  <div className="flex items-center gap-2">
                    <button className={btnCls} onClick={() => probe(e)}>
                      测试连接
                    </button>
                    <button className={btnCls} onClick={() => setEditing(e)}>
                      编辑
                    </button>
                    <button className={dangerBtnCls} onClick={() => remove(e)}>
                      删除
                    </button>
                    {msg[e.id] && <span className="text-xs text-gray-600">{msg[e.id]}</span>}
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
