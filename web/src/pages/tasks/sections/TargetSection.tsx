import { Plus, Trash2 } from 'lucide-react'
import { useEffect, useState, type ReactNode } from 'react'
import { api } from '../../../api'
import { PathField } from '../../../components/PathField'
import { Button } from '../../../components/ui/button'
import type { WizardState } from '../wizardModel'
import { EndpointSelect } from './controls'

type Target = { endpointId: string; subPath: string }

/** 子路径尚不存在时提示「将自动创建」；检测失败不提示（不阻断填写） */
function useNotFound(endpointId: string, subPath: string): boolean {
  const path = subPath.trim()
  const key = endpointId && path ? `${endpointId}\n${path}` : ''
  const [result, setResult] = useState<{ key: string; notFound: boolean } | null>(null)
  useEffect(() => {
    if (!key) return
    let alive = true
    const timer = setTimeout(() => {
      api.browseEndpoint({ endpointId, path }).then(
        (r) => alive && setResult({ key, notFound: !!r.notFound }),
        () => alive && setResult({ key, notFound: false }),
      )
    }, 400)
    return () => {
      alive = false
      clearTimeout(timer)
    }
  }, [key, endpointId, path])
  return !!key && result?.key === key && result.notFound
}

function TargetFields({
  value,
  onChange,
  prefix,
  pathHint,
  pathPlaceholder,
  checkMissing,
}: {
  value: Target
  onChange(t: Target): void
  prefix: string
  pathHint: ReactNode
  pathPlaceholder?: string
  checkMissing: boolean
}) {
  const missing = useNotFound(checkMissing ? value.endpointId : '', value.subPath)
  return (
    <div className="grid gap-3 sm:grid-cols-[minmax(0,14rem)_minmax(0,1fr)]">
      <EndpointSelect
        label={`${prefix}存储位置`}
        value={value.endpointId}
        onChange={(endpointId) => onChange({ ...value, endpointId })}
      />
      <PathField
        label={`${prefix}子路径`}
        value={value.subPath}
        onChange={(subPath) => onChange({ ...value, subPath })}
        source={value.endpointId ? { kind: 'endpoint', endpointId: value.endpointId } : null}
        placeholder={pathPlaceholder}
        hint={missing ? '目录尚不存在，将自动创建' : pathHint}
      />
    </div>
  )
}

/** 镜像目标：一个或多个「存储位置 + 子路径」 */
export function MirrorTargets({
  targets,
  onChange,
}: {
  targets: WizardState['mirrorTargets']
  onChange(t: WizardState['mirrorTargets']): void
}) {
  const many = targets.length > 1
  return (
    <div className="flex flex-col gap-3">
      {targets.map((t, i) => (
        <div key={i} className="flex items-start gap-2">
          <div className="min-w-0 flex-1">
            <TargetFields
              prefix={many ? `目标 ${i + 1} ` : ''}
              value={t}
              onChange={(nt) => onChange(targets.map((x, j) => (j === i ? nt : x)))}
              pathHint="留空表示存储位置的根目录"
              checkMissing
            />
          </div>
          {many && (
            <Button
              size="icon"
              variant="ghost"
              className="mt-6"
              aria-label={`移除目标 ${i + 1}`}
              onClick={() => onChange(targets.filter((_, j) => j !== i))}
            >
              <Trash2 className="size-4" />
            </Button>
          )}
        </div>
      ))}
      <Button size="sm" className="w-fit" onClick={() => onChange([...targets, { endpointId: '', subPath: '' }])}>
        <Plus className="size-3.5" />
        添加目标
      </Button>
    </div>
  )
}

export interface TargetSectionProps {
  state: WizardState
  onChange(patch: Partial<WizardState>): void
  /** 备份模式下放在位置下面的备份库区域 */
  repo?: ReactNode
}

/** 第 3 步：到哪去 */
export function TargetSection({ state, onChange, repo }: TargetSectionProps) {
  if (state.mode === 'mirror') {
    return (
      <div className="flex flex-col gap-3">
        <p className="text-xs text-muted">目标目录会与源保持一致，目标里多余的文件会被删除。</p>
        <MirrorTargets targets={state.mirrorTargets} onChange={(mirrorTargets) => onChange({ mirrorTargets })} />
      </div>
    )
  }
  return (
    <div className="flex flex-col gap-4">
      <TargetFields
        prefix=""
        value={state.backupTarget}
        onChange={(backupTarget) => onChange({ backupTarget })}
        pathHint="备份库放在存储位置下的这个目录"
        pathPlaceholder="wfs-backup"
        checkMissing={false}
      />
      {repo}
    </div>
  )
}
