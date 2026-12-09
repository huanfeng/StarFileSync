import { PathField } from '../../../components/PathField'
import type { WizardState } from '../wizardModel'
import { EndpointSelect, Segmented } from './controls'

export interface SourceSectionProps {
  source: WizardState['source']
  onChange(s: WizardState['source']): void
  /** 界面上选的是「存储位置」；endpointId 可能还没选 */
  remote: boolean
  onRemoteChange(r: boolean): void
}

/** 第 2 步：从哪来 */
export function SourceSection({ source, onChange, remote, onRemoteChange }: SourceSectionProps) {
  return (
    <div className="flex flex-col gap-3">
      <Segmented
        label="来源类型"
        value={remote ? 'remote' : 'local'}
        options={[
          { value: 'local', label: '本机' },
          { value: 'remote', label: '存储位置' },
        ]}
        onChange={(v) => {
          const r = v === 'remote'
          if (r === remote) return
          onRemoteChange(r)
          // 本机路径与存储位置下的子路径含义不同，切换来源类型时清空路径；
          // 本机源的 endpointId 必须为空，切到存储位置时等用户选择
          onChange({ ...source, path: '', endpointId: '' })
        }}
      />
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
        placeholder={remote ? 'documents' : '/home/me/documents'}
        hint={remote ? '存储位置下的子路径，留空表示整个存储位置' : '服务器上的绝对路径'}
      />
    </div>
  )
}
