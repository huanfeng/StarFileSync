import type { NavGroup } from '@star/ui'
import { Archive, Bell, Database, History, LayoutDashboard, ListChecks, Settings } from 'lucide-react'

// 侧栏分组与文案见设计文档 §4.1；第一组无标题
export const navGroups: NavGroup[] = [
  {
    items: [
      { to: '/', label: '概览', icon: LayoutDashboard, end: true },
      { to: '/tasks', label: '任务', icon: ListChecks },
      { to: '/runs', label: '运行记录', icon: History },
    ],
  },
  { title: '数据', items: [{ to: '/repos', label: '备份库', icon: Archive }] },
  {
    title: '设置',
    items: [
      { to: '/storage', label: '存储位置', icon: Database },
      { to: '/notify', label: '通知渠道', icon: Bell },
      { to: '/settings', label: '系统设置', icon: Settings },
    ],
  },
]
