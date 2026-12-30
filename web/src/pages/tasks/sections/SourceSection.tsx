import { Plus, X } from 'lucide-react'
import { Button } from '@star/ui'
import { PathField } from '../../../components/PathField'
import { Segmented } from '../../../components/Segmented'
import type { WizardState } from '../wizardModel'
import { EndpointSelect } from './controls'

type SourceKind = 'local' | 'multi' | 'remote'

export interface SourceSectionProps {
  source: WizardState['source']
  onChange(s: WizardState['source']): void
  /** 界面上选的是「存储位置」；endpointId 可能还没选 */
  remote: boolean
  onRemoteChange(r: boolean): void
  /** 多个来源；null = 单一来源 */
  paths: WizardState['sourcePaths']
  /** 不传表示当前任务类型不支持多个来源（镜像） */
  onPathsChange?(p: WizardState['sourcePaths']): void
}

/** 第 2 步：源 */
export function SourceSection({ source, onChange, remote, onRemoteChange, paths, onPathsChange }: SourceSectionProps) {
  const multi = onPathsChange ? paths : null
  const kind: SourceKind = multi ? 'multi' : remote ? 'remote' : 'local'

  function switchKind(next: SourceKind) {
    if (next === kind) return
    if (next === 'multi') {
      // 已填的本机路径带过去作为第一项
      onPathsChange?.([kind === 'local' ? source.path : '', ''])
    } else if (kind === 'multi') {
      onPathsChange?.(null)
    }
    onRemoteChange(next === 'remote')
    // 本机路径与存储位置下的子路径含义不同，切换来源类型时清空路径；
    // 本机源的 endpointId 必须为空，切到存储位置时等用户选择
    onChange({ ...source, path: kind === 'multi' && next === 'local' ? (multi?.[0] ?? '') : '', endpointId: '' })
  }

  return (
    <div className="flex flex-col gap-3">
      <Segmented<SourceKind>
        label="来源类型"
        value={kind}
        options={[
          { value: 'local', label: '本机' },
          ...(onPathsChange ? [{ value: 'multi' as const, label: '本机多个来源' }] : []),
          { value: 'remote', label: '存储位置' },
        ]}
        onChange={switchKind}
      />
      {multi && onPathsChange ? (
        <MultiPaths paths={multi} onChange={onPathsChange} />
      ) : (
        <>
          {remote && (
            <EndpointSelect
              label="源存储位置"
              value={source.endpointId}
              onChange={(endpointId) => onChange({ ...source, endpointId })}
            />
          )}
          <PathField
            label="源路径"
            value={source.path}
            onChange={(path) => onChange({ ...source, path })}
            source={remote ? (source.endpointId ? { kind: 'endpoint', endpointId: source.endpointId } : null) : { kind: 'local' }}
            placeholder={remote ? 'documents' : '/home/me/documents 或 D:\\Documents'}
            hint={remote ? '存储位置下的子路径，留空表示整个存储位置' : '运行 StarFileSync 的机器上的绝对路径'}
          />
        </>
      )}
    </div>
  )
}

function MultiPaths({ paths, onChange }: { paths: string[]; onChange(p: string[]): void }) {
  return (
    <div className="flex flex-col gap-3">
      {paths.map((p, i) => (
        <div key={i} className="flex items-end gap-1">
          <div className="min-w-0 flex-1">
            <PathField
              label={`来源 ${i + 1}`}
              value={p}
              onChange={(v) => onChange(paths.map((x, j) => (j === i ? v : x)))}
              source={{ kind: 'local' }}
              placeholder="/home/me/documents 或 D:\Documents"
            />
          </div>
          <Button
            type="button"
            size="icon"
            variant="ghost"
            aria-label={`移除来源 ${i + 1}`}
            disabled={paths.length === 1}
            onClick={() => onChange(paths.filter((_, j) => j !== i))}
          >
            <X className="size-4" />
          </Button>
        </div>
      ))}
      <Button type="button" size="sm" className="w-fit" onClick={() => onChange([...paths, ''])}>
        <Plus className="size-4" />
        添加来源
      </Button>
      <p className="text-xs leading-relaxed text-muted">
        填目录或单个文件的绝对路径（文件需手动输入），它们存进同一份版本。各项之间不能重复或互相包含；某一项不存在时跳过它并提示，其余照常备份。
      </p>
    </div>
  )
}
