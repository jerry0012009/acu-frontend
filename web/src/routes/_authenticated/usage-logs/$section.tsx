import { createFileRoute, redirect } from '@tanstack/react-router'
import z from 'zod'

import { UsageLogs } from '@/features/usage-logs'
import {
  isUsageLogsSectionId,
  USAGE_LOGS_DEFAULT_SECTION,
} from '@/features/usage-logs/section-registry'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

const logTypeValues = ['0', '1', '2', '3', '4', '5', '6', '7'] as const
const logTypeSearchSchema = z
  .preprocess((value) => {
    if (value == null || value === '') return undefined
    return Array.isArray(value) ? value : [value]
  }, z.array(z.enum(logTypeValues)).optional())
  .catch([])

const usageLogsSearchSchema = z.object({
  page: z.number().optional().catch(1),
  pageSize: z.number().optional().catch(undefined),
  type: logTypeSearchSchema.optional(),
  filter: z.string().optional().catch(''),
  model: z.string().optional().catch(''),
  token: z.string().optional().catch(''),
  channel: z.string().optional().catch(''),
  group: z.string().optional().catch(''),
  username: z.string().optional().catch(''),
  requestId: z.string().optional().catch(''),
  upstreamRequestId: z.string().optional().catch(''),
  monitorLine: z.string().optional().catch(''),
  monitorModel: z.string().optional().catch(''),
  monitorProtocol: z
    .enum(['responses', 'messages', 'chat_completions', 'gemini'])
    .optional()
    .catch(undefined),
  monitorTab: z
    .enum([
      'current',
      'probes',
      'history',
      'inventory',
      'models',
      'suppliers',
      'retail-pricing',
      'routing',
    ])
    .optional()
    .catch(undefined),
  startTime: z.number().optional(),
  endTime: z.number().optional(),
})

export const Route = createFileRoute('/_authenticated/usage-logs/$section')({
  beforeLoad: ({ params, search }) => {
    if (
      params.section === 'channel-monitor' &&
      search.monitorTab === 'retail-pricing' &&
      useAuthStore.getState().auth.user?.role !== ROLE.SUPER_ADMIN
    ) {
      throw redirect({ to: '/403' })
    }
    if (!isUsageLogsSectionId(params.section)) {
      throw redirect({
        to: '/usage-logs/$section',
        params: { section: USAGE_LOGS_DEFAULT_SECTION },
      })
    }
    if (
      ['drawing', 'task'].includes(params.section) &&
      (useAuthStore.getState().auth.user?.role ?? ROLE.GUEST) < ROLE.ADMIN
    ) {
      throw redirect({
        to: '/usage-logs/$section',
        params: { section: 'common' },
      })
    }
    // type 仅 common 使用，非 common 时清掉 URL 里的 type
    const hasTypeSearch = Array.isArray(search?.type)
      ? search.type.length > 0
      : search?.type != null && search.type !== ''
    if (params.section !== 'common' && hasTypeSearch) {
      throw redirect({
        to: '/usage-logs/$section',
        params: { section: params.section },
        search: { ...search, type: undefined },
        replace: true,
      })
    }
  },
  validateSearch: usageLogsSearchSchema,
  component: UsageLogs,
})
