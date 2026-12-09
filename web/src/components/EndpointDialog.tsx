import { CheckCircle2, Loader2, XCircle } from 'lucide-react'
import { useRef, useState, type FormEvent } from 'react'
import { api, type Endpoint, type EndpointDraft, type EndpointInput, type EndpointKind } from '../api'
import { cn } from '../lib/cn'
import { kindLabels } from '../lib/endpointKinds'
import { PathField } from './PathField'
import type { PickerSource } from './PathPicker'
import { Button } from './ui/button'
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from './ui/dialog'
import { Field } from './ui/field'
import { Input } from './ui/input'

interface FieldDef {
  key: string
  label: string
  placeholder?: string
}

const kindOrder: EndpointKind[] = ['local', 'smb', 'webdav', 's3']

const pathLabels: Record<EndpointKind, string> = {
  local: '目录（绝对路径）',
  smb: '共享/路径',
  webdav: '路径',
  s3: '桶/前缀',
}
const pathPlaceholders: Record<EndpointKind, string> = {
  local: '/data/backup',
  smb: 'Public/wfs',
  webdav: 'backup',
  s3: 'my-bucket/wfs',
}

const paramFields: Record<EndpointKind, FieldDef[]> = {
  local: [],
  smb: [
    { key: 'host', label: '主机', placeholder: 'nas.lan 或 192.168.1.10' },
    { key: 'port', label: '端口', placeholder: '445' },
    { key: 'user', label: '用户名' },
    { key: 'domain', label: '域', placeholder: '可选' },
  ],
  webdav: [
    { key: 'url', label: 'URL', placeholder: 'https://dav.example.com/remote.php/webdav' },
    { key: 'vendor', label: 'Vendor', placeholder: 'nextcloud / other …' },
    { key: 'user', label: '用户名' },
  ],
  s3: [
    { key: 'provider', label: 'Provider', placeholder: 'AWS / Minio / Other …' },
    { key: 'endpoint', label: 'Endpoint', placeholder: 'https://s3.example.com' },
    { key: 'region', label: 'Region', placeholder: 'us-east-1' },
  ],
}

const secretFields: Record<EndpointKind, FieldDef[]> = {
  local: [],
  smb: [{ key: 'pass', label: '密码' }],
  webdav: [{ key: 'pass', label: '密码' }],
  s3: [
    { key: 'access_key_id', label: 'Access Key ID' },
    { key: 'secret_access_key', label: 'Secret Access Key' },
  ],
}

// 浏览远端前必须先有的连接字段；缺了就禁用「浏览…」
const requiredForBrowse: Record<EndpointKind, string[]> = { local: [], smb: ['host'], webdav: ['url'], s3: [] }

export interface EndpointDialogProps {
  open: boolean
  onOpenChange(o: boolean): void
  /** 传入则为编辑 */
  endpoint?: Endpoint
  onSaved(e: Endpoint): void
}

/** 新建/编辑存储位置（向导与存储位置页共用） */
export function EndpointDialog({ open, onOpenChange, endpoint, onSaved }: EndpointDialogProps) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent aria-describedby={undefined} className="max-w-xl">
        {/* 表单只在打开时挂载，关闭即丢弃未保存的修改 */}
        <EndpointFormBody endpoint={endpoint} onCancel={() => onOpenChange(false)} onSaved={onSaved} />
      </DialogContent>
    </Dialog>
  )
}

type TestResult = { ok: boolean; error: string; note?: string }

function EndpointFormBody({
  endpoint,
  onCancel,
  onSaved,
}: {
  endpoint?: Endpoint
  onCancel(): void
  onSaved(e: Endpoint): void
}) {
  const editing = !!endpoint
  const [name, setName] = useState(endpoint?.name ?? '')
  const [kind, setKind] = useState<EndpointKind>(endpoint?.kind ?? 'local')
  const [path, setPath] = useState(endpoint?.path ?? '')
  const [params, setParams] = useState<Record<string, string>>(endpoint?.params ?? {})
  // 编辑时秘密初值为服务端返回的 ******，原样回传表示沿用已保存的值
  const [secrets, setSecrets] = useState<Record<string, string>>(endpoint?.secrets ?? {})
  const [test, setTest] = useState<TestResult | null>(null)
  const [testing, setTesting] = useState(false)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<string | null>(null)
  // 测试请求序号：改字段或重新测试都会递增，返回时序号不一致即丢弃迟到的结果
  const testSeq = useRef(0)

  // 改了任何连接信息，上次的测试结果就不再代表当前配置
  function touched() {
    testSeq.current++
    setTest(null)
    setTesting(false)
    setError(null)
  }

  function buildInput(): EndpointInput {
    const p: Record<string, string> = {}
    for (const f of paramFields[kind]) {
      const v = (params[f.key] ?? '').trim()
      if (v) p[f.key] = v
    }
    // 后端会删除 PUT 中缺失的 secret 键，所以该类型的每个 secret 键都要带上
    const s: Record<string, string> = {}
    for (const f of secretFields[kind]) s[f.key] = secrets[f.key] ?? ''
    return { name: name.trim(), kind, path: path.trim(), params: p, secrets: s }
  }

  const draft: EndpointDraft = { ...buildInput(), ...(endpoint ? { id: endpoint.id } : {}) }
  const browseReady = requiredForBrowse[kind].every((k) => (params[k] ?? '').trim() !== '')
  const source: PickerSource | null =
    kind === 'local' ? { kind: 'local' } : browseReady ? { kind: 'draft', endpoint: draft } : null

  async function runTest() {
    const seq = ++testSeq.current
    setTesting(true)
    setError(null)
    let result: TestResult
    try {
      result = await api.testEndpoint(draft)
    } catch (e) {
      // 400（如改了位置却没重填密码）也作为测试未通过显示
      result = { ok: false, error: (e as Error).message }
    }
    if (seq !== testSeq.current) return
    setTest(result)
    setTesting(false)
  }

  async function submit(ev: FormEvent) {
    ev.preventDefault()
    setSaving(true)
    setError(null)
    try {
      const input = buildInput()
      const saved = endpoint ? await api.updateEndpoint(endpoint.id, input) : await api.createEndpoint(input)
      onSaved(saved)
    } catch (e) {
      setError((e as Error).message)
    } finally {
      setSaving(false)
    }
  }

  return (
    <form onSubmit={submit} className="flex flex-col gap-3">
      <DialogHeader>
        <DialogTitle>{editing ? '编辑存储位置' : '新建存储位置'}</DialogTitle>
      </DialogHeader>

      <Field label="名称">
        <Input required value={name} onChange={(e) => setName(e.target.value)} />
      </Field>

      <div className="flex flex-col gap-1">
        <span className="text-sm font-medium" id="ep-kind-label">
          类型
        </span>
        <div role="radiogroup" aria-labelledby="ep-kind-label" className="inline-flex w-fit rounded-sm border border-border p-0.5">
          {kindOrder.map((k) => (
            <button
              key={k}
              type="button"
              role="radio"
              aria-checked={kind === k}
              disabled={editing && kind !== k}
              onClick={() => {
                if (k === kind) return
                setKind(k)
                setParams({})
                setSecrets({})
                setPath('')
                touched()
              }}
              className={cn(
                'rounded-sm px-3 py-1 text-sm transition-colors disabled:opacity-40',
                kind === k ? 'bg-accent text-accent-fg' : 'text-muted hover:bg-surface-hover hover:text-text',
              )}
            >
              {kindLabels[k]}
            </button>
          ))}
        </div>
        {editing && <p className="text-xs text-muted">已保存的存储位置不能更改类型</p>}
      </div>

      {paramFields[kind].length > 0 && (
        <div className="grid gap-3 sm:grid-cols-2">
          {paramFields[kind].map((f) => (
            <Field key={`${kind}-${f.key}`} label={f.label}>
              <Input
                placeholder={f.placeholder}
                value={params[f.key] ?? ''}
                onChange={(e) => {
                  setParams({ ...params, [f.key]: e.target.value })
                  touched()
                }}
              />
            </Field>
          ))}
          {secretFields[kind].map((f) => (
            <Field key={`${kind}-${f.key}`} label={f.label} hint={editing ? '****** 表示沿用已保存的值' : undefined}>
              <Input
                type="password"
                autoComplete="off"
                value={secrets[f.key] ?? ''}
                onChange={(e) => {
                  setSecrets({ ...secrets, [f.key]: e.target.value })
                  touched()
                }}
              />
            </Field>
          ))}
        </div>
      )}

      <PathField
        label={pathLabels[kind]}
        value={path}
        onChange={(v) => {
          setPath(v)
          touched()
        }}
        source={source}
        placeholder={pathPlaceholders[kind]}
        hint={kind === 'smb' && !browseReady ? '填写主机后可浏览共享' : kind === 'webdav' && !browseReady ? '填写 URL 后可浏览' : undefined}
      />

      {test && (
        <div
          role="status"
          className={cn(
            'flex items-start gap-2 rounded-sm px-3 py-2 text-sm',
            test.ok ? 'bg-success-soft text-success' : 'bg-danger-soft text-danger',
          )}
        >
          {test.ok ? <CheckCircle2 className="mt-0.5 size-4 shrink-0" /> : <XCircle className="mt-0.5 size-4 shrink-0" />}
          <div className="min-w-0">
            <div>{test.ok ? '连接成功' : `连接失败：${test.error}`}</div>
            {test.note && <div className="text-text">{test.note}</div>}
          </div>
        </div>
      )}

      {error && (
        <p role="alert" className="rounded-sm bg-danger-soft px-3 py-2 text-sm text-danger">
          {error}
        </p>
      )}

      <DialogFooter className="items-center">
        <Button className="mr-auto" disabled={testing} onClick={runTest}>
          {testing && <Loader2 className="size-4 motion-safe:animate-spin" />}
          测试连接
        </Button>
        {test && !test.ok && <span className="text-xs text-warning">连接测试未通过</span>}
        <Button onClick={onCancel}>取消</Button>
        <Button type="submit" variant="primary" disabled={saving}>
          保存
        </Button>
      </DialogFooter>
    </form>
  )
}
