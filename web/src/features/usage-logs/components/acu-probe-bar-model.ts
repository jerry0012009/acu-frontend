import type { ACUMonitorProbeSummary, ACUProbeTimelineRange } from '../api'
import { probeTimelineSpec } from './acu-channel-health-model'

const CELL_MS = 2 * 60 * 60_000
const CELL_COUNT = 84

export type ProbeBarCell = { at: number; result: number }

export function buildProbeBars(
  summary: ACUMonitorProbeSummary,
  range: ACUProbeTimelineRange,
  protocol = 'all'
): Map<string, ProbeBarCell[]> {
  const byProfile = new Map<string, ProbeBarCell[]>()
  const { bucketMs, bucketCount } = probeTimelineSpec(range)
  const last = Math.floor(summary.endAt / bucketMs) * bucketMs
  const first = last - (bucketCount - 1) * bucketMs
  const firstSlot = CELL_COUNT - 1 + (first - summary.endAt) / CELL_MS
  const empty = () =>
    Array.from({ length: bucketCount }, (_, index) => ({
      at: first + index * bucketMs,
      result: 0,
    }))
  const sources =
    protocol === 'all'
      ? Object.values(summary.byProtocol)
      : [summary.byProtocol[protocol] ?? {}]
  for (const profiles of sources) {
    for (const [id, series] of Object.entries(profiles)) {
      const cells = byProfile.get(id) ?? empty()
      for (let index = 0; index < bucketCount; index++) {
        const start = firstSlot + (index * bucketMs) / CELL_MS
        for (let offset = 0; offset < bucketMs / CELL_MS; offset++) {
          const value = Number(series[start + offset])
          if (value >= 1 && value <= 3) cells[index].result |= value
        }
      }
      byProfile.set(id, cells)
    }
  }
  byProfile.set('', empty())
  return byProfile
}

export function mergeProbeBars(
  profileIds: string[],
  bars: ReadonlyMap<string, ProbeBarCell[]>
): ProbeBarCell[] | undefined {
  return bars.get('')?.map(({ at }, index) => ({
    at,
    result: profileIds.reduce(
      (result, id) => result | (bars.get(id)?.[index]?.result ?? 0),
      0
    ),
  }))
}
