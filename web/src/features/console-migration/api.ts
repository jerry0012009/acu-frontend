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

export async function consoleMigrationRequest<T>(
  kind: 'user' | 'log',
  action: 'export' | 'import',
  payload: unknown
): Promise<T> {
  const response = await api.post<{ success: boolean; data: T; code?: string }>(
    `/api/${kind}/migration/${action}`,
    payload,
    {
      skipErrorHandler: true,
      skipBusinessError: true,
      headers: { 'Content-Type': 'application/json' },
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
