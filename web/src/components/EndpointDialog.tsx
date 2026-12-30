import { CheckCircle2, ShieldCheck, TriangleAlert, XCircle } from 'lucide-react'
import { useEffect, useId, useRef, useState, type FormEvent } from 'react'
import { Button, cn, Dialog, Field, Input } from '@star/ui'
import { api, type Endpoint, type EndpointDraft, type EndpointInput, type EndpointKind, type ProbeResult } from '../api'
import { useDialogSession, useDiscardGuard } from '../lib/dialogForm'
import { kindLabels } from '../lib/endpointKinds'
import { PathField } from './PathField'
import type { PickerSource } from './PathPicker'
import { Segmented } from './Segmented'

interface FieldDef {
  key: string
  label: string
  placeholder?: string
  hint?: string
}

const kindOrder: EndpointKind[] = ['local', 'sftp', 'smb', 'webdav', 's3']

const pathLabels: Record<EndpointKind, string> = {
  local: '目录（绝对路径）',
  sftp: '服务器上的目录（绝对路径）',
  smb: '共享/路径',
  webdav: '路径',
  s3: '桶/前缀',
}
const pathPlaceholders: Record<EndpointKind, string> = {
  local: '/data/backup',
  sftp: '/share/Backup/starfilesync',
  smb: 'Public/starfilesync',
  webdav: 'backup',
  s3: 'my-bucket/starfilesync',
}

const paramFields: Record<EndpointKind, FieldDef[]> = {
  local: [],
  sftp: [
    { key: 'host', label: '主机', placeholder: 'nas.lan 或 192.168.1.10' },
    { key: 'port', label: '端口', placeholder: '22' },
    { key: 'user', label: '用户名' },
    { key: 'key_file', label: '私钥文件', placeholder: '可选', hint: '运行 StarFileSync 的机器上的路径；与密码至少填一个' },
  ],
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
  sftp: [
    { key: 'pass', label: '密码' },
    { key: 'key_file_pass', label: '私钥口令' },
  ],
  smb: [{ key: 'pass', label: '密码' }],
  webdav: [{ key: 'pass', label: '密码' }],
  s3: [
    { key: 'access_key_id', label: 'Access Key ID' },
    { key: 'secret_access_key', label: 'Secret Access Key' },
  ],
}

// 浏览远端前必须先有的连接字段；缺了就禁用「浏览…」
const requiredForBrowse: Record<EndpointKind, string[]> = {
  local: [],
  sftp: ['host', 'user', 'host_keys'],
  smb: ['host'],
  webdav: ['url'],
  s3: [],
}

const browseHint: Partial<Record<EndpointKind, string>> = {
  sftp: '填写连接信息、测试连接并确认服务器指纹后可浏览',
  smb: '填写主机后可浏览共享',
  webdav: '填写 URL 后可浏览',
}

export interface EndpointDialogProps {
  open: boolean
  onOpenChange(o: boolean): void
  /** 传入则为编辑 */
  endpoint?: Endpoint
  onSaved(e: Endpoint): void
}

/** 新建/编辑存储位置（向导与存储位置页共用） */
export function EndpointDialog(props: EndpointDialogProps) {
  // 每次打开都是新的表单，不带上次放弃的内容
  const session = useDialogSession(props.open)
  return <EndpointForm key={session} {...props} />
}

function EndpointForm({ open, onOpenChange, endpoint, onSaved }: EndpointDialogProps) {
  const formId = useId()
  const editing = !!endpoint
  const [name, setName] = useState(endpoint?.name ?? '')
  const [kind, setKind] = useState<EndpointKind>(endpoint?.kind ?? 'local')
  const [path, setPath] = useState(endpoint?.path ?? '')
  const [params, setParams] = useState<Record<string, string>>(endpoint?.params ?? {})
  // 编辑时秘密初值为服务端返回的 ******，原样回传表示沿用已保存的值
  const [secrets, setSecrets] = useState<Record<string, string>>(endpoint?.secrets ?? {})
  const [test, setTest] = useState<ProbeResult | null>(null)
  const [testing, setTesting] = useState(false)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<string | null>(null)
  // 测试请求序号：改字段或重新测试都会递增，返回时序号不一致即丢弃迟到的结果
  const testSeq = useRef(0)

  // 结果显示在表单末尾，常在可视区之外；出结果后滚过去
  const resultRef = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (test) resultRef.current?.scrollIntoView?.({ block: 'nearest' })
  }, [test])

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
    if (kind === 'sftp' && params.host_keys) p.host_keys = params.host_keys
    // 后端会删除 PUT 中缺失的 secret 键，所以该类型的每个 secret 键都要带上
    const s: Record<string, string> = {}
    for (const f of secretFields[kind]) s[f.key] = secrets[f.key] ?? ''
    return { name: name.trim(), kind, path: path.trim(), params: p, secrets: s }
  }

  const current = JSON.stringify(buildInput())
  const [initial] = useState(current)
  const dirty = current !== initial
  const { cancel, confirmNode } = useDiscardGuard(dirty, () => onOpenChange(false))

  const draft: EndpointDraft = { ...buildInput(), ...(endpoint ? { id: endpoint.id } : {}) }
  const browseReady = requiredForBrowse[kind].every((k) => (params[k] ?? '').trim() !== '')
  const source: PickerSource | null =
    kind === 'local' ? { kind: 'local' } : browseReady ? { kind: 'draft', endpoint: draft } : null

  async function runTest(d: EndpointDraft = draft) {
    const seq = ++testSeq.current
    setTesting(true)
    setError(null)
    let result: ProbeResult
    try {
      result = await api.testEndpoint(d)
    } catch (e) {
      // 400（如改了位置却没重填密码）也作为测试未通过显示
      result = { ok: false, error: (e as Error).message }
    }
    if (seq !== testSeq.current) return
    setTest(result)
    setTesting(false)
  }

  /** 用户核对过指纹：记下服务器密钥并重新测试 */
  function trustHostKey(key: string) {
    setParams({ ...params, host_keys: key })
    void runTest({ ...draft, params: { ...draft.params, host_keys: key } })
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
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      title={editing ? '编辑存储位置' : '新建存储位置'}
      className="max-w-xl"
      dirty={dirty}
      busy={saving}
      footer={
        <>
          <Button type="button" className="mr-auto" loading={testing} onClick={() => void runTest()}>
            测试连接
          </Button>
          <Button type="button" disabled={saving} onClick={() => void cancel()}>
            取消
          </Button>
          <Button type="submit" form={formId} variant="primary" loading={saving}>
            保存
          </Button>
        </>
      }
    >
      <form id={formId} onSubmit={submit} className="flex flex-col gap-4">
        <Field label="名称">
          <Input required value={name} onChange={(e) => setName(e.target.value)} />
        </Field>

        <div className="grid content-start gap-1.5">
          <span className="text-[13px] font-medium">类型</span>
          <Segmented
            label="类型"
            value={kind}
            options={kindOrder.map((k) => ({ value: k, label: kindLabels[k], disabled: editing && kind !== k }))}
            onChange={(k) => {
              if (k === kind) return
              setKind(k)
              setParams({})
              setSecrets({})
              setPath('')
              touched()
            }}
          />
          {editing && <p className="text-xs text-muted">已保存的存储位置不能更改类型</p>}
        </div>

        {paramFields[kind].length > 0 && (
          <div className="grid gap-4 sm:grid-cols-2">
            {paramFields[kind].map((f) => (
              <Field key={`${kind}-${f.key}`} label={f.label} hint={f.hint}>
                <Input
                  placeholder={f.placeholder}
                  value={params[f.key] ?? ''}
                  onChange={(e) => {
                    const next = { ...params, [f.key]: e.target.value }
                    // 换了服务器，之前确认的指纹不再适用
                    if (f.key === 'host' || f.key === 'port') delete next.host_keys
                    setParams(next)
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
            // SFTP 用服务器绝对路径，浏览选出的路径不带开头的 /
            setPath(kind === 'sftp' && v && !v.startsWith('/') ? `/${v}` : v)
            touched()
          }}
          source={source}
          placeholder={pathPlaceholders[kind]}
          hint={browseReady ? undefined : browseHint[kind]}
        />

        {kind === 'sftp' && !test?.hostKey && (
          <p className="flex items-center gap-1.5 text-xs text-muted">
            {params.host_keys ? (
              <>
                <ShieldCheck className="size-3.5 text-success" />
                已确认服务器指纹；服务器密钥变化时会拒绝连接
              </>
            ) : (
              '首次使用需点「测试连接」并确认服务器指纹，确认前无法连接'
            )}
          </p>
        )}

        {test?.hostKey && (
          <div ref={resultRef}>
            <HostKeyPrompt hostKey={test.hostKey} onTrust={() => trustHostKey(test.hostKey!.key)} />
          </div>
        )}
        {test && !test.hostKey && (
          <div
            ref={resultRef}
            role="status"
            className={cn(
              'flex items-start gap-2 rounded-xl px-3 py-2 text-sm',
              test.ok ? 'bg-success-soft text-success' : 'bg-danger-soft text-danger',
            )}
          >
            {test.ok ? <CheckCircle2 className="mt-0.5 size-4 shrink-0" /> : <XCircle className="mt-0.5 size-4 shrink-0" />}
            <div className="min-w-0">
              <div className="break-words">{test.ok ? '连接成功' : `连接失败：${test.error}`}</div>
              {test.note && <div className="text-text">{test.note}</div>}
              {!test.ok && <div className="mt-0.5 text-xs"><span>连接测试未通过</span>，仍可保存</div>}
            </div>
          </div>
        )}

        {error && (
          <p role="alert" className="rounded-xl bg-danger-soft px-3 py-2 text-sm text-danger">
            {error}
          </p>
        )}
        {confirmNode}
      </form>
    </Dialog>
  )
}

/** SFTP 首次连接或服务器密钥变化时，由用户核对指纹 */
function HostKeyPrompt({ hostKey, onTrust }: { hostKey: NonNullable<ProbeResult['hostKey']>; onTrust(): void }) {
  const { fingerprint, changed } = hostKey
  return (
    <div
      role="alert"
      className={cn('flex items-start gap-2 rounded-xl px-3 py-2 text-sm', changed ? 'bg-danger-soft' : 'bg-warning-soft')}
    >
      <TriangleAlert className={cn('mt-0.5 size-4 shrink-0', changed ? 'text-danger' : 'text-warning')} />
      <div className="flex min-w-0 flex-col items-start gap-2">
        <p className={cn('font-medium', changed && 'text-danger')}>
          {changed ? '服务器的密钥与之前确认的不一致，已拒绝连接' : '首次连接，请核对服务器指纹'}
        </p>
        <code className="font-mono text-xs break-all">{fingerprint}</code>
        <p className="text-xs text-muted">
          {changed
            ? '如果没有重装服务器或更换过密钥，可能有人冒充该服务器，请不要信任。'
            : '在服务器上运行 ssh-keygen -lf 查看它的主机公钥指纹，一致再信任。'}
        </p>
        <Button type="button" size="sm" variant={changed ? 'danger' : 'primary'} onClick={onTrust}>
          {changed ? '我已核实，信任新密钥' : '指纹一致，信任并连接'}
        </Button>
      </div>
    </div>
  )
}
