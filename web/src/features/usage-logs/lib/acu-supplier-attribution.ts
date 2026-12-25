export type SupplierUserCharge = {
  channelId: string
  provider?: string
  chargeCny: string
  missingCnySnapshots: number
  tokenCount?: number
  requestCount?: number
  latestAt?: number
}

export type SupplierPeriodCost = {
  channelId: string
  endpoint?: string
  kind: 'model' | 'private' | 'judge' | 'probe' | 'image' | 'video'
  costCny: string
  incomplete: string
  mediaChargeCny?: string
  model?: string | null
  profileId?: string | null
  provider?: string | null
  walletId?: string | null
  source?: 'failed_attempt' | null
}

export function supplierCostOwner(
  row: SupplierPeriodCost,
  bindings: ReadonlyMap<string, string | null>,
  endpointWallets: ReadonlyMap<string, ReadonlySet<string | null>>
): string | null | undefined {
  const owners = row.endpoint ? endpointWallets.get(row.endpoint) : undefined
  if (owners?.size === 1) return owners.values().next().value
  if (row.channelId) return bindings.get(row.channelId)
  if (row.endpoint) return undefined
  return row.walletId
}
