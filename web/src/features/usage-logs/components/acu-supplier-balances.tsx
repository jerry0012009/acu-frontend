import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  ExternalLink,
  Link2,
  Pencil,
  Plus,
  ReceiptText,
  RefreshCw,
  Wallet,
} from 'lucide-react'
import { useId, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { toIntlLocale } from '@/i18n/languages'
import { api } from '@/lib/api'

import { ACUSupplierEconomics } from './acu-supplier-economics'

type WalletRow = {
  id: string
  name: string
  website: string
  balanceCny: string | null
  lowBalanceCny: string
  spentCny: string
  totalSpentCny: string
  calibratedAt: string | null
  lastAccountedAt: string | null
  calibrationDeltaCny: string | null
}

type SupplierData = {
  wallets: WalletRow[]
  channels: {
    id: string
    name: string
    endpoints: string[]
    walletId: string | null
    minMultiplier: string | null
    maxMultiplier: string | null
  }[]
}

type SupplierUserCharge = {
  channelId: string
  chargeCny: string
  missingCnySnapshots: number
}

type SupplierPeriodCost = {
  channelId: string
  endpoint?: string
  kind: 'model' | 'private' | 'judge' | 'probe' | 'image' | 'video'
  costCny: string
  incomplete: string
  mediaChargeCny?: string
}

type Edit =
  | {
      action: 'save'
      id?: string
      name: string
      website: string
      lowBalanceCny: string
    }
  | { action: 'calibrate'; id: string; balanceCny: string }
  | {
      action: 'statement'
      id: string
      day: string
      kind: string
      model: string
      debitCny: string
    }

type Change =
  | Edit
  | { action: 'bind'; channelId: string; walletId: string | null }
const endpoint = '/api/log/acu-channel-monitor/supplier-balances'
const queryKey = ['acu-supplier-balances']

export function ACUSupplierBalances() {
  const { t, i18n } = useTranslation()
  const queryClient = useQueryClient()
  const fieldId = useId()
  const [edit, setEdit] = useState<Edit>()
  const [chargeDays, setChargeDays] = useState<7 | 30>(7)
  const [channelFilter, setChannelFilter] = useState('')
  const channelFilterRef = useRef<HTMLInputElement>(null)
  const query = useQuery({
    queryKey,
    queryFn: async () => {
      const { data } = await api.get<{ success: boolean; data: SupplierData }>(
        endpoint
      )
      if (!data.success) throw new Error('Supplier balances unavailable')
      return data.data
    },
    staleTime: 15_000,
    refetchInterval: 30_000,
  })
  const charges = useQuery({
    queryKey: ['acu-supplier-user-charges', chargeDays],
    staleTime: 120_000,
    retry: false,
    queryFn: async ({ signal }) => {
      const { data } = await api.get<{
        success: boolean
        data: SupplierUserCharge[]
      }>('/api/log/acu-channel-monitor/supplier-user-charges', {
        params: { days: chargeDays },
        signal,
        timeout: 25_000,
      })
      if (!data.success) throw new Error('Supplier user charges unavailable')
      return data.data
    },
  })
  const costs = useQuery({
    queryKey: ['acu-supplier-period-costs', chargeDays],
    staleTime: 120_000,
    retry: false,
    queryFn: async ({ signal }) => {
      const { data } = await api.get<{
        success: boolean
        data: SupplierPeriodCost[]
      }>('/api/log/acu-channel-monitor/supplier-period-costs', {
        params: { days: chargeDays },
        signal,
        timeout: 28_000,
      })
      if (!data.success) throw new Error('Supplier period costs unavailable')
      return data.data
    },
  })
  const mutation = useMutation({
    mutationFn: async (change: Change) => {
      const { data } = await api.put<{ success: boolean }>(endpoint, change)
      if (!data.success) throw new Error('Supplier wallet update failed')
    },
    onSuccess: async (_, change) => {
      await queryClient.invalidateQueries({ queryKey })
      if (change.action === 'statement') {
        await queryClient.invalidateQueries({
          queryKey: ['acu-supplier-economics'],
        })
      }
      setEdit(undefined)
    },
    onError: () =>
      toast.error(t('Could not update supplier balance settings.')),
  })
  const date = (value: string | null) =>
    value
      ? new Date(value).toLocaleString(
          toIntlLocale(i18n.resolvedLanguage || i18n.language)
        )
      : '—'
  const amount = (value: string | null) =>
    value?.replace(/(\.\d*?)0+$/, '$1').replace(/\.$/, '') ?? '—'
  const wallets = query.data?.wallets ?? []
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
    }
  }
  let totalCosts = 0
  let unassignedCosts = 0
  let incompleteCosts = 0
  const costByKind = new Map<SupplierPeriodCost['kind'], number>()
  for (const row of costs.data ?? []) {
    const owners = row.endpoint ? endpointWallets.get(row.endpoint) : undefined
    const wallet =
      owners?.size === 1 ? [...owners][0] : bindings.get(row.channelId)
    const value = Number(row.costCny)
    totalCosts += value
    incompleteCosts += Number(row.incomplete)
    costByKind.set(row.kind, (costByKind.get(row.kind) ?? 0) + value)
    if (wallet) {
      costsByWallet.set(wallet, (costsByWallet.get(wallet) ?? 0) + value)
    } else {
      unassignedCosts += value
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
    wallet.balanceCny != null &&
    Number(wallet.balanceCny) <= Number(wallet.lowBalanceCny)
  const calibrationWallet =
    edit?.action === 'calibrate'
      ? wallets.find((wallet) => wallet.id === edit.id)
      : undefined
  let dialogTitle = t('Add supplier')
  if (edit?.action === 'calibrate') dialogTitle = t('Calibrate balance')
  else if (edit?.action === 'statement') {
    dialogTitle = t('Record supplier debit')
  } else if (edit?.id) dialogTitle = t('Edit supplier')
  return (
    <section className='min-w-0 space-y-4'>
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <h3 className='text-sm font-semibold'>{t('Supplier balances')}</h3>
        <div className='flex gap-2'>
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
                lowBalanceCny: '0',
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
                variant={chargeDays === 7 ? 'default' : 'outline'}
                aria-pressed={chargeDays === 7}
                onClick={() => setChargeDays(7)}
              >
                {t('Last 7 days')}
              </Button>
              <Button
                size='sm'
                variant={chargeDays === 30 ? 'default' : 'outline'}
                aria-pressed={chargeDays === 30}
                onClick={() => setChargeDays(30)}
              >
                {t('Last 30 days')}
              </Button>
            </div>
            <span className='text-muted-foreground text-xs'>
              {t('ACU user charge period')} · {t('Completed UTC days')}
            </span>
            {(charges.isPending || costs.isPending) && (
              <span role='status'>{t('Loading')}</span>
            )}
            {charges.isError && (
              <span role='alert' className='text-destructive text-sm'>
                {t('Could not load ACU user charges.')}
              </span>
            )}
            {costs.isError && (
              <span role='alert' className='text-destructive text-sm'>
                {t('Could not load supplier period costs.')}
              </span>
            )}
          </div>
          <div className='overflow-x-auto rounded-md border'>
            <table className='w-full min-w-[1040px] text-sm [&_td]:p-2 [&_th]:p-2 [&_th]:text-left'>
              <thead className='bg-muted/50'>
                <tr>
                  {[
                    'Supplier',
                    'Estimated balance (CNY)',
                    'ACU user charges (CNY)',
                    'Period supplier cost incl. estimates (CNY)',
                    'Automatically recorded spend (CNY)',
                    'Spend since calibration (CNY)',
                    'Calibration difference (CNY)',
                    'Last calibrated',
                    'Last deduction',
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
                    <td colSpan={10} className='text-muted-foreground'>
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
                      {charges.data
                        ? cnyFormatter.format(
                            chargesByWallet.get(wallet.id) ?? 0
                          )
                        : '—'}
                    </td>
                    <td className='tabular-nums'>
                      {costs.data
                        ? cnyFormatter.format(costsByWallet.get(wallet.id) ?? 0)
                        : '—'}
                    </td>
                    <td className='tabular-nums'>
                      {cash(wallet.totalSpentCny)}
                    </td>
                    <td className='tabular-nums'>
                      {wallet.calibratedAt ? cash(wallet.spentCny) : '—'}
                    </td>
                    <td className='tabular-nums'>
                      {cash(wallet.calibrationDeltaCny)}
                    </td>
                    <td>{date(wallet.calibratedAt)}</td>
                    <td>{date(wallet.lastAccountedAt)}</td>
                    <td>
                      <div className='flex flex-wrap gap-1'>
                        <Button
                          size='sm'
                          variant='outline'
                          onClick={() => {
                            setEdit({
                              action: 'calibrate',
                              id: wallet.id,
                              balanceCny: '',
                            })
                          }}
                        >
                          <Wallet />
                          {t('Calibrate balance')}
                        </Button>
                        <Button
                          size='sm'
                          variant='outline'
                          onClick={() =>
                            setEdit({
                              action: 'statement',
                              id: wallet.id,
                              day: new Date(Date.now() - 86400000)
                                .toISOString()
                                .slice(0, 10),
                              kind: 'model',
                              model: '',
                              debitCny: '',
                            })
                          }
                        >
                          <ReceiptText />
                          {t('Record supplier debit')}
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
                      {charges.data
                        ? cnyFormatter.format(unassignedCharges)
                        : '—'}
                    </td>
                    <td className='tabular-nums'>
                      {costs.data ? cnyFormatter.format(unassignedCosts) : '—'}
                    </td>
                    <td colSpan={6} />
                  </tr>
                  <tr>
                    <th scope='row' colSpan={2}>
                      {t('Period total')}
                    </th>
                    <td className='tabular-nums'>
                      {charges.data ? cnyFormatter.format(totalCharges) : '—'}
                    </td>
                    <td className='tabular-nums'>
                      {costs.data ? cnyFormatter.format(totalCosts) : '—'}
                    </td>
                    <td colSpan={6} className='text-muted-foreground text-xs'>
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
                    'Upstream multiplier',
                    'Supplier',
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
                    <td colSpan={4}>{t('No matching channels')}</td>
                  </tr>
                )}
                {channels.map((channel) => (
                  <tr key={channel.id}>
                    <td className='max-w-64 break-all'>
                      {channel.name}
                      <div className='text-muted-foreground text-xs'>
                        {channel.id}
                      </div>
                    </td>
                    <td className='max-w-72 break-all'>
                      {channel.endpoints.map((url) => (
                        <div key={url}>{url}</div>
                      ))}
                    </td>
                    <td className='tabular-nums'>
                      {channel.minMultiplier === null
                        ? '—'
                        : `${amount(channel.minMultiplier)}×${channel.minMultiplier === channel.maxMultiplier ? '' : ` – ${amount(channel.maxMultiplier)}×`}`}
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
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </>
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
                    {t('Low balance threshold (CNY)')}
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
              {edit.action === 'statement' && (
                <>
                  <Label htmlFor={`${fieldId}-day`}>
                    {t('Statement day (UTC)')}
                  </Label>
                  <Input
                    id={`${fieldId}-day`}
                    type='date'
                    required
                    value={edit.day}
                    onChange={(event) =>
                      setEdit({ ...edit, day: event.target.value })
                    }
                  />
                  <Label htmlFor={`${fieldId}-kind`}>{t('Category')}</Label>
                  <select
                    id={`${fieldId}-kind`}
                    className='bg-background block w-full rounded-md border p-2'
                    value={edit.kind}
                    onChange={(event) =>
                      setEdit({ ...edit, kind: event.target.value })
                    }
                  >
                    <option value='model'>{t('Model')}</option>
                    <option value='judge'>Judge</option>
                    <option value='private'>Private ACU</option>
                    <option value='probe'>{t('Probe')}</option>
                    <option value='image'>{t('Image')}</option>
                    <option value='video'>{t('Video')}</option>
                  </select>
                  <Label htmlFor={`${fieldId}-model`}>{t('Model ID')}</Label>
                  <Input
                    id={`${fieldId}-model`}
                    required
                    maxLength={200}
                    value={edit.model}
                    onChange={(event) =>
                      setEdit({ ...edit, model: event.target.value })
                    }
                  />
                  <Label htmlFor={`${fieldId}-debit`}>
                    {t('Daily supplier debit (CNY)')}
                  </Label>
                  <Input
                    id={`${fieldId}-debit`}
                    required
                    inputMode='decimal'
                    pattern='[0-9]{1,12}(\.[0-9]{1,10})?'
                    value={edit.debitCny}
                    onChange={(event) =>
                      setEdit({ ...edit, debitCny: event.target.value })
                    }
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
                    required
                    inputMode='decimal'
                    pattern='[0-9]{1,12}(\.[0-9]{1,10})?'
                    value={edit.balanceCny}
                    onChange={(event) =>
                      setEdit({ ...edit, balanceCny: event.target.value })
                    }
                  />
                  {calibrationWallet && (
                    <div className='text-muted-foreground text-xs'>
                      {calibrationWallet.name}
                    </div>
                  )}
                </>
              )}
              <DialogFooter>
                <Button type='submit' disabled={mutation.isPending}>
                  {t('Save')}
                </Button>
              </DialogFooter>
            </form>
          )}
        </DialogContent>
      </Dialog>
    </section>
  )
}
