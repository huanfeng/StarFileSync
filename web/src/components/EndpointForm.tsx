import { useState } from 'react'
import type { Endpoint, EndpointInput, EndpointKind } from '../api'
import { btnCls, ErrorBox, Field, inputCls, primaryBtnCls } from './ui'

interface FieldDef {
  key: string
  label: string
  placeholder?: string
}

const kindLabels: Record<EndpointKind, string> = {
  local: '本地目录',
  s3: 'S3 / 兼容对象存储',
  webdav: 'WebDAV',
  smb: 'SMB 共享',
}

const pathLabels: Record<EndpointKind, string> = {
  local: '绝对路径',
  s3: 'bucket/前缀',
  webdav: '根下路径',
  smb: 'share/路径',
}

const paramFields: Record<EndpointKind, FieldDef[]> = {
  local: [],
  s3: [
    { key: 'provider', label: 'Provider', placeholder: 'AWS / Minio / Other ...' },
    { key: 'endpoint', label: 'Endpoint', placeholder: 'https://s3.example.com' },
    { key: 'region', label: 'Region', placeholder: 'us-east-1' },
  ],
  webdav: [
    { key: 'url', label: 'URL', placeholder: 'https://dav.example.com/remote.php/webdav' },
    { key: 'vendor', label: 'Vendor', placeholder: 'nextcloud / other ...' },
    { key: 'user', label: '用户名' },
  ],
  smb: [
    { key: 'host', label: '主机' },
    { key: 'port', label: '端口', placeholder: '445' },
    { key: 'user', label: '用户名' },
    { key: 'domain', label: '域' },
  ],
}

const secretFields: Record<EndpointKind, FieldDef[]> = {
  local: [],
  s3: [
    { key: 'access_key_id', label: 'Access Key ID' },
    { key: 'secret_access_key', label: 'Secret Access Key' },
  ],
  webdav: [{ key: 'pass', label: '密码' }],
  smb: [{ key: 'pass', label: '密码' }],
}

export function EndpointForm({
  initial,
  onSubmit,
  onCancel,
  error,
}: {
  initial?: Endpoint
  onSubmit: (e: EndpointInput) => void
  onCancel: () => void
  error?: string | null
}) {
  const [name, setName] = useState(initial?.name ?? '')
  const [kind, setKind] = useState<EndpointKind>(initial?.kind ?? 'local')
  const [path, setPath] = useState(initial?.path ?? '')
  const [params, setParams] = useState<Record<string, string>>(initial?.params ?? {})
  // 编辑时 secret 初值为服务端返回的 ******，原样回传表示「不修改」
  const [secrets, setSecrets] = useState<Record<string, string>>(initial?.secrets ?? {})
  const editing = !!initial

  function submit(ev: React.FormEvent) {
    ev.preventDefault()
    const p: Record<string, string> = {}
    for (const f of paramFields[kind]) {
      const v = (params[f.key] ?? '').trim()
      if (v) p[f.key] = v
    }
    // 后端会删除 PUT 中缺失的 secret 键，所以该类型的每个 secret 键都要带上
    const s: Record<string, string> = {}
    for (const f of secretFields[kind]) s[f.key] = secrets[f.key] ?? ''
    onSubmit({ name: name.trim(), kind, path: path.trim(), params: p, secrets: s })
  }

  return (
    <form onSubmit={submit} className="max-w-xl rounded border border-gray-200 bg-white p-4">
      <ErrorBox message={error ?? null} />
      <Field label="名称" htmlFor="ep-name">
        <input id="ep-name" required className={inputCls} value={name} onChange={(e) => setName(e.target.value)} />
      </Field>
      <Field label="类型" htmlFor="ep-kind">
        <select
          id="ep-kind"
          className={inputCls}
          value={kind}
          disabled={editing}
          onChange={(e) => {
            setKind(e.target.value as EndpointKind)
            setParams({})
            setSecrets({})
          }}
        >
          {(Object.keys(kindLabels) as EndpointKind[]).map((k) => (
            <option key={k} value={k}>
              {kindLabels[k]}
            </option>
          ))}
        </select>
      </Field>
      {paramFields[kind].map((f) => (
        <Field key={f.key} label={f.label} htmlFor={`ep-p-${f.key}`}>
          <input
            id={`ep-p-${f.key}`}
            className={inputCls}
            placeholder={f.placeholder}
            value={params[f.key] ?? ''}
            onChange={(e) => setParams({ ...params, [f.key]: e.target.value })}
          />
        </Field>
      ))}
      {secretFields[kind].map((f) => (
        <Field key={f.key} label={f.label} htmlFor={`ep-s-${f.key}`}>
          <input
            id={`ep-s-${f.key}`}
            type="password"
            autoComplete="off"
            className={inputCls}
            value={secrets[f.key] ?? ''}
            onChange={(e) => setSecrets({ ...secrets, [f.key]: e.target.value })}
          />
        </Field>
      ))}
      <Field label={pathLabels[kind]} htmlFor="ep-path">
        <input id="ep-path" required className={inputCls} value={path} onChange={(e) => setPath(e.target.value)} />
      </Field>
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
