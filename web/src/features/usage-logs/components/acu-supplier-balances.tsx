import {
  skipToken,
  useMutation,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query'
import {
  ChartNoAxesColumn,
  List,
  ExternalLink,
  History,
  Link2,
  Pencil,
  Plus,
  RefreshCw,
  Wallet,
} from 'lucide-react'
import { useId, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button, buttonVariants } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'
import { toIntlLocale } from '@/i18n/languages'
import { api } from '@/lib/api'

import { updateACUChannelConnection } from '../api'
import {
  supplierCostOwner,
  type SupplierPeriodCost,
  type SupplierUserCharge,
} from '../lib/acu-supplier-attribution'
import { ACUSupplierChannelCostPreview } from './acu-supplier-channel-cost-preview'
import { ACUSupplierDetail } from './acu-supplier-detail'
import { ACUSupplierEconomics } from './acu-supplier-economics'
import { ACUSupplierProfileCosts } from './acu-supplier-profile-costs'
import { ACUSupplierTokenShare } from './acu-supplier-token-share'
import { ACUSupplierUnassigned } from './acu-supplier-unassigned'

type WalletRow = {
  id: string
  name: string
  website: string
  balanceCny: string | null
  calibratedAt: string | null
  lowBalanceCny: string
}

type SupplierData = {
  wallets: WalletRow[]
  channels: {
    id: string
    name: string
    endpoints: string[]
    apiKeyMasked?: string | null
    walletId: string | null
    minMultiplier: string | null
    maxMultiplier: string | null
    creditsPerCny: string | null
    costOverride: string | null
  }[]
}

type Edit =
  | {
      action: 'save'
      id?: string
      name: string
      website: string
      lowBalanceCny: string
    }
  | {
      action: 'calibrate'
      calibrationMode: 'absolute'
      id: string
      balanceCny: string
      note: string
      expectedCalibratedAt: string | null
    }
  | { action: 'channel-name'; channelId: string; displayName: string }
  | {
      action: 'channel-cost'
      channelId: string
      multiplier: string | null
      creditsPerCny: string
    }

type Change =
  | Edit
  | { action: 'bind'; channelId: string; walletId: string | null }
const endpoint = '/api/log/acu-channel-monitor/supplier-balances'
const queryKey = ['acu-supplier-balances']
const unverifiedKey = ['acu-unverified-calibrations']
type Unverified = Record<string, Extract<Edit, { action: 'calibrate' }>>

export function ACUSupplierBalances() {
  const { t, i18n } = useTranslation()
  const queryClient = useQueryClient()
  const fieldId = useId()
  const [edit, setEdit] = useState<Edit>()
  // Keep the original intent across dialog and supplier-tab remounts in this session.
  const { data: unverified = {} } = useQuery<Unverified>({
    queryKey: unverifiedKey,
    queryFn: skipToken,
    gcTime: Infinity,
  })
  function clearUnverified(id: string) {
    queryClient.setQueryData<Unverified>(unverifiedKey, (current) => {
      if (!current?.[id]) return current
      const next = { ...current }
      delete next[id]
      return next
    })
  }
  const [profileChannel, setProfileChannel] = useState<{
    id: string
    name: string
  }>()
  const [detail, setDetail] = useState<{
    wallet: WalletRow
    view: 'models' | 'calibrations'
  }>()
  const [chargeDays, setChargeDays] = useState<7 | 30>(7)
  const [start, setStart] = useState('')
  const [end, setEnd] = useState('')
  const [custom, setCustom] = useState<{ start: string; end: string }>()
  const validRange =
    !!start &&
    !!end &&
    start <= end &&
    Date.parse(end) - Date.parse(start) < 90 * 86_400_000
  const params = custom ?? { days: chargeDays }
  const periodKey = custom ? `${custom.start}:${custom.end}` : chargeDays
  const shortcutLabel = chargeDays === 7 ? t('Last 7 days') : t('Last 30 days')
  const periodLabel = custom ? `${custom.start} – ${custom.end}` : shortcutLabel
  const [unassignedOpen, setUnassignedOpen] = useState(false)
  const [channelFilter, setChannelFilter] = useState('')
  const channelFilterRef = useRef<HTMLInputElement>(null)
  const query = useQuery({
    queryKey,
    queryFn: async ({ signal }) => {
      const { data } = await api.get<{ success: boolean; data: SupplierData }>(
        endpoint,
        {
          signal,
          disableDuplicate: true,
          timeout: 8000,
          skipBusinessError: true,
          skipErrorHandler: true,
        }
      )
      if (!data.success) throw new Error('Supplier balances unavailable')
      return data.data
    },
    staleTime: 15_000,
    refetchInterval: 30_000,
  })
  const charges = useQuery({
    queryKey: ['acu-supplier-user-charges', 'with-tokens', periodKey],
    staleTime: 10 * 60_000,
    retry: false,
    queryFn: async ({ signal }) => {
      const { data } = await api.get<{
        success: boolean
        message?: string
        data: SupplierUserCharge[]
      }>('/api/log/acu-channel-monitor/supplier-user-charges', {
        params: { ...params, include_tokens: true },
        signal,
        disableDuplicate: true,
        timeout: 55_000,
      })
      if (!data.success) throw new Error(data.message)
      return data.data
    },
  })
  const costs = useQuery({
    queryKey: ['acu-supplier-period-costs', periodKey],
    staleTime: 120_000,
    retry: false,
    queryFn: async ({ signal }) => {
      const { data } = await api.get<{
        success: boolean
        message?: string
        data: SupplierPeriodCost[]
      }>('/api/log/acu-channel-monitor/supplier-period-costs', {
        params,
        signal,
        timeout: 28_000,
      })
      if (!data.success) throw new Error(data.message)
      return data.data
    },
  })
  const mutation = useMutation({
    retry: false,
    mutationFn: async (change: Change) => {
      if (change.action === 'channel-name') {
        const result = await updateACUChannelConnection(change.channelId, {
          displayName: change.displayName.trim(),
        })
        if (result.data?.displayName !== change.displayName.trim()) {
          throw new Error('Channel rename was not applied')
        }
        return
      }
      const { data } = await api.put<{ success: boolean; code?: string }>(
        endpoint,
        change,
        {
          timeout: 36_000,
          skipBusinessError: change.action === 'calibrate',
          skipErrorHandler: change.action === 'calibrate',
        }
      )
      if (!data.success) {
        throw new Error(data.code ?? 'Supplier wallet update failed')
      }
    },
    onSuccess: async (_, change) => {
      if (change.action === 'calibrate') {
        clearUnverified(change.id)
        setEdit(undefined)
        toast.success(t('Saved successfully'))
        void queryClient.invalidateQueries({ queryKey })
        void queryClient.invalidateQueries({
          queryKey: ['acu-supplier-detail', change.id],
        })
        return
      }
      await queryClient.invalidateQueries({ queryKey })
      if (
        change.action === 'channel-cost' ||
        change.action === 'channel-name'
      ) {
        void queryClient.invalidateQueries({
          queryKey: ['acu-supplier-profiles', change.channelId],
        })
        void queryClient.invalidateQueries({
          queryKey: ['acu-channel-monitor'],
        })
        void queryClient.invalidateQueries({
          queryKey: ['acu-execution-profiles'],
        })
      }
      if (change.action === 'bind') {
        await queryClient.invalidateQueries({
          queryKey: ['acu-supplier-detail'],
        })
      }
      setEdit(undefined)
    },
    onError: (error, change) => {
      if (change.action !== 'calibrate') {
        toast.error(t('Could not update supplier balance settings.'))
      } else if (
        error.message !== 'calibration_not_saved' &&
        error.message !== 'calibration_reload'
      ) {
        if (error.message !== 'calibration_changed') {
          queryClient.setQueryData<Unverified>(unverifiedKey, (current) => ({
            ...current,
            [change.id]: change,
          }))
        }
        void queryClient.invalidateQueries({ queryKey })
        void queryClient.invalidateQueries({
          queryKey: ['acu-supplier-detail', change.id],
        })
      }
    },
  })
  const amount = (value: string | null) =>
    value?.replace(/(\.\d*?)0+$/, '$1').replace(/\.$/, '') ?? '—'
  const wallets = query.data?.wallets ?? []
  const chargeAvailable =
    !!charges.data &&
    !!costs.data &&
    (!custom ||
      charges.data.length > 0 ||
      costs.data.some((row) => row.mediaChargeCny !== undefined))
  const costAvailable = !!costs.data && (!custom || costs.data.length > 0)
  const bindings = new Map(
    query.data?.channels.map((channel) => [channel.id, channel.walletId])
  )
  const chargesByWallet = new Map<string, number>()
  const costsByWallet = new Map<string, number>()
  const endpointWallets = new Map<string, Set<string | null>>()
  for (const channel of query.data?.channels ?? []) {
    for (const endpoint of channel.endpoints) {
      const owners = endpointWallets.get(endpoint) ?? new Set<string | null>()
      owners.add(channel.walletId)
      endpointWallets.set(endpoint, owners)
    }
  }
  let unassignedCharges = 0
  const unassignedChargeRows: SupplierUserCharge[] = []
  let totalCharges = 0
  let missingCnySnapshots = 0
  for (const row of charges.data ?? []) {
    const amount = Number(row.chargeCny)
    const wallet = bindings.get(row.channelId)
    totalCharges += amount
    missingCnySnapshots += row.missingCnySnapshots
    if (wallet) {
      chargesByWallet.set(wallet, (chargesByWallet.get(wallet) ?? 0) + amount)
    } else {
      unassignedCharges += amount
      unassignedChargeRows.push(row)
    }
  }
  let totalCosts = 0
  let unassignedCosts = 0
  const unassignedCostRows: SupplierPeriodCost[] = []
  let incompleteCosts = 0
  const costByKind = new Map<SupplierPeriodCost['kind'], number>()
  for (const row of costs.data ?? []) {
    const wallet = supplierCostOwner(row, bindings, endpointWallets)
    const value = Number(row.costCny)
    totalCosts += value
    incompleteCosts += Number(row.incomplete)
    costByKind.set(row.kind, (costByKind.get(row.kind) ?? 0) + value)
    if (wallet) {
      costsByWallet.set(wallet, (costsByWallet.get(wallet) ?? 0) + value)
    } else {
      unassignedCosts += value
      unassignedCostRows.push(row)
    }
    if (row.mediaChargeCny !== undefined && charges.data) {
      const charge = Number(row.mediaChargeCny)
      totalCharges += charge
      if (wallet) {
        chargesByWallet.set(wallet, (chargesByWallet.get(wallet) ?? 0) + charge)
      } else {
        unassignedCharges += charge
      }
    }
  }
  const costLabels = {
    model: t('Model'),
    private: 'Private ACU',
    judge: 'Judge',
    probe: t('Probe'),
    image: t('Image'),
    video: t('Video'),
  }
  const search = channelFilter.trim().toLowerCase()
  const walletNames = new Map(wallets.map((wallet) => [wallet.id, wallet.name]))
  const channels = (query.data?.channels ?? []).filter(
    (channel) =>
      !search ||
      [
        channel.name,
        channel.id,
        ...channel.endpoints,
        channel.apiKeyMasked ?? '',
        walletNames.get(channel.walletId ?? '') ?? '',
      ].some((value) => value.toLowerCase().includes(search))
  )
  const cnyFormatter = new Intl.NumberFormat(
    toIntlLocale(i18n.resolvedLanguage || i18n.language),
    {
      style: 'currency',
      currency: 'CNY',
      maximumFractionDigits: 6,
    }
  )
  const cash = (value: string | null) =>
    value == null ? '—' : cnyFormatter.format(Number(value))
  const isLow = (wallet: WalletRow) =>
    Number(wallet.lowBalanceCny) > 0 &&
    wallet.balanceCny != null &&
    Number(wallet.balanceCny) <= Number(wallet.lowBalanceCny)
  const calibrationWallet =
    edit?.action === 'calibrate'
      ? wallets.find((wallet) => wallet.id === edit.id)
      : undefined
  const unresolved = edit?.action === 'calibrate' && !!unverified[edit.id]
  // Only the original dialog can retry an ambiguous response with its frozen
  // version. Reopening resets the mutation, but must not authorize a new PUT.
  const calibrationBlocked =
    edit?.action === 'calibrate' &&
    ((unresolved &&
      (mutation.isIdle ||
        mutation.error?.message === 'calibration_not_saved')) ||
      mutation.error?.message === 'calibration_changed' ||
      mutation.error?.message === 'calibration_reload')
  let calibrationWarning = ''
  if (unresolved) {
    calibrationWarning = t(
      'Calibration result unknown. Check calibration history before saving again.'
    )
  } else if (mutation.error?.message === 'calibration_not_saved') {
    calibrationWarning = t('Save failed, please retry')
  } else if (mutation.error?.message === 'calibration_changed') {
    calibrationWarning = t(
      'Calibration changed. Check calibration history before saving again.'
    )
  } else if (mutation.error?.message === 'calibration_reload') {
    calibrationWarning = t('Reload the page before calibrating again.')
  }
  let dialogTitle = t('Add supplier')
  if (edit?.action === 'calibrate') dialogTitle = t('Calibrate balance')
  else if (edit?.action === 'channel-name') dialogTitle = t('Rename channel')
  else if (edit?.action === 'channel-cost') {
    dialogTitle = t('Edit channel costs')
  } else if (edit?.id) dialogTitle = t('Edit supplier')
  return (
    <section className='min-w-0 space-y-4'>
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <h3 className='text-sm font-semibold'>{t('Supplier balances')}</h3>
        <div className='flex flex-wrap gap-2'>
          <a
            href='/usage-logs/channel-monitor?monitorTab=retail-pricing'
            className={buttonVariants({ size: 'sm', variant: 'outline' })}
          >
            <ExternalLink aria-hidden='true' />
            {t('Static model prices')}
          </a>
          <Button
            variant='outline'
            size='icon'
            aria-label={t('Refresh')}
            title={t('Refresh')}
            disabled={query.isFetching}
            onClick={() => void query.refetch()}
          >
            <RefreshCw />
          </Button>
          <Button
            size='sm'
            onClick={() =>
              setEdit({
                action: 'save',
                name: '',
                website: '',
                lowBalanceCny: '10',
              })
            }
          >
            <Plus />
            {t('Add supplier')}
          </Button>
        </div>
      </div>
      {query.isPending && <p role='status'>{t('Loading')}</p>}
      {query.isError && (
        <p role='alert' className='text-destructive text-sm'>
          {t('Could not load supplier balances.')}
        </p>
      )}
      {query.data && (
        <>
          <div className='flex flex-wrap items-center gap-x-3 gap-y-2'>
            <div
              role='group'
              aria-label={t('ACU user charge period')}
              className='flex gap-1'
            >
              <Button
                size='sm'
                variant={!custom && chargeDays === 7 ? 'default' : 'outline'}
                aria-pressed={!custom && chargeDays === 7}
                onClick={() => {
                  setCustom(undefined)
                  setChargeDays(7)
                }}
              >
                {t('Last 7 days')}
              </Button>
              <Button
                size='sm'
                variant={!custom && chargeDays === 30 ? 'default' : 'outline'}
                aria-pressed={!custom && chargeDays === 30}
                onClick={() => {
                  setCustom(undefined)
                  setChargeDays(30)
                }}
              >
                {t('Last 30 days')}
              </Button>
            </div>
            <form
              className='flex flex-wrap items-end gap-2'
              onSubmit={(event) => {
                event.preventDefault()
                if (validRange) setCustom({ start, end })
              }}
            >
              <label className='text-xs'>
                {t('Start date')}
                <Input
                  type='date'
                  className='h-8 w-auto'
                  value={start}
                  max={end || undefined}
                  onChange={(event) => setStart(event.target.value)}
                />
              </label>
              <label className='text-xs'>
                {t('End date')}
                <Input
                  type='date'
                  className='h-8 w-auto'
                  value={end}
                  min={start || undefined}
                  onChange={(event) => setEnd(event.target.value)}
                />
              </label>
              <Button
                size='sm'
                type='submit'
                variant='outline'
                disabled={!validRange}
              >
                {t('Apply')}
              </Button>
            </form>
            <span className='text-muted-foreground basis-full text-xs'>
              {periodLabel} ·{' '}
              {t(
                'Complete UTC days only (1–90 days, both dates inclusive; open and future days excluded)'
              )}
            </span>
            {custom && (
              <span className='text-muted-foreground basis-full text-xs'>
                {t(
                  'Historical totals reflect records still available. Empty history is not a verified zero.'
                )}
              </span>
            )}
            {!validRange && start && end && (
              <span className='text-destructive text-xs'>
                {t('Select a date range of 1 to 90 days')}
              </span>
            )}
            {(charges.isPending || costs.isPending) && (
              <span role='status'>{t('Loading')}</span>
            )}
            <ACUSupplierTokenShare
              rows={charges.data}
              periodLabel={periodLabel}
              isLoading={charges.isPending}
              isError={charges.isError}
            />
            {charges.isError && (
              <div className='flex items-center gap-2'>
                <span role='alert' className='text-destructive text-sm'>
                  {charges.error.message ===
                  'Supplier report timed out; select a shorter date range'
                    ? t(
                        'Supplier report timed out; select a shorter date range'
                      )
                    : t('Could not load ACU user charges.')}
                </span>
                <Button
                  size='sm'
                  variant='outline'
                  disabled={charges.isFetching}
                  onClick={() => void charges.refetch()}
                >
                  {t('Retry')}
                </Button>
              </div>
            )}
            {costs.isError && (
              <span role='alert' className='text-destructive text-sm'>
                {costs.error.message ===
                'Supplier report timed out; select a shorter date range'
                  ? t('Supplier report timed out; select a shorter date range')
                  : t('Could not load supplier period costs.')}
              </span>
            )}
          </div>
          <div className='overflow-x-auto rounded-md border'>
            <table className='w-full min-w-[630px] text-sm [&_td]:p-2 [&_th]:p-2 [&_th]:text-left'>
              <thead className='bg-muted/50'>
                <tr>
                  {[
                    'Supplier',
                    'Estimated balance',
                    'ACU user charges',
                    'Period supplier cost incl. estimates',
                    'Actions',
                  ].map((label) => (
                    <th key={label} scope='col'>
                      {t(label)}
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody className='divide-y'>
                {wallets.length === 0 && (
                  <tr>
                    <td colSpan={5} className='text-muted-foreground'>
                      {t('No suppliers configured')}
                    </td>
                  </tr>
                )}
                {wallets.map((wallet) => (
                  <tr key={wallet.id}>
                    <td>
                      <div className='max-w-52 font-medium break-all'>
                        {wallet.name}
                      </div>
                      <a
                        className='text-muted-foreground inline-flex items-center gap-1 text-xs underline'
                        href={wallet.website}
                        target='_blank'
                        rel='noreferrer'
                      >
                        {t('Official website')}
                        <ExternalLink className='size-3' />
                      </a>
                    </td>
                    <td
                      className={
                        isLow(wallet)
                          ? 'text-destructive font-semibold tabular-nums'
                          : 'tabular-nums'
                      }
                    >
                      {wallet.balanceCny == null
                        ? t('Not calibrated')
                        : cash(wallet.balanceCny)}
                      {isLow(wallet) && (
                        <div className='text-xs'>{t('Low balance')}</div>
                      )}
                    </td>
                    <td className='tabular-nums'>
                      {chargeAvailable
                        ? cnyFormatter.format(
                            chargesByWallet.get(wallet.id) ?? 0
                          )
                        : '—'}
                    </td>
                    <td className='tabular-nums'>
                      {costAvailable
                        ? cnyFormatter.format(costsByWallet.get(wallet.id) ?? 0)
                        : '—'}
                    </td>
                    <td>
                      <div className='flex flex-wrap gap-1'>
                        <Button
                          size='sm'
                          variant='outline'
                          onClick={() => {
                            mutation.reset()
                            setEdit(
                              unverified[wallet.id] ?? {
                                action: 'calibrate',
                                calibrationMode: 'absolute',
                                expectedCalibratedAt: wallet.calibratedAt,
                                id: wallet.id,
                                balanceCny: '',
                                note: '',
                              }
                            )
                          }}
                        >
                          <Wallet />
                          {t('Calibrate balance')}
                        </Button>
                        <Button
                          size='sm'
                          variant='outline'
                          onClick={() => setDetail({ wallet, view: 'models' })}
                        >
                          <ChartNoAxesColumn />
                          {t('Model details')}
                        </Button>
                        <Button
                          size='sm'
                          variant='outline'
                          onClick={() =>
                            setDetail({ wallet, view: 'calibrations' })
                          }
                        >
                          <History />
                          {t('Calibration history')}
                        </Button>
                        <Button
                          size='icon'
                          variant='ghost'
                          aria-label={`${t('Channel bindings')}: ${wallet.name}`}
                          title={t('Channel bindings')}
                          onClick={() => {
                            setChannelFilter(wallet.name)
                            channelFilterRef.current?.focus()
                          }}
                        >
                          <Link2 />
                        </Button>
                        <Button
                          size='icon'
                          variant='ghost'
                          aria-label={`${t('Edit')} ${wallet.name}`}
                          title={t('Edit')}
                          onClick={() =>
                            setEdit({
                              action: 'save',
                              id: wallet.id,
                              name: wallet.name,
                              website: wallet.website,
                              lowBalanceCny: wallet.lowBalanceCny,
                            })
                          }
                        >
                          <Pencil />
                        </Button>
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
              {(charges.data || costs.data) && (
                <tfoot className='border-t font-semibold'>
                  <tr>
                    <th scope='row' colSpan={2}>
                      {t('Without a supplier binding')}
                    </th>
                    <td className='tabular-nums'>
                      {chargeAvailable
                        ? cnyFormatter.format(unassignedCharges)
                        : '—'}
                    </td>
                    <td className='tabular-nums'>
                      {costAvailable
                        ? cnyFormatter.format(unassignedCosts)
                        : '—'}
                    </td>
                    <td>
                      <Button
                        size='sm'
                        variant='outline'
                        onClick={() => setUnassignedOpen(true)}
                      >
                        <List />
                        {t('Details')}
                      </Button>
                    </td>
                  </tr>
                  <tr>
                    <th scope='row' colSpan={2}>
                      {t('Period total')}
                    </th>
                    <td className='tabular-nums'>
                      {chargeAvailable
                        ? cnyFormatter.format(totalCharges)
                        : '—'}
                    </td>
                    <td className='tabular-nums'>
                      {costAvailable ? cnyFormatter.format(totalCosts) : '—'}
                    </td>
                    <td className='text-muted-foreground text-xs'>
                      {missingCnySnapshots > 0 &&
                        t('Settlements missing a CNY amount: {{count}}', {
                          count: missingCnySnapshots,
                        })}
                    </td>
                  </tr>
                </tfoot>
              )}
            </table>
          </div>
          {costs.data && (
            <div className='text-muted-foreground flex flex-wrap gap-x-4 gap-y-1 text-xs tabular-nums'>
              {[...costByKind].map(([kind, value]) => (
                <span key={kind}>
                  {costLabels[kind]}: {cnyFormatter.format(value)}
                </span>
              ))}
              {incompleteCosts > 0 && (
                <span>
                  {t('Incomplete cost records: {{count}}', {
                    count: incompleteCosts,
                  })}
                </span>
              )}
            </div>
          )}
          <ACUSupplierEconomics />
          <div className='flex flex-wrap items-center justify-between gap-2'>
            <h3 className='text-sm font-semibold'>{t('Channel bindings')}</h3>
            <Input
              ref={channelFilterRef}
              className='w-full sm:w-72'
              aria-label={t('Filter supplier channels')}
              placeholder={t('Filter supplier channels')}
              value={channelFilter}
              onChange={(event) => setChannelFilter(event.target.value)}
            />
          </div>
          <div className='overflow-x-auto rounded-md border'>
            <table className='w-full min-w-[580px] text-sm [&_td]:p-2 [&_th]:p-2 [&_th]:text-left'>
              <thead className='bg-muted/50'>
                <tr>
                  {[
                    'Channel',
                    'API endpoints',
                    'Masked API key',
                    'Upstream multiplier',
                    'Default USD credits per CNY',
                    'Supplier',
                    'Actions',
                  ].map((label) => (
                    <th key={label} scope='col'>
                      {t(label)}
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody className='divide-y'>
                {channels.length === 0 && (
                  <tr>
                    <td colSpan={7}>{t('No matching channels')}</td>
                  </tr>
                )}
                {channels.map((channel) => (
                  <tr key={channel.id}>
                    <td className='max-w-64 break-all'>
                      {channel.name}
                      <Button
                        size='icon-sm'
                        variant='ghost'
                        title={t('Rename channel')}
                        aria-label={`${t('Rename channel')}: ${channel.name}`}
                        onClick={() => {
                          mutation.reset()
                          setEdit({
                            action: 'channel-name',
                            channelId: channel.id,
                            displayName: channel.name,
                          })
                        }}
                      >
                        <Pencil />
                      </Button>
                      <div className='text-muted-foreground text-xs'>
                        {channel.id}
                      </div>
                    </td>
                    <td className='max-w-72 break-all'>
                      {channel.endpoints.map((url) => (
                        <div key={url}>{url}</div>
                      ))}
                    </td>
                    <td>
                      <code className='whitespace-nowrap'>
                        {channel.apiKeyMasked ?? '—'}
                      </code>
                    </td>
                    <td className='tabular-nums'>
                      {channel.minMultiplier == null
                        ? '—'
                        : `${amount(channel.minMultiplier)}×${channel.minMultiplier === channel.maxMultiplier ? '' : ` – ${amount(channel.maxMultiplier)}×`}`}
                      <Button
                        size='icon-sm'
                        variant='ghost'
                        aria-label={`${t('Edit channel costs')}: ${channel.name}`}
                        title={t('Edit channel costs')}
                        onClick={() => {
                          mutation.reset()
                          setEdit({
                            action: 'channel-cost',
                            channelId: channel.id,
                            multiplier: channel.costOverride ?? null,
                            creditsPerCny:
                              channel.creditsPerCny == null
                                ? ''
                                : Number(channel.creditsPerCny)
                                    .toFixed(10)
                                    .replace(/\.?0+$/, ''),
                          })
                        }}
                      >
                        <Pencil />
                      </Button>
                    </td>
                    <td className='tabular-nums'>
                      {amount(channel.creditsPerCny)}
                    </td>
                    <td>
                      <select
                        aria-label={`${t('Supplier')} ${channel.id}`}
                        className='bg-background max-w-48 rounded-md border p-1.5'
                        value={channel.walletId ?? ''}
                        disabled={wallets.length === 0 || mutation.isPending}
                        onChange={(event) =>
                          mutation.mutate({
                            action: 'bind',
                            channelId: channel.id,
                            walletId: event.target.value || null,
                          })
                        }
                      >
                        <option value=''>{t('Unbound')}</option>
                        {wallets.map((wallet) => (
                          <option key={wallet.id} value={wallet.id}>
                            {wallet.name}
                          </option>
                        ))}
                      </select>
                    </td>
                    <td>
                      <Button
                        size='sm'
                        variant='outline'
                        onClick={() => setProfileChannel(channel)}
                        aria-label={`${t('Channel Profiles')}: ${channel.name}`}
                      >
                        <List />
                        {t('Channel Profiles')}
                      </Button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </>
      )}
      {detail && (
        <ACUSupplierDetail
          wallet={detail.wallet}
          view={detail.view}
          params={params}
          periodLabel={periodLabel}
          onReviewed={
            unverified[detail.wallet.id]
              ? () => {
                  clearUnverified(detail.wallet.id)
                  setDetail(undefined)
                  void queryClient.invalidateQueries({ queryKey })
                }
              : undefined
          }
          onClose={() => setDetail(undefined)}
        />
      )}
      {unassignedOpen && (
        <ACUSupplierUnassigned
          periodLabel={periodLabel}
          costs={costs.data ? unassignedCostRows : undefined}
          charges={charges.data ? unassignedChargeRows : undefined}
          money={cnyFormatter}
          onClose={() => setUnassignedOpen(false)}
        />
      )}
      {profileChannel && (
        <ACUSupplierProfileCosts
          channel={profileChannel}
          onClose={() => setProfileChannel(undefined)}
        />
      )}
      <Dialog
        open={!!edit}
        onOpenChange={(open) => {
          if (!open && !mutation.isPending) setEdit(undefined)
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{dialogTitle}</DialogTitle>
          </DialogHeader>
          {edit && (
            <form
              className='space-y-3'
              onSubmit={(event) => {
                event.preventDefault()
                if (mutation.isPending || calibrationBlocked) return
                mutation.mutate(edit)
              }}
            >
              {edit.action === 'save' && (
                <>
                  <Label htmlFor={`${fieldId}-name`}>
                    {t('Supplier name')}
                  </Label>
                  <Input
                    id={`${fieldId}-name`}
                    required
                    maxLength={120}
                    value={edit.name}
                    onChange={(event) =>
                      setEdit({ ...edit, name: event.target.value })
                    }
                  />
                  <Label htmlFor={`${fieldId}-website`}>
                    {t('Official website')}
                  </Label>
                  <Input
                    id={`${fieldId}-website`}
                    required
                    type='url'
                    pattern='https://.*'
                    maxLength={300}
                    value={edit.website}
                    onChange={(event) =>
                      setEdit({ ...edit, website: event.target.value })
                    }
                  />
                  <Label htmlFor={`${fieldId}-threshold`}>
                    {t('Low balance threshold (0 disables alerts)')}
                  </Label>
                  <Input
                    id={`${fieldId}-threshold`}
                    required
                    inputMode='decimal'
                    pattern='[0-9]{1,12}(\.[0-9]{1,10})?'
                    value={edit.lowBalanceCny}
                    onChange={(event) =>
                      setEdit({
                        ...edit,
                        lowBalanceCny: event.target.value,
                      })
                    }
                  />
                </>
              )}
              {edit.action === 'channel-name' && (
                <>
                  <p className='text-muted-foreground text-xs wrap-anywhere'>
                    {edit.channelId}
                  </p>
                  <Label htmlFor={`${fieldId}-channel-name`}>
                    {t('Channel name')}
                  </Label>
                  <Input
                    id={`${fieldId}-channel-name`}
                    required
                    maxLength={200}
                    value={edit.displayName}
                    onChange={(event) =>
                      setEdit({ ...edit, displayName: event.target.value })
                    }
                  />
                </>
              )}
              {edit.action === 'channel-cost' && (
                <>
                  <p className='text-muted-foreground text-xs break-all'>
                    {edit.channelId}
                  </p>
                  <Label htmlFor={`${fieldId}-credits`}>
                    {t('USD credits per CNY')}
                  </Label>
                  <Input
                    id={`${fieldId}-credits`}
                    type='number'
                    min={0.000001}
                    max={10000}
                    step='any'
                    required
                    value={edit.creditsPerCny}
                    onChange={(event) =>
                      setEdit({ ...edit, creditsPerCny: event.target.value })
                    }
                  />
                  <Label
                    htmlFor={`${fieldId}-override`}
                    className='flex items-center gap-2'
                  >
                    <input
                      id={`${fieldId}-override`}
                      type='checkbox'
                      checked={edit.multiplier !== null}
                      onChange={(event) =>
                        setEdit({
                          ...edit,
                          multiplier: event.target.checked
                            ? (query.data?.channels.find(
                                (channel) => channel.id === edit.channelId
                              )?.minMultiplier ?? '')
                            : null,
                        })
                      }
                    />
                    {t('Override inherited profile multipliers')}
                  </Label>
                  {edit.multiplier !== null && (
                    <>
                      <Label htmlFor={`${fieldId}-multiplier`}>
                        {t('Upstream multiplier')}
                      </Label>
                      <Input
                        id={`${fieldId}-multiplier`}
                        type='number'
                        min={0.000001}
                        max={10000}
                        step='any'
                        required
                        value={edit.multiplier}
                        onChange={(event) =>
                          setEdit({ ...edit, multiplier: event.target.value })
                        }
                      />
                      {Number(edit.creditsPerCny) > 0 &&
                        Number(edit.multiplier) > 0 && (
                          <p className='text-muted-foreground text-xs'>
                            {t('Cost per nominal USD')}:{' '}
                            {cnyFormatter.format(
                              Number(edit.multiplier) /
                                Number(edit.creditsPerCny)
                            )}
                          </p>
                        )}
                    </>
                  )}
                  <ACUSupplierChannelCostPreview
                    channel={edit.channelId}
                    multiplier={edit.multiplier}
                    creditsPerCny={edit.creditsPerCny}
                  />
                </>
              )}
              {edit.action === 'calibrate' && (
                <>
                  <Label htmlFor={`${fieldId}-balance`}>
                    {t('Observed balance (CNY)')}
                  </Label>
                  <Input
                    id={`${fieldId}-balance`}
                    readOnly={unresolved}
                    disabled={mutation.isPending}
                    required
                    inputMode='decimal'
                    pattern='[0-9]{1,12}(\.[0-9]{1,10})?'
                    value={edit.balanceCny}
                    onChange={(event) =>
                      setEdit({ ...edit, balanceCny: event.target.value })
                    }
                  />
                  <Label htmlFor={`${fieldId}-note`}>
                    {t('Calibration note (optional)')}
                  </Label>
                  <Textarea
                    id={`${fieldId}-note`}
                    readOnly={unresolved}
                    disabled={mutation.isPending}
                    maxLength={500}
                    value={edit.note}
                    onChange={(event) =>
                      setEdit({ ...edit, note: event.target.value })
                    }
                  />
                  {calibrationWallet && (
                    <div className='text-muted-foreground text-xs'>
                      {calibrationWallet.name}
                    </div>
                  )}
                  {calibrationWarning && (
                    <p role='alert' className='text-destructive text-sm'>
                      {calibrationWarning}
                    </p>
                  )}
                </>
              )}
              <DialogFooter>
                <Button
                  type='submit'
                  disabled={
                    mutation.isPending ||
                    calibrationBlocked ||
                    (edit.action === 'channel-name' && !edit.displayName.trim())
                  }
                >
                  {mutation.isPending ? t('Saving...') : t('Save')}
                </Button>
              </DialogFooter>
            </form>
          )}
        </DialogContent>
      </Dialog>
    </section>
  )
}
