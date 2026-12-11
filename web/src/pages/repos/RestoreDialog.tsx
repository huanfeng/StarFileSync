import { useState } from 'react'
import { api } from '../../api'
import { formatBytes } from '../../components/format'
import { PathField } from '../../components/PathField'
import { Button } from '../../components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '../../components/ui/dialog'
import { Label } from '../../components/ui/label'
import { Switch } from '../../components/ui/switch'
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
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent className="max-w-md">
        <DialogHeader>
          <DialogTitle>恢复到…</DialogTitle>
          <DialogDescription className="break-all">源路径：/{path}</DialogDescription>
        </DialogHeader>
        <ErrorBar message={err} />
        {result && (
          <div role="status" className="rounded-sm bg-success-soft px-3 py-2 text-sm text-success">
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
        <DialogFooter>
          <Button onClick={onClose}>关闭</Button>
          <Button variant="primary" disabled={busy || destDir.trim() === ''} onClick={submit}>
            开始恢复
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
