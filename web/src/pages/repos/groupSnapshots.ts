import type { Snapshot } from '../../api'

export interface VersionGroup {
  label: string
  snaps: Snapshot[]
}

/** 按来源分组：任务名优先，否则用源路径；组内按时间倒序，组按最新版本倒序 */
export function groupSnapshots(snaps: Snapshot[], sourceName: (source: string) => string | undefined): VersionGroup[] {
  const byLabel = new Map<string, Snapshot[]>()
  for (const s of snaps) {
    const label = sourceName(s.source) ?? s.source
    byLabel.set(label, [...(byLabel.get(label) ?? []), s])
  }
  const time = (s: Snapshot) => Date.parse(s.startTime) || 0
  return [...byLabel.entries()]
    .map(([label, list]) => ({ label, snaps: [...list].sort((a, b) => time(b) - time(a)) }))
    .sort((a, b) => time(b.snaps[0]) - time(a.snaps[0]))
}
