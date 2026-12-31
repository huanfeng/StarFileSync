// 在首帧前套用主题与主题色，避免深色模式下闪白（key 前缀与 src/lib/brand.ts 的 STORAGE_PREFIX 一致）
try {
  // 本应用默认青色：首次访问时写入一次。starui 把「没有保存」视为蓝色，用户选蓝色时会删除该 key，
  // 所以另记一个标记，避免下次打开又变回青色。
  if (!localStorage.getItem('starfilesync-accent-init')) {
    if (!localStorage.getItem('starfilesync-accent')) localStorage.setItem('starfilesync-accent', 'teal')
    localStorage.setItem('starfilesync-accent-init', '1')
  }
  var t = localStorage.getItem('starfilesync-theme') || 'system'
  var dark = t === 'dark' || (t === 'system' && matchMedia('(prefers-color-scheme: dark)').matches)
  document.documentElement.classList.toggle('dark', dark)
  var a = localStorage.getItem('starfilesync-accent')
  if (a && a !== 'blue') document.documentElement.setAttribute('data-accent', a)
} catch {
  // 本地存储不可用（隐私模式等）时使用默认外观
}
