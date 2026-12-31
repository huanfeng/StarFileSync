import { ChevronRight } from 'lucide-react'
import { useId, useState } from 'react'
import { cn, Input, Label, Switch, Textarea } from '@star/ui'
import type { Retention } from '../../../api'
import { FormField } from '../../../components/FormField'
import { advancedErrors, defaultRetention, multiSources, type WizardState } from '../wizardModel'

const retentionFields: { key: keyof Retention; label: string }[] = [
  { key: 'keepLatest', label: '保留最近 N 个' },
  { key: 'keepHourly', label: '保留每小时 N 个' },
  { key: 'keepDaily', label: '保留每日 N 个' },
  { key: 'keepWeekly', label: '保留每周 N 个' },
  { key: 'keepMonthly', label: '保留每月 N 个' },
]

export interface AdvancedSectionProps {
  state: WizardState
  onChange(patch: Partial<WizardState>): void
  /** 向导里默认收起；编辑页直接展开 */
  collapsible?: boolean
}

/** 高级选项：排除规则、误删与改写防护、回收站（镜像）、保留策略（备份） */
export function AdvancedSection({ state, onChange, collapsible = false }: AdvancedSectionProps) {
  const [open, setOpen] = useState(!collapsible)
  const bodyId = useId()
  const body = <AdvancedBody state={state} onChange={onChange} />
  if (!collapsible) return body
  return (
    <div className="flex flex-col gap-3">
      <button
        type="button"
        aria-expanded={open}
        aria-controls={bodyId}
        onClick={() => setOpen(!open)}
        className="flex w-fit items-center gap-1 text-sm font-medium text-muted transition-colors hover:text-text"
      >
        <ChevronRight className={cn('size-4', open && 'rotate-90')} />
        高级选项
      </button>
      {open && <div id={bodyId}>{body}</div>}
    </div>
  )
}

function AdvancedBody({ state, onChange }: { state: WizardState; onChange(patch: Partial<WizardState>): void }) {
  const retainId = useId()
  const m = state.mirror
  // 界面上按百分比显示删除比例
  const err = advancedErrors(state)
  const percent = Math.round(m.deleteRatio * 10000) / 100
  return (
    <div className="flex flex-col gap-4">
      <FormField label="排除规则" hint={
          multiSources(state)
            ? '每行一条，例如 *.tmp、node_modules。指定某个目录时从盘符或根写起，如 /D/Develop/SDK、/home/me/cache'
            : '每行一条，例如 *.tmp、node_modules'
        }>
        <Textarea
          rows={4}
          className="font-mono"
          value={state.excludes.join('\n')}
          onChange={(e) => onChange({ excludes: e.target.value.split('\n') })}
        />
      </FormField>

      {state.mode === 'mirror' ? (
        <>
          <div className="flex flex-col gap-2">
            <span className="text-[13px] font-medium">误删与改写防护</span>
            <div className="grid gap-4 sm:grid-cols-3">
              <FormField label="至少 N 个文件" error={err.deleteMinFiles}>
                <Input
                  type="number"
                  min={1}
                  value={m.deleteMinFiles}
                  onChange={(e) => onChange({ mirror: { ...m, deleteMinFiles: Number(e.target.value) } })}
                />
              </FormField>
              <FormField label="删除超过 X%" hint="默认 10%" error={err.deleteRatio}>
                <Input
                  type="number"
                  min={0.1}
                  max={100}
                  step="any"
                  value={percent}
                  onChange={(e) => onChange({ mirror: { ...m, deleteRatio: Number(e.target.value) / 100 } })}
                />
              </FormField>
              <FormField label="改写超过 X%" hint="默认 30%；100 = 不检查" error={err.changeRatio}>
                <Input
                  type="number"
                  min={0.1}
                  max={100}
                  step="any"
                  value={Math.round(m.changeRatio * 10000) / 100}
                  onChange={(e) => onChange({ mirror: { ...m, changeRatio: Number(e.target.value) / 100 } })}
                />
              </FormField>
            </div>
            <p className="text-xs text-muted">
              计划删除或改写（内容有变化）的文件多于 N 个，并且超过目标现有文件的 X% 时，任务暂停并等待确认，防止误删或文件被批量加密后同步过去
            </p>
          </div>
          <FormField
            label="回收站保留天数"
            hint="被覆盖或删除的文件移到目标的 .starfilesync-trash 目录并保留这么多天（最多 3650）；0 = 关闭，直接删除"
            error={err.trashDays}
          >
            <Input
              type="number"
              min={0}
              max={3650}
              className="w-32"
              value={m.trashDays}
              onChange={(e) => onChange({ mirror: { ...m, trashDays: Number(e.target.value) } })}
            />
          </FormField>
        </>
      ) : (
        <div className="flex flex-col gap-2">
          <div className="flex items-center gap-2">
            <Switch
              id={retainId}
              checked={state.retention !== null}
              onCheckedChange={(on) => onChange({ retention: on ? { ...defaultRetention } : null })}
            />
            <Label htmlFor={retainId}>启用保留策略</Label>
          </div>
          {state.retention === null ? (
            <p className="text-xs text-muted">未启用时永久保留所有版本</p>
          ) : (
            <div className="grid grid-cols-2 gap-4 sm:grid-cols-5">
              {retentionFields.map((f) => (
                <FormField key={f.key} label={f.label}>
                  <Input
                    type="number"
                    min={0}
                    value={state.retention![f.key]}
                    onChange={(e) => onChange({ retention: { ...state.retention!, [f.key]: Number(e.target.value) } })}
                  />
                </FormField>
              ))}
            </div>
          )}
        </div>
      )}
    </div>
  )
}
