import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { publicChannelAlias } from '@/features/acu/lib/public-channel-alias'
import { api } from '@/lib/api'
import { formatMultiplier } from '@/lib/format'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { getACUChannelMonitor } from '../api'
import { acuLogProfileName, type acuLogProfile } from '../lib/acu-log-view'
import { useSupplierProfiles } from '../lib/acu-supplier-profiles'
import { monitorStateLabel } from './acu-monitor-presentation'

type Target = NonNullable<ReturnType<typeof acuLogProfile>>
type PeriodRow = {
  channelId: string
  chargeCny: string
  missingCnySnapshots?: number
}
type SupplierChannel = { id: string; name: string }

function ProfileContent(props: { target: Target }) {
  const { t } = useTranslation()
  const root = useAuthStore((s) => (s.auth.user?.role ?? 0) >= ROLE.SUPER_ADMIN)
  const monitor = useQuery({
    queryKey: [
      'acu-channel-monitor',
      '24h',
      'balanced',
      'standard',
      '48h',
      'all',
    ],
    queryFn: ({ signal }) =>
      getACUChannelMonitor('24h', 'balanced', 'standard', '48h', 'all', {
        view: 'overview',
        signal,
      }),
    staleTime: 60_000,
    retry: false,
  })
  const profile = monitor.data?.data?.profiles.find(
    (p) => p.executionProfileId === props.target.id
  )
  const channel = profile?.channel ?? props.target.channel ?? ''
  const suppliers = useSupplierProfiles(channel, root && !!channel)
  const cost = suppliers.data?.find((p) => p.id === props.target.id)
  const balances = useQuery({
    queryKey: ['acu-supplier-balances'],
    queryFn: async ({ signal }) => {
      const response = await api.get<{
        success: boolean
        data: { channels: SupplierChannel[] }
      }>('/api/log/acu-channel-monitor/supplier-balances', {
        signal,
        timeout: 10_000,
      })
      if (!response.data.success) {
        throw new Error('Supplier balances unavailable')
      }
      return response.data.data
    },
    enabled: root,
    staleTime: 60_000,
    retry: false,
  })
  const [days, setDays] = useState<7 | 30>(7)
  const charges = useQuery({
    queryKey: ['acu-supplier-user-charges', days],
    queryFn: async ({ signal }) => {
      const response = await api.get<{ success: boolean; data: PeriodRow[] }>(
        '/api/log/acu-channel-monitor/supplier-user-charges',
        { params: { days }, signal, timeout: 55_000, disableDuplicate: true }
      )
      if (!response.data.success) {
        throw new Error('Supplier user charges unavailable')
      }
      return response.data.data
    },
    enabled: root && !!channel,
    staleTime: 120_000,
    retry: false,
  })
  const period = useQuery({
    queryKey: ['acu-log-profile-cost', props.target.id, days],
    queryFn: async ({ signal }) => {
      const response = await api.get<{
        success: boolean
        data: { costCny: string; incomplete: number }
      }>('/api/log/acu-profile-period-cost', {
        params: { days, profile: props.target.id },
        signal,
        timeout: 14_000,
        skipErrorHandler: true,
      })
      if (!response.data.success) throw new Error('Profile cost unavailable')
      return response.data.data
    },
    enabled: root,
    staleTime: 120_000,
    retry: false,
  })
  const cash = (value: string | number | null | undefined) =>
    value == null ? '—' : `¥${value}`
  let periodCost = cash(period.data?.costCny)
  if (period.isPending) periodCost = t('Loading…')
  if (period.isError) periodCost = t('Unavailable')
  const provider = profile?.provider ?? props.target.provider
  const channelName =
    balances.data?.channels.find((item) => item.id === channel)?.name ??
    props.target.name
  const charge = charges.data?.find((row) => row.channelId === channel)
  const rows = [
    [t('Execution Profile'), props.target.id],
    [t('Supplier'), provider ?? '—'],
    [
      t('Channel'),
      channelName && channelName !== channel
        ? channelName
        : publicChannelAlias(provider, channel),
    ],
    [t('Model'), profile?.canonicalModel ?? props.target.model ?? '—'],
    [
      t('Protocol'),
      props.target.protocol ?? profile?.protocol.join(', ') ?? '—',
    ],
    [t('Health'), profile ? monitorStateLabel(profile.state, t) : '—'],
    [
      t('Recent success rate'),
      profile && profile.requestCount > 0
        ? `${((100 * profile.successCount) / profile.requestCount).toFixed(1)}% (${profile.successCount}/${profile.requestCount})`
        : '—',
    ],
    ...(root
      ? [
          [
            t('Current supplier cost vs. official API price'),
            formatMultiplier(profile?.supplierCostFactor, '×') ?? '—',
          ],
        ]
      : []),
    [
      t('Supplier billing multiplier'),
      cost?.multiplier != null ? `×${cost.multiplier}` : '—',
    ],
    [t('USD credits per CNY'), cost?.creditsPerCny ?? '—'],
    [t('Actual provider cash cost (CNY)'), cash(props.target.cost)],
  ]
  return (
    <div className='space-y-3 text-sm'>
      <dl className='grid grid-cols-[minmax(0,1fr)_minmax(0,1.5fr)] gap-x-3 gap-y-1.5'>
        {rows.map(([label, value]) => (
          <div className='contents' key={label}>
            <dt className='text-muted-foreground'>{label}</dt>
            <dd className='break-all'>{value}</dd>
          </div>
        ))}
      </dl>
      {monitor.isPending && <p role='status'>{t('Loading Profile health…')}</p>}
      {(monitor.isError || monitor.data?.success === false) && (
        <p role='status'>{t('Profile health unavailable')}</p>
      )}
      {root && (
        <section className='space-y-2 border-t pt-2'>
          <label>
            {t('Cost period')}{' '}
            <select
              value={days}
              onChange={(e) => setDays(e.target.value === '30' ? 30 : 7)}
            >
              <option value={7}>{t('7 days')}</option>
              <option value={30}>{t('30 days')}</option>
            </select>
          </label>
          <p>
            {t('Recent user payments (channel)')}:{' '}
            {charges.isPending ? t('Loading…') : cash(charge?.chargeCny)}{' '}
            {charge?.missingCnySnapshots ? `(${t('Partial data')})` : ''}
          </p>
          <p>
            {t('Recent Profile cash cost')}: {periodCost}{' '}
            {period.data?.incomplete ? `(${t('Partial data')})` : ''}
          </p>
        </section>
      )}
    </div>
  )
}

export function ACULogProfile(props: { target: Target; visible?: boolean }) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  if (props.visible === false) return <span>••••</span>
  const label = acuLogProfileName(props.target) ?? t('Execution Profile')
  return (
    <>
      <button
        type='button'
        className='text-info block max-w-full truncate text-left text-xs hover:underline'
        title={label}
        onClick={() => setOpen(true)}
      >
        {label}
      </button>
      {open && (
        <Dialog
          title={label}
          description={t('Execution Profile')}
          open={open}
          onOpenChange={setOpen}
        >
          <ProfileContent target={props.target} />
        </Dialog>
      )}
    </>
  )
}
