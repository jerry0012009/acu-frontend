import { useQuery } from '@tanstack/react-query'

import { api } from '@/lib/api'

import type { probeACUExecutionProfileById } from '../api'

export type ProbeProtocol = Parameters<typeof probeACUExecutionProfileById>[1]

export type SupplierProfile = {
  id: string
  model: string
  upstreamModel: string
  protocols: ProbeProtocol[]
  routingEnabled?: boolean
  health: 'eligible' | 'degraded' | 'temporarily_unavailable' | 'disabled'
  cooldownUntil: string | null
  lastError: string | null
  recentSuccessRate: number | null
  weight: number
  costStatus: string | null
  revision: string
  multiplier: number | null
  creditsPerCny: number | null
  inheritedMultiplier: number | null
  baseMultiplier?: number | null
  inheritedCreditsPerCny: number | null
  multiplierOverride: number | null
  creditsOverride: number | null
  officialMultiplier: number | null
  multiplierPerCashRate: number | null
}

export const supplierProfilesEndpoint =
  '/api/log/acu-channel-monitor/supplier-profiles'

export const supplierCostAmount = (value: number | null) =>
  value == null ? '—' : Number(value.toPrecision(8)).toString()

export const supplierCostRatio = (value: number | null) =>
  value == null ? '—' : `×${supplierCostAmount(value)}`

export function useSupplierProfiles(channel: string, enabled = true) {
  return useQuery({
    queryKey: ['acu-supplier-profiles', channel],
    queryFn: async ({ signal }) => {
      const { data } = await api.get<{
        success: boolean
        data: SupplierProfile[]
      }>(supplierProfilesEndpoint, {
        params: { channel },
        signal,
        disableDuplicate: true,
        timeout: 10_000,
      })
      if (!data.success) throw new Error('Could not load channel profiles')
      return data.data
    },
    staleTime: 15_000,
    enabled,
    retry: false,
  })
}

export function previewChannelOfficialCost(
  profile: SupplierProfile,
  multiplier: string | null,
  creditsPerCny: string
): number | null {
  const credits = Number(creditsPerCny)
  const override = multiplier === null ? null : Number(multiplier)
  const validRate = (rate: number) => rate >= 1e-6 && rate <= 10000
  if (!validRate(credits) || (override !== null && !validRate(override))) {
    return null
  }
  const effectiveMultiplier =
    profile.multiplierOverride ?? override ?? profile.baseMultiplier
  const effectiveCredits = profile.creditsOverride ?? credits
  if (
    effectiveMultiplier == null ||
    effectiveCredits <= 0 ||
    profile.multiplierPerCashRate == null
  ) {
    return null
  }
  const result =
    (profile.multiplierPerCashRate * effectiveMultiplier) / effectiveCredits
  return Number.isFinite(result) ? result : null
}
