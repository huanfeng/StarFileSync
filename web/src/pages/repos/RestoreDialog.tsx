import { useState } from 'react'
import { Button, Dialog, Label, Switch } from '@star/ui'
import { api } from '../../api'
import { formatBytes } from '../../components/format'
import { useDiscardGuard } from '../../lib/dialogForm'
import { PathField } from '../../components/PathField'
import { ErrorBar } from './ErrorBar'

export function RestoreDialog({
  repoId,
  snap,
  path,
  onClose,
}: {
  repoId: string
  snap: string
  path: string
  onClose: () => void
}) {
  const [destDir, setDestDir] = useState('')
  const [overwrite, setOverwrite] = useState(false)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState<string | null>(null)
  const [result, setResult] = useState<{ files: number; dirs: number; bytes: number } | null>(null)

  // 恢复完成后没有需要保留的内容，可直接关闭
  const dirty = result === null && (destDir !== '' || overwrite)
  const { cancel, confirmNode } = useDiscardGuard(dirty, onClose)

  async function submit() {
    setErr(null)
    setResult(null)
    setBusy(true)
    try {
      setResult(await api.restore(repoId, snap, { path, destDir: destDir.trim(), overwrite }))
    } catch (e) {
      setErr((e as Error).message)
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog
      open
      onOpenChange={(o) => !o && onClose()}
      title="恢复到…"
      description={<span className="break-all">源路径：/{path}</span>}
      className="max-w-md"
      dirty={dirty}
      footer={
        <>
          <Button onClick={() => void cancel()}>关闭</Button>
          <Button variant="primary" loading={busy} disabled={destDir.trim() === ''} onClick={submit}>
            开始恢复
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-4">
        <ErrorBar message={err} />
        {result && (
          <div role="status" className="rounded-xl bg-success-soft px-3 py-2 text-sm text-success">
            恢复完成：{result.files} 个文件，{result.dirs} 个目录，{formatBytes(result.bytes)}
          </div>
        )}
        <PathField
          label="目标目录"
          value={destDir}
          onChange={setDestDir}
          source={{ kind: 'local' }}
          placeholder="/path/to/restore"
          hint="服务器上的绝对路径"
        />
        <div className="flex items-center gap-2">
          <Switch id="restore-overwrite" checked={overwrite} onCheckedChange={setOverwrite} />
          <Label htmlFor="restore-overwrite">覆盖已存在的文件</Label>
        </div>
        {confirmNode}
      </div>
    </Dialog>
  )
}
