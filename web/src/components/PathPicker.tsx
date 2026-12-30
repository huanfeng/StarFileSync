import { CornerLeftUp, Folder, HardDrive } from 'lucide-react'
import { Fragment, useEffect, useState } from 'react'
import { Button, Dialog, Skeleton, TruncateText } from '@star/ui'
import { api, type DirListing, type EndpointDraft } from '../api'
import { useDialogSession } from '../lib/dialogForm'

/** 浏览的对象：服务器本机 / 已保存的存储位置 / 弹窗里尚未保存的存储位置配置 */
export type PickerSource =
  | { kind: 'local' }
  | { kind: 'endpoint'; endpointId: string }
  | { kind: 'draft'; endpoint: EndpointDraft }

export interface PathPickerProps {
  open: boolean
  onOpenChange(o: boolean): void
  source: PickerSource
  initialPath: string
  onPick(path: string): void
  title?: string
}

// 路径约定：local 源为绝对路径（根为 "/"）；其它源为相对端点根的路径，根为 ""，无前导 "/"
// Windows 本机：根 "/" 列出盘符，进入后为 "D:\\"、"D:\\Develop"
function normalize(source: PickerSource, p: string): string {
  const segs = segments(p)
  if (source.kind === 'local' && isDrive(segs[0])) return segs[0] + '\\' + segs.slice(1).join('\\')
  return source.kind === 'local' ? '/' + segs.join('/') : segs.join('/')
}

function isDrive(seg: string | undefined): boolean {
  return /^[A-Za-z]:$/.test(seg ?? '')
}

function segments(p: string): string[] {
  // 反斜杠在 Linux 上是合法的文件名字符，只在盘符路径里当分隔符
  return p.split(/^\/?[A-Za-z]:([\\/]|$)/.test(p) ? /[\\/]/ : '/').filter(Boolean)
}

function join(source: PickerSource, base: string, name: string): string {
  return normalize(source, `${base}/${name}`)
}

function parent(source: PickerSource, p: string): string {
  return normalize(source, segments(p).slice(0, -1).join('/'))
}

function fetchListing(source: PickerSource, path: string): Promise<DirListing> {
  switch (source.kind) {
    case 'local':
      return api.browseLocal(path)
    case 'endpoint':
      return api.browseEndpoint({ endpointId: source.endpointId, path })
    case 'draft':
      return api.browseEndpoint({ endpoint: source.endpoint, path })
  }
}

type LoadResult = { status: 'done'; listing: DirListing } | { status: 'failed'; error: string }
type LoadState = { status: 'loading' } | LoadResult

export function PathPicker(props: PathPickerProps) {
  // 每次打开都从 initialPath 开始
  const session = useDialogSession(props.open)
  return <PickerDialog key={session} {...props} />
}

function PickerDialog({ open, onOpenChange, source, initialPath, onPick, title }: PathPickerProps) {
  const [cwd, setCwd] = useState(() => normalize(source, initialPath))
  // draft 源的对象每次渲染都会变，用序列化后的值作依赖，避免无谓的重复请求
  const sourceKey = JSON.stringify(source)
  const reqKey = `${sourceKey}\n${cwd}`
  // 结果带上请求键；键对不上（刚换了目录）即视为加载中
  const [result, setResult] = useState<{ key: string; value: LoadResult } | null>(null)

  useEffect(() => {
    if (!open) return
    let alive = true
    fetchListing(JSON.parse(sourceKey) as PickerSource, cwd).then(
      (listing) => alive && setResult({ key: reqKey, value: { status: 'done', listing } }),
      (e: unknown) =>
        alive && setResult({ key: reqKey, value: { status: 'failed', error: e instanceof Error ? e.message : String(e) } }),
    )
    // 关闭弹窗或换目录后，迟到的结果直接丢弃
    return () => {
      alive = false
    }
  }, [open, sourceKey, cwd, reqKey])

  const state: LoadState = result?.key === reqKey ? result.value : { status: 'loading' }
  const segs = segments(cwd)
  const rootLabel = source.kind === 'local' ? '/' : '根'
  const listing = state.status === 'done' ? state.listing : null
  const error = state.status === 'failed' ? state.error : listing?.error

  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      title={title ?? '选择目录'}
      className="max-w-xl"
      bodyClassName="flex min-h-0 flex-1 flex-col gap-3 overflow-y-auto px-6 py-5 max-md:px-4"
      footer={
        <>
          <span className="mr-auto flex min-w-0 items-center gap-1.5 font-mono text-xs text-muted">
            <HardDrive className="size-3.5 shrink-0" />
            <TruncateText className="truncate">{cwd || rootLabel}</TruncateText>
          </span>
          <Button type="button" onClick={() => onOpenChange(false)}>
            取消
          </Button>
          <Button
            type="button"
            variant="primary"
            onClick={() => {
              onPick(cwd)
              onOpenChange(false)
            }}
          >
            选择当前目录
          </Button>
        </>
      }
    >
      <div className="flex items-center gap-2">
        <Button type="button" size="sm" variant="ghost" className="-ml-3" disabled={segs.length === 0} onClick={() => setCwd(parent(source, cwd))}>
          <CornerLeftUp className="size-3.5" />
          上一级
        </Button>
        <nav aria-label="当前路径" className="flex min-w-0 flex-1 flex-wrap items-center gap-0.5 text-sm">
          <CrumbButton label={rootLabel} ariaLabel="根目录" onClick={() => setCwd(normalize(source, ''))} />
          {segs.map((s, i) => (
            <Fragment key={i}>
              <span className="text-muted">/</span>
              <CrumbButton label={s} onClick={() => setCwd(normalize(source, segs.slice(0, i + 1).join('/')))} />
            </Fragment>
          ))}
        </nav>
      </div>

      <div className="h-72 shrink-0 overflow-y-auto rounded-xl border border-border">
        {state.status === 'loading' ? (
          <div role="status" aria-busy="true" className="flex flex-col gap-1.5 p-2">
            <span className="sr-only">加载中…</span>
            {[0, 1, 2, 3, 4].map((i) => (
              <Skeleton key={i} className="h-7" />
            ))}
          </div>
        ) : error ? (
          <p role="alert" className="p-3 text-sm text-danger">
            无法列出目录：{error}
            <span className="mt-1 block text-muted">可以关闭此窗口，直接在输入框里填写路径。</span>
          </p>
        ) : listing?.notFound ? (
          <p className="p-3 text-sm text-muted">目录不存在，选择后会在首次使用时创建</p>
        ) : listing && listing.entries.length === 0 ? (
          <p className="p-3 text-sm text-muted">（没有子目录）</p>
        ) : (
          <ul className="py-1.5">
            {listing?.entries.map((e) => (
              <li key={e.name}>
                <button
                  type="button"
                  className="flex w-full items-center gap-2 px-3 py-1.5 text-left text-sm transition-colors hover:bg-surface-hover"
                  onClick={() => setCwd(join(source, cwd, e.name))}
                >
                  <Folder className="size-4 shrink-0 text-accent" />
                  <span className="truncate">{e.name}</span>
                </button>
              </li>
            ))}
            {listing?.truncated && <li className="px-3 py-1 text-xs text-muted">目录过多，只显示前 1000 个</li>}
          </ul>
        )}
      </div>
    </Dialog>
  )
}

function CrumbButton({ label, ariaLabel, onClick }: { label: string; ariaLabel?: string; onClick(): void }) {
  return (
    <button
      type="button"
      aria-label={ariaLabel}
      onClick={onClick}
      className="inline-flex items-center rounded-lg px-1.5 py-0.5 text-text transition-colors hover:bg-surface-hover"
    >
      {label}
    </button>
  )
}
