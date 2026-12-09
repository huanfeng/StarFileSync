export type Theme = 'light' | 'dark' | 'system'

const KEY = 'wfs-theme'

export function getTheme(): Theme {
  const v = localStorage.getItem(KEY)
  return v === 'light' || v === 'dark' ? v : 'system'
}

function isDark(t: Theme): boolean {
  if (t === 'system') return window.matchMedia?.('(prefers-color-scheme: dark)').matches ?? false
  return t === 'dark'
}

/** 把主题应用到 <html>（不写入存储） */
export function applyTheme(t: Theme = getTheme()) {
  document.documentElement.classList.toggle('dark', isDark(t))
}

export function setTheme(t: Theme) {
  localStorage.setItem(KEY, t)
  applyTheme(t)
}
