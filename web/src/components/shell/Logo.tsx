import { useInfo } from '../../lib/queries'

/** 品牌图标：两道首尾相接的同步箭头；颜色走 currentColor，由外层决定 */
export function LogoMark({ className }: { className?: string }) {
  return (
    <svg viewBox="0 0 32 32" fill="none" className={className} aria-hidden="true">
      <rect width="32" height="32" rx="7" fill="currentColor" />
      <g stroke="#fff" strokeWidth="2.4" strokeLinecap="round" strokeLinejoin="round">
        <path d="M9 14a7.5 7.5 0 0 1 13-3.5" />
        <path d="M23 7v4h-4" />
        <path d="M23 18a7.5 7.5 0 0 1-13 3.5" />
        <path d="M9 25v-4h4" />
      </g>
    </svg>
  )
}

/** 侧栏顶部：图标 + 名称 + 版本号（加载中不显示版本） */
export function Logo() {
  const info = useInfo()
  return (
    <div className="flex items-center gap-2 px-2 py-1">
      <LogoMark className="size-6 shrink-0 text-accent" />
      <div className="flex min-w-0 items-baseline gap-1.5">
        <span className="truncate text-base font-semibold">wind-filesync</span>
        {info.data?.version && <span className="shrink-0 text-xs text-muted">{info.data.version}</span>}
      </div>
    </div>
  )
}
