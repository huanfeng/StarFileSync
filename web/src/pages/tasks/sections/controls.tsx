import { useQueryClient } from '@tanstack/react-query'
import { useState, type ReactNode } from 'react'
import { Card } from '@star/ui'
import type { Endpoint } from '../../../api'
import { EndpointDialog } from '../../../components/EndpointDialog'
import { SelectField } from '../../../components/SelectField'
import { qk, useEndpoints } from '../../../lib/queries'

const NEW = '__new__'

/**
 * 存储位置下拉，末尾带「+ 新的存储位置…」。选它会打开存储位置弹窗，
 * 保存后刷新列表并自动选中新位置，当前页面的其它内容不受影响。
 */
export function EndpointSelect({
  label,
  value,
  onChange,
  hint,
}: {
  label: string
  value: string
  onChange(id: string): void
  hint?: ReactNode
}) {
  const qc = useQueryClient()
  const endpoints = useEndpoints()
  const [dialog, setDialog] = useState(false)
  const list = endpoints.data ?? []

  function saved(e: Endpoint) {
    // 先放进缓存，下拉立刻有这个选项；再后台刷新
    qc.setQueryData<Endpoint[]>(qk.endpoints, (old) => [...(old ?? []).filter((x) => x.id !== e.id), e])
    void qc.invalidateQueries({ queryKey: qk.endpoints })
    setDialog(false)
    onChange(e.id)
  }

  return (
    <div className="flex flex-col gap-1.5">
      <SelectField
        label={label}
        hint={endpoints.error ? undefined : hint}
        placeholder={endpoints.isPending ? '加载中…' : '请选择存储位置'}
        value={value}
        onValueChange={(v) => (v === NEW ? setDialog(true) : onChange(v))}
        options={[...list.map((e) => ({ value: e.id, label: e.name })), { value: NEW, label: '+ 新的存储位置…' }]}
      />
      {endpoints.error && (
        <p role="alert" className="text-xs text-danger">
          加载存储位置失败：{endpoints.error.message}
        </p>
      )}
      <EndpointDialog open={dialog} onOpenChange={setDialog} onSaved={saved} />
    </div>
  )
}

/** 分组标题 + 内容；编辑页纵向排列这些分组 */
export function SectionCard({ title, description, children }: { title: string; description?: ReactNode; children: ReactNode }) {
  return (
    <Card role="region" aria-label={title} className="flex flex-col gap-4 p-5">
      <div>
        <h2 className="font-semibold">{title}</h2>
        {description && <p className="mt-0.5 text-xs text-muted">{description}</p>}
      </div>
      {children}
    </Card>
  )
}
