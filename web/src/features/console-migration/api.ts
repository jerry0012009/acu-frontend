import { z } from 'zod'

import { api } from '@/lib/api'

export const migrationUsersSchema = z.strictObject({
  version: z.literal(1),
  source: z.string().regex(/^[a-f0-9]{32}$/),
  quota_per_unit: z.number().positive(),
  users: z
    .array(
      z.strictObject({
        id: z.number().int().positive(),
        username: z.string().optional(),
        quota: z.number().int().nonnegative(),
        enabled: z.boolean(),
      })
    )
    .min(1)
    .max(100),
})

export type MigrationUsers = z.infer<typeof migrationUsersSchema>
export type MigrationUser = MigrationUsers['users'][number]

export type MigrationHistoryTarget = {
  id: number
  username: string
  confirmation: string
}

export async function getMigrationHistoryTarget(id: number) {
  const { data } = await api.get<{
    success: boolean
    code?: string
    data: MigrationHistoryTarget
  }>('/api/log/migration/target', {
    params: { target_user_id: id },
    skipErrorHandler: true,
    skipBusinessError: true,
  })
  if (!data.success) throw new Error(data.code)
  return data.data
}

type MigrationTarget = {
  source_user_id: number
  target_user_id: number
  username: string
  password: string
  mode: string
  balance: string
}

export function importMigrationAccounts(
  rawPackage: string,
  targets: MigrationTarget[]
) {
  return consoleMigrationRequest<
    { source_user_id: number; target_user_id: number }[]
  >(
    'user',
    'import',
    `{"package":${rawPackage},"targets":${JSON.stringify(targets)}}`
  )
}

export function parseMigrationUserIds(value: string): number[] {
  const parts = value.trim().split(/[\s,，]+/)
  const ids = parts.map(Number)
  if (
    parts.length <= 100 &&
    parts.every((part) => /^[1-9]\d*$/.test(part)) &&
    ids.every((id) => id <= 2147483647) &&
    new Set(ids).size === ids.length
  ) {
    return ids
  }
  return []
}

export function parseMigrationHistoryRange(
  startValue: string,
  endValue: string,
  now = Date.now()
): { start: number; end: number } | undefined {
  const startMilliseconds = Date.parse(startValue)
  const endMilliseconds = Date.parse(endValue)
  if (
    !Number.isFinite(startMilliseconds) ||
    !Number.isFinite(endMilliseconds)
  ) {
    return undefined
  }

  const start = Math.floor(startMilliseconds / 1000)
  const end = Math.min(
    Math.floor(endMilliseconds / 1000),
    Math.floor(now / 1000)
  )
  return start < end ? { start, end } : undefined
}

export async function consoleMigrationRequest<T>(
  kind: 'user' | 'log',
  action: 'export' | 'import',
  payload: unknown,
  target?: MigrationHistoryTarget
): Promise<T> {
  const response = await api.post<{ success: boolean; data: T; code?: string }>(
    `/api/${kind}/migration/${action}`,
    payload,
    {
      skipErrorHandler: true,
      skipBusinessError: true,
      headers: { 'Content-Type': 'application/json' },
      params: target && {
        target_user_id: target.id,
        confirmation: target.confirmation,
      },
    }
  )
  if (!response.data.success) throw new Error(response.data.code)
  return response.data.data
}

export function downloadMigrationPackage(kind: 'user' | 'log', data: unknown) {
  const url = URL.createObjectURL(
    new Blob([JSON.stringify(data)], { type: 'application/json' })
  )
  const link = document.createElement('a')
  link.href = url
  link.download = `console-migration-${kind}.json`
  link.click()
  window.setTimeout(() => URL.revokeObjectURL(url), 1000)
}
