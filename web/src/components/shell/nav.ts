import { Archive, Database, FolderSearch, History, LayoutDashboard, ListChecks, Bell, type LucideIcon } from 'lucide-react'

export interface NavItem {
  to: string
  label: string
  icon: LucideIcon
  end?: boolean
}

// 侧栏顺序与文案见设计文档 §4.1
export const navItems: NavItem[] = [
  { to: '/', label: '概览', icon: LayoutDashboard, end: true },
  { to: '/tasks', label: '任务', icon: ListChecks },
  { to: '/browse', label: '版本浏览', icon: FolderSearch },
  { to: '/runs', label: '运行记录', icon: History },
  { to: '/storage', label: '存储位置', icon: Database },
  { to: '/repos', label: '备份库', icon: Archive },
  { to: '/notify', label: '通知', icon: Bell },
]
