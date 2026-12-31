import { useId, type ReactNode } from 'react'
import { Field, Input, Label, Switch } from '@star/ui'
import type { Endpoint } from '../../../api'
import { describeSchedule, endpointLabel, multiSources, type WizardState } from '../wizardModel'
import { AdvancedSection } from './AdvancedSection'

export interface SummaryStepProps {
  state: WizardState
  onChange(patch: Partial<WizardState>): void
  endpoints: Endpoint[]
  /** 备份库一行的说明（复用 / 连接 / 新建） */
  repoText: string
  runNow: boolean
  onRunNowChange(v: boolean): void
}

function Row({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="grid grid-cols-[6rem_minmax(0,1fr)] gap-2 py-1.5">
      <dt className="text-muted">{label}</dt>
      <dd className="min-w-0 break-words">{children}</dd>
    </div>
  )
}

/** 第 5 步：确认 */
export function SummaryStep({ state, onChange, endpoints, repoText, runNow, onRunNowChange }: SummaryStepProps) {
  const runId = useId()
  const src = state.source
  const multi = multiSources(state)
  const local = src.endpointId === ''
  return (
    <div className="flex flex-col gap-4">
      <Field label="任务名称">
        <Input value={state.name} onChange={(e) => onChange({ name: e.target.value })} />
      </Field>

      <section aria-label="任务汇总" className="rounded-xl border border-border bg-surface-2 px-4 py-1 text-sm">
        <dl className="divide-y divide-border">
          <Row label="类型">{state.mode === 'mirror' ? '镜像（原样文件）' : '备份（多版本）'}</Row>
          <Row label="源">
            {multi ? (
              <ul className="font-mono">
                {multi.map((p) => (
                  <li key={p}>{p}</li>
                ))}
              </ul>
            ) : local ? (
              <span className="font-mono">{src.path}</span>
            ) : (
              <>
                {endpointLabel(endpoints, src.endpointId)} <span className="font-mono">/{src.path.replace(/^\/+/, '')}</span>
              </>
            )}
          </Row>
          {state.mode === 'mirror' ? (
            <Row label="目标">
              <ul className="flex flex-col gap-0.5">
                {state.mirrorTargets.map((t, i) => (
                  <li key={i}>
                    {endpointLabel(endpoints, t.endpointId)}{' '}
                    <span className="font-mono">/{t.subPath.trim().replace(/^\/+/, '')}</span>
                  </li>
                ))}
              </ul>
            </Row>
          ) : (
            <>
              <Row label="目标">
                {endpointLabel(endpoints, state.backupTarget.endpointId)}{' '}
                <span className="font-mono">/{state.backupTarget.subPath.trim().replace(/^\/+/, '')}</span>
              </Row>
              <Row label="备份库">{repoText}</Row>
            </>
          )}
          <Row label="运行计划">
            {describeSchedule(state.schedule)}
            {local && !multi && state.watch && '，文件变化时也会运行'}
          </Row>
        </dl>
      </section>

      <AdvancedSection state={state} onChange={onChange} collapsible />

      <div className="flex items-center gap-2">
        <Switch id={runId} checked={runNow} onCheckedChange={onRunNowChange} />
        <Label htmlFor={runId}>创建后立即运行一次</Label>
      </div>
    </div>
  )
}
