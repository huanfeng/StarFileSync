export type Theme = 'light' | 'dark' | 'system'

const KEY = 'wfs-theme'

export function getTheme(): Theme {
  try {
    const v = localStorage.getItem(KEY)
    return v === 'light' || v === 'dark' ? v : 'system'
  } catch {
    return 'system'
  }
}

function systemQuery(): MediaQueryList | null {
  return window.matchMedia?.('(prefers-color-scheme: dark)') ?? null
}

function isDark(t: Theme): boolean {
  if (t === 'system') return systemQuery()?.matches ?? false
  return t === 'dark'
}

const listeners = new Set<() => void>()

/** 订阅主题变化（配合 useSyncExternalStore）；返回取消订阅函数 */
export function subscribeTheme(listener: () => void): () => void {
  listeners.add(listener)
  return () => listeners.delete(listener)
}

function notify() {
  listeners.forEach((l) => l())
}

let unwatch: (() => void) | null = null

/** 把主题应用到 <html>（不写入存储）；「跟随系统」时监听系统配色变化 */
export function applyTheme(t: Theme = getTheme()) {
  unwatch?.()
  unwatch = null
  const apply = () => {
    document.documentElement.classList.toggle('dark', isDark(t))
    notify()
  }
  apply()
  if (t === 'system') {
    const mq = systemQuery()
    if (mq) {
      mq.addEventListener('change', apply)
      unwatch = () => mq.removeEventListener('change', apply)
    }
  }
}

export function setTheme(t: Theme) {
  try {
    if (t === 'system') localStorage.removeItem(KEY)
    else localStorage.setItem(KEY, t)
  } catch {
    // 存储不可用（隐私模式等）时仅本次生效
  }
  applyTheme(t)
}
