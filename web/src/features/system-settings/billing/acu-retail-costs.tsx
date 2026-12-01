import { useQuery } from '@tanstack/react-query'

import { api } from '@/lib/api'

export type CostRow = {
  modelId: string
  kind: 'model' | 'private' | 'judge' | 'probe' | 'image' | 'video'
  calls: number
  revenueCny: string
  costCny: string
  comparableCostCny: string
  referenceCny: string
}

export type RankedProfile = {
  executionProfileId: string
  modelId: string
  channel: string
  protocols: string[] | null
  rank: number | null
  costMultiplier: number | null
  eligibility: string
  state: string
  cooldownUntil: string | null
  weight: number
}

export function groupByModel<T extends { modelId: string }>(rows: T[]) {
  const grouped = new Map<string, T[]>()
  for (const row of rows) {
    const existing = grouped.get(row.modelId)
    if (existing) existing.push(row)
    else grouped.set(row.modelId, [row])
  }
  return grouped
}

export async function pricingData<T>(
  path: string,
  signal: AbortSignal,
  days?: number
) {
  const { data } = await api.get<{
    success: boolean
    data: T
    message?: string
  }>(path, {
    signal,
    params: { days },
    timeout: 38_000,
    disableDuplicate: true,
    skipBusinessError: true,
    skipErrorHandler: true,
  })
  if (!data.success) throw new Error(data.message || 'Pricing data unavailable')
  return data.data
}

export function useRetailCostReports(days: number) {
  const history = useQuery({
    queryKey: ['acu-retail-costs', days],
    queryFn: ({ signal }) =>
      pricingData<{ rows: CostRow[] }>(
        '/api/option/acu-retail-pricing?view=paid',
        signal,
        days
      ),
    staleTime: 120_000,
    retry: false,
  })
  const media = useQuery({
    queryKey: ['acu-retail-media-costs', days],
    queryFn: ({ signal }) =>
      pricingData<{ rows: CostRow[] }>(
        '/api/option/acu-retail-media-economics',
        signal,
        days
      ),
    staleTime: 120_000,
    retry: false,
  })
  const ranks = useQuery({
    queryKey: ['acu-retail-profile-ranks'],
    queryFn: ({ signal }) =>
      pricingData<{ profiles: RankedProfile[]; generatedAt: string }>(
        '/api/option/acu-retail-profile-ranks',
        signal
      ),
    staleTime: 15_000,
    retry: false,
  })
  return { history, media, ranks }
}

export function paidCostTotals(rows: CostRow[]) {
  const totals = { calls: 0, revenue: 0, cost: 0, matched: 0, reference: 0 }
  for (const row of rows) {
    if (row.kind === 'probe') continue
    totals.calls += row.calls
    totals.revenue += Number(row.revenueCny)
    totals.cost += Number(row.costCny)
    totals.matched += Number(row.comparableCostCny)
    totals.reference += Number(row.referenceCny)
  }
  const multiplier =
    totals.reference > 0 && totals.matched > 0
      ? totals.matched / totals.reference
      : null
  const suggested =
    multiplier === null
      ? null
      : Math.ceil(multiplier * 1.25 * 1000 - 1e-10) / 1000
  return { ...totals, multiplier, suggested }
}

export function costMultiplier(value: number | null | undefined, digits = 4) {
  return value == null || !Number.isFinite(value)
    ? '—'
    : `×${value.toFixed(digits)}`
}
