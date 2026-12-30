import '@star/ui/polyfills'
import '@star/ui/styles.css'
import './app.css'
import { configureTheme, initAccent, initTheme, setFaviconGlyph } from '@star/ui'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MotionConfig } from 'motion/react'
import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { Toaster } from 'sonner'
import App from './App.tsx'
import { LOGO_GLYPH, STORAGE_PREFIX } from './lib/brand'

// 默认主题色（青色）由首帧脚本 public/theme-init.js 写入，这里只负责读取
configureTheme({ storagePrefix: STORAGE_PREFIX })
setFaviconGlyph(LOGO_GLYPH)
initTheme()
initAccent()

const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false, refetchOnWindowFocus: false } } })

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <MotionConfig reducedMotion="user">
        <App />
        <Toaster position="top-right" />
      </MotionConfig>
    </QueryClientProvider>
  </StrictMode>,
)
