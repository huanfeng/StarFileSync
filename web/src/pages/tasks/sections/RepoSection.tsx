import { CheckCircle2, Info, Loader2, RefreshCw, TriangleAlert } from 'lucide-react'
import type { ReactNode } from 'react'
import { Button } from '../../../components/ui/button'
import { Field } from '../../../components/ui/field'
import { Input } from '../../../components/ui/input'
import { repoMode, type RepoChoice } from '../wizardModel'
import { Segmented } from './controls'

export interface RepoSectionProps {
  choice: RepoChoice
  onChange(c: RepoChoice): void
  /** 正在检测该位置；为 true 时不显示选项 */
  locating: boolean
  /** 还没选存储位置 */
  noTarget: boolean
  /** locate 的错误原因（选择变为「未知」时） */
  locateError?: string
  /** 复用时显示的备份库名称 */
  reuseName?: string
  /** 建库/连接失败的原因，显示在密码框下 */
  error?: string | null
  onRecheck(): void
}

function Notice({ tone, icon, children }: { tone: 'info' | 'success' | 'warning'; icon: ReactNode; children: ReactNode }) {
  const cls = {
    info: 'bg-accent-soft text-text',
    success: 'bg-success-soft text-text',
    warning: 'bg-warning-soft text-text',
  }[tone]
  return <div className={`flex items-start gap-2 rounded-sm px-3 py-2 text-sm ${cls}`}>{icon}<div className="min-w-0">{children}</div></div>
}

/** 第 3 步（备份）：备份库的处理——复用 / 连接 / 新建，检测失败时由用户选择 */
export function RepoSection({ choice, onChange, locating, noTarget, locateError, reuseName, error, onRecheck }: RepoSectionProps) {
  if (noTarget) return <p className="text-sm text-muted">选择存储位置后检测备份库。</p>
  if (locating) {
    return (
      <p role="status" className="flex items-center gap-2 text-sm text-muted">
        <Loader2 className="size-4 motion-safe:animate-spin" />
        正在检测该位置的备份库…
      </p>
    )
  }

  const mode = repoMode(choice)
  const setPassword = (password: string) => onChange({ ...choice, password } as RepoChoice)
  const setConfirm = (confirm: string) => onChange({ ...choice, confirm } as RepoChoice)

  return (
    <div className="flex flex-col gap-3">
      {choice.kind === 'reuse' && (
        <Notice tone="success" icon={<CheckCircle2 className="mt-0.5 size-4 shrink-0 text-success" />}>
          该位置已登记备份库{reuseName ? `「${reuseName}」` : ''}，将直接复用，无需再输入密码。
        </Notice>
      )}
      {choice.kind === 'connect' && (
        <Notice tone="info" icon={<Info className="mt-0.5 size-4 shrink-0 text-accent" />}>
          检测到已有备份库，输入它的密码后连接。
        </Notice>
      )}
      {choice.kind === 'create' && (
        <Notice tone="info" icon={<Info className="mt-0.5 size-4 shrink-0 text-accent" />}>
          该位置还没有备份库，将新建一个。
        </Notice>
      )}
      {choice.kind === 'unknown' && (
        <>
          <Notice tone="warning" icon={<TriangleAlert className="mt-0.5 size-4 shrink-0 text-warning" />}>
            无法确定该位置是否已有备份库{locateError ? `（${locateError}）` : ''}。请选择要新建还是连接已有的库。
          </Notice>
          <Segmented
            label="备份库处理方式"
            value={choice.pick}
            options={[
              { value: 'create', label: '创建新库' },
              { value: 'connect', label: '连接已有库' },
            ]}
            onChange={(pick) => onChange({ ...choice, pick })}
          />
        </>
      )}

      {mode !== null && (
        <div className="grid gap-3 sm:grid-cols-2">
          <Field
            label="备份库密码"
            error={error ?? undefined}
            hint={mode === 'create' ? '用于加密备份，密码丢失无法恢复，请妥善保存' : undefined}
          >
            <Input type="password" autoComplete="new-password" value={choice.kind === 'reuse' ? '' : choice.password} onChange={(e) => setPassword(e.target.value)} />
          </Field>
          {mode === 'create' && 'confirm' in choice && (
            <Field
              label="确认密码"
              error={choice.confirm && choice.confirm !== choice.password ? '两次输入的密码不一致' : undefined}
            >
              <Input type="password" autoComplete="new-password" value={choice.confirm} onChange={(e) => setConfirm(e.target.value)} />
            </Field>
          )}
        </div>
      )}
      {mode === null && error && (
        <p role="alert" className="text-xs text-danger">
          {error}
        </p>
      )}

      <Button size="sm" variant="ghost" className="w-fit" onClick={onRecheck}>
        <RefreshCw className="size-3.5" />
        重新检测
      </Button>
    </div>
  )
}
