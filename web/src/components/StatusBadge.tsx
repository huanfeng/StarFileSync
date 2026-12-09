const statusMap: Record<string, [string, string]> = {
  running: ['运行中', 'bg-blue-100 text-blue-700'],
  success: ['成功', 'bg-green-100 text-green-700'],
  partial: ['部分成功', 'bg-yellow-100 text-yellow-800'],
  failed: ['失败', 'bg-red-100 text-red-700'],
  blocked: ['待确认', 'bg-orange-100 text-orange-700'],
  canceled: ['已取消', 'bg-gray-100 text-gray-600'],
}

export function StatusBadge({ status }: { status: string }) {
  if (!status) return <span className="text-sm text-gray-400">从未运行</span>
  const [label, cls] = statusMap[status] ?? [status, 'bg-gray-100 text-gray-600']
  return <span className={`rounded px-2 py-0.5 text-xs ${cls}`}>{label}</span>
}
