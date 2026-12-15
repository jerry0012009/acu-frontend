import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { toIntlLocale } from '@/i18n/languages'
import { api } from '@/lib/api'

type ModelTotal = {
  model: string
  chargeCny: string
  costCny: string
  estimatedCny: string
  matchedCny: string
  referenceCny: string
  incomplete: number
  configuredEmbedding?: boolean
}

type Calibration = {
  recordedAt: string
  cursor: string
  periodSince: string | null
  periodUntil: string
  observedCny: string | null
  estimatedBeforeCny: string | null
  netAdjustmentCny: string | null
  chargeCny: string | null
  costCny: string | null
  note: string
  legacy: boolean
}

export function ACUSupplierDetail(props: {
  wallet: { id: string; name: string }
  view: 'models' | 'calibrations'
  params: { days: 7 | 30 } | { start: string; end: string }
  periodLabel: string
  onReviewed?: () => void
  onClose: () => void
}) {
  const { t, i18n } = useTranslation()
  const [pages, setPages] = useState([''])
  const before = pages.at(-1)
  const path = `/api/log/acu-channel-monitor/supplier-balances/${encodeURIComponent(props.wallet.id)}`
  const isModels = props.view === 'models'
  const models = useQuery({
    queryKey: ['acu-supplier-detail', props.wallet.id, 'models', props.params],
    enabled: isModels,
    retry: false,
    staleTime: 120_000,
    queryFn: async ({ signal }) => {
      const { data } = await api.get<{
        success: boolean
        message?: string
        data: ModelTotal[]
      }>(`${path}/models`, {
        params: props.params,
        signal,
        timeout: 35_000,
      })
      if (!data.success) throw new Error(data.message)
      return data.data
    },
  })
  const history = useQuery({
    queryKey: ['acu-supplier-detail', props.wallet.id, 'calibrations', before],
    enabled: !isModels,
    retry: false,
    refetchOnMount: 'always',
    staleTime: 0,
    queryFn: async ({ signal }) => {
      const { data } = await api.get<{ success: boolean; data: Calibration[] }>(
        `${path}/calibrations`,
        {
          params: { before },
          signal,
          disableDuplicate: true,
          timeout: 8000,
          skipBusinessError: true,
          skipErrorHandler: true,
        }
      )
      if (!data.success || !Array.isArray(data.data)) {
        throw new Error('Supplier calibration history unavailable')
      }
      return data.data
    },
  })
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const money = new Intl.NumberFormat(locale, {
    style: 'currency',
    currency: 'CNY',
    maximumFractionDigits: 6,
  })
  const cash = (value: string | null) =>
    value === null ? '—' : money.format(Number(value))
  const date = (value: string) => new Date(value).toLocaleString(locale)
  const selected = isModels ? models : history
  const loading =
    selected.isPending || (!isModels && history.fetchStatus !== 'idle')
  const historyReady =
    !isModels && history.isSuccess && !loading && history.isFetchedAfterMount

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) props.onClose()
      }}
    >
      <DialogContent className='max-h-[85dvh] min-w-0 overflow-y-auto sm:max-w-5xl'>
        <DialogHeader className='pr-8'>
          <DialogTitle className='break-all'>
            {props.wallet.name} ·{' '}
            {isModels ? t('Model details') : t('Calibration history')}
          </DialogTitle>
          {isModels && (
            <p className='text-muted-foreground text-xs'>
              {props.periodLabel} · {t('Completed UTC days')}
            </p>
          )}
        </DialogHeader>
        {loading && <p role='status'>{t('Loading')}</p>}
        {!loading && selected.isError && (
          <div role='alert' className='flex items-center gap-2'>
            <span>
              {!isModels && t('Could not confirm calibration history.')}
              {isModels &&
                (selected.error.message ===
                'Supplier report timed out; select a shorter date range'
                  ? t('Supplier report timed out; select a shorter date range')
                  : t('Could not load supplier details.'))}
            </span>
            <Button
              size='sm'
              variant='outline'
              onClick={() => void selected.refetch()}
            >
              {t('Retry')}
            </Button>
          </div>
        )}
        {(isModels || historyReady) && selected.data?.length === 0 && (
          <p className='text-muted-foreground'>{t('No records')}</p>
        )}
        {isModels && !!models.data?.length && (
          <div className='overflow-x-auto'>
            <table className='w-full min-w-[520px] text-left [&_td]:p-2 [&_th]:p-2'>
              <thead className='bg-muted/50'>
                <tr>
                  <th scope='col'>{t('Model')}</th>
                  <th scope='col'>{t('ACU user charges')}</th>
                  <th scope='col'>
                    {t('Period supplier cost incl. estimates')}
                  </th>
                  <th
                    scope='col'
                    title={t(
                      'Matched cost divided by official API reference cost'
                    )}
                  >
                    {t('Official API cost multiplier')}
                  </th>
                </tr>
              </thead>
              <tbody className='divide-y'>
                {models.data.map((row) => (
                  <tr key={row.model} className='tabular-nums'>
                    <th scope='row' className='max-w-52 font-medium break-all'>
                      {row.model || t('Model not recorded')}
                      {row.configuredEmbedding && (
                        <div className='text-muted-foreground text-xs'>
                          {t('Embeddings')}
                        </div>
                      )}
                    </th>
                    <td>
                      {row.configuredEmbedding ? '—' : cash(row.chargeCny)}
                    </td>
                    <td>
                      {row.configuredEmbedding ? '—' : cash(row.costCny)}
                      {Number(row.estimatedCny) !== 0 && (
                        <div className='text-muted-foreground text-xs'>
                          {t('Estimated')}: {cash(row.estimatedCny)}
                        </div>
                      )}
                      {row.incomplete > 0 && (
                        <div className='text-muted-foreground text-xs'>
                          {t('Incomplete cost records: {{count}}', {
                            count: row.incomplete,
                          })}
                        </div>
                      )}
                    </td>
                    <td
                      title={
                        Number(row.referenceCny) > 0
                          ? undefined
                          : t('No matching official API price records')
                      }
                    >
                      {Number(row.referenceCny) > 0
                        ? `${(Number(row.matchedCny) / Number(row.referenceCny)).toFixed(4)}×`
                        : '—'}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
        {historyReady && !!history.data?.length && (
          <>
            <div className='overflow-x-auto'>
              <table className='w-full min-w-[760px] text-left [&_td]:p-2 [&_th]:p-2'>
                <thead className='bg-muted/50'>
                  <tr>
                    <th scope='col'>{t('Calibration period')}</th>
                    <th scope='col'>{t('ACU user charges')}</th>
                    <th scope='col'>
                      {t('Period supplier cost incl. estimates')}
                    </th>
                    <th scope='col'>{t('Estimated before calibration')}</th>
                    <th scope='col'>{t('Calibrated balance')}</th>
                    <th scope='col'>{t('Net balance adjustment')}</th>
                    <th scope='col'>{t('Note')}</th>
                  </tr>
                </thead>
                <tbody className='divide-y'>
                  {history.data.slice(0, 50).map((entry) => (
                    <tr key={entry.cursor} className='tabular-nums'>
                      <td>
                        {entry.periodSince && (
                          <div>{date(entry.periodSince)} →</div>
                        )}
                        <time dateTime={entry.periodUntil}>
                          {date(entry.periodUntil)}
                        </time>
                        {entry.legacy && (
                          <div className='text-muted-foreground text-xs'>
                            {t('Legacy calibration')}
                          </div>
                        )}
                      </td>
                      <td>{cash(entry.chargeCny)}</td>
                      <td>{cash(entry.costCny)}</td>
                      <td>{cash(entry.estimatedBeforeCny)}</td>
                      <td>{cash(entry.observedCny)}</td>
                      <td>
                        {Number(entry.netAdjustmentCny) > 0 ? '+' : ''}
                        {cash(entry.netAdjustmentCny)}
                      </td>
                      <td className='max-w-48 wrap-anywhere whitespace-pre-wrap'>
                        {entry.note || '—'}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
            {(pages.length > 1 || history.data.length > 50) && (
              <div className='flex gap-2'>
                <Button
                  size='sm'
                  variant='outline'
                  disabled={pages.length === 1}
                  onClick={() => setPages(pages.slice(0, -1))}
                >
                  {t('Previous')}
                </Button>
                <Button
                  size='sm'
                  variant='outline'
                  disabled={history.data.length <= 50}
                  onClick={() => {
                    const cursor = history.data[49]?.cursor
                    if (cursor) setPages([...pages, cursor])
                  }}
                >
                  {t('Next')}
                </Button>
              </div>
            )}
          </>
        )}
        {historyReady && !before && props.onReviewed && (
          <Button onClick={props.onReviewed}>
            {t('I have reviewed the calibration history')}
          </Button>
        )}
      </DialogContent>
    </Dialog>
  )
}
