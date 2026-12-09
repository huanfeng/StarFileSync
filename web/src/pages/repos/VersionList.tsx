import { cn } from '../../lib/cn'
import type { Snapshot } from '../../api'
import { formatBytes, formatTime } from '../../components/format'
import { Badge } from '../../components/ui/badge'
import type { VersionGroup } from './groupSnapshots'

export function VersionList({
  groups,
  selectedId,
  onSelect,
}: {
  groups: VersionGroup[]
  selectedId: string
  onSelect: (s: Snapshot) => void
}) {
  return (
    <div className="flex flex-col gap-4">
      {groups.map((g) => (
        <section key={g.label} aria-label={g.label} className="flex flex-col gap-1">
          <h3 className="break-all px-1 text-xs font-medium text-muted">{g.label}</h3>
          {g.snaps.map((s) => (
            <button
              key={s.id}
              type="button"
              aria-current={s.id === selectedId}
              onClick={() => onSelect(s)}
              className={cn(
                'flex flex-col gap-0.5 rounded-sm border border-transparent px-2 py-1.5 text-left text-sm hover:bg-surface-hover',
                s.id === selectedId && 'border-border bg-surface-hover',
              )}
            >
              <span className="flex items-center gap-2">
                {formatTime(s.startTime)}
                {s.partial && <Badge tone="warning">部分</Badge>}
              </span>
              <span className="text-xs text-muted">
                {s.files} 个文件 · {formatBytes(s.bytes)}
              </span>
            </button>
          ))}
        </section>
      ))}
    </div>
  )
}
