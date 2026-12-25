export type SupplierTokenUsageRow = {
  channelId: string
  provider?: string
  tokenCount?: number
  requestCount?: number
  latestAt?: number
}

export function isManagedSub2API(row: SupplierTokenUsageRow) {
  return `${row.provider ?? ''} ${row.channelId}`
    .toLowerCase()
    .includes('sub2api')
}
