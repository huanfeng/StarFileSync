import { Badge } from './ui/badge'

type Tone = 'neutral' | 'success' | 'warning' | 'danger' | 'accent'

const statusMap: Record<string, [string, Tone]> = {
  running: ['运行中', 'accent'],
  success: ['成功', 'success'],
  partial: ['部分成功', 'warning'],
  failed: ['失败', 'danger'],
  blocked: ['待确认', 'warning'],
  canceled: ['已取消', 'neutral'],
}

export function StatusBadge({ status }: { status: string }) {
  if (!status) return <span className="text-sm text-muted">从未运行</span>
  const [label, tone] = statusMap[status] ?? [status, 'neutral']
  return <Badge tone={tone}>{label}</Badge>
}
