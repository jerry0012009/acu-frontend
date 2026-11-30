import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { toIntlLocale } from '@/i18n/languages'
import { api } from '@/lib/api'

type EconomicsRow = {
  kind: 'model' | 'private' | 'probe' | 'judge' | 'image' | 'video'
  model: string
  calls: string
  revenue: string
  cost: string | null
  judge: string | null
  unknown: string
  statementDebit: string | null
}

export function ACUSupplierEconomics() {
  const { t, i18n } = useTranslation()
  const [days, setDays] = useState<7 | 30>()
  const query = useQuery({
    queryKey: ['acu-supplier-economics', days],
    enabled: days !== undefined,
    staleTime: 120_000,
    retry: false,
    queryFn: async ({ signal }) => {
      const { data } = await api.get<{
        success: boolean
        data: EconomicsRow[]
      }>('/api/log/acu-channel-monitor/supplier-economics', {
        params: { days },
        signal,
      })
      if (!data.success) throw new Error('Supplier economics unavailable')
      return data.data
    },
  })
  const money = new Intl.NumberFormat(
    toIntlLocale(i18n.resolvedLanguage || i18n.language),
    {
      style: 'currency',
      currency: 'CNY',
      maximumFractionDigits: 4,
    }
  )
  const labels = {
    model: t('Model'),
    private: 'Private ACU',
    judge: 'Judge',
    probe: t('Probe'),
    image: t('Image'),
    video: t('Video'),
  }
  const totals = query.data?.reduce(
    (out, row) => ({
      revenue: out.revenue + Number(row.revenue),
      cost: out.cost + Number(row.cost),
      comparableRevenue:
        out.comparableRevenue + (row.cost === null ? 0 : Number(row.revenue)),
      comparableRows: out.comparableRows + Number(row.cost !== null),
      statementTotal: out.statementTotal + Number(row.statementDebit),
      statementRows: out.statementRows + Number(row.statementDebit !== null),
      partial: out.partial || row.cost === null || Number(row.unknown) > 0,
    }),
    {
      revenue: 0,
      cost: 0,
      comparableRevenue: 0,
      comparableRows: 0,
      statementTotal: 0,
      statementRows: 0,
      partial: false,
    }
  )

  return (
    <section className='space-y-2' aria-label={t('Historical model economics')}>
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <h3 className='text-sm font-semibold'>
          {t('Historical model economics')}
        </h3>
        <span className='text-muted-foreground text-xs'>
          {t('Completed UTC days')}
        </span>
        <div className='flex gap-1'>
          <Button
            size='sm'
            variant={days === 7 ? 'default' : 'outline'}
            aria-pressed={days === 7}
            onClick={() => setDays(7)}
          >
            {t('Last 7 days')}
          </Button>
          <Button
            size='sm'
            variant={days === 30 ? 'default' : 'outline'}
            aria-pressed={days === 30}
            onClick={() => setDays(30)}
          >
            {t('Last 30 days')}
          </Button>
        </div>
      </div>
      {days !== undefined && query.isPending && (
        <p role='status'>{t('Loading')}</p>
      )}
      {query.isError && (
        <p role='alert' className='text-destructive text-sm'>
          {t('Could not load model economics.')}
        </p>
      )}
      {query.data && totals && (
        <div className='overflow-x-auto rounded-md border'>
          <table className='w-full min-w-[740px] text-sm tabular-nums [&_td]:p-2 [&_th]:p-2 [&_th]:text-left'>
            <thead className='bg-muted/50'>
              <tr>
                <th scope='col'>{t('Category')}</th>
                <th scope='col'>{t('Model')}</th>
                <th scope='col'>{t('Calls')}</th>
                <th scope='col'>{t('Revenue')}</th>
                <th scope='col'>{t('Recorded cost')}</th>
                <th scope='col'>{t('Entered supplier debits')}</th>
                <th scope='col'>{t('Included Judge cost')}</th>
                <th scope='col'>{t('Margin on recorded costs')}</th>
                <th scope='col'>{t('Unverified costs')}</th>
              </tr>
            </thead>
            <tbody className='divide-y'>
              {query.data.map((row) => (
                <tr key={`${row.kind}:${row.model}`}>
                  <td>{labels[row.kind]}</td>
                  <td className='max-w-56 break-all'>{row.model}</td>
                  <td>{row.calls}</td>
                  <td>{money.format(Number(row.revenue))}</td>
                  <td>
                    {row.cost === null
                      ? t('Unknown')
                      : money.format(Number(row.cost))}
                  </td>
                  <td>
                    {row.statementDebit === null
                      ? '—'
                      : money.format(Number(row.statementDebit))}
                  </td>
                  <td>
                    {Number(row.judge) > 0
                      ? money.format(Number(row.judge))
                      : '—'}
                  </td>
                  <td>
                    {row.cost === null
                      ? '—'
                      : money.format(Number(row.revenue) - Number(row.cost))}
                  </td>
                  <td>{row.cost === null ? t('Unknown') : row.unknown}</td>
                </tr>
              ))}
            </tbody>
            <tfoot className='border-t font-semibold'>
              <tr>
                <th scope='row' colSpan={3}>
                  {t('Total')}
                </th>
                <td>{money.format(totals.revenue)}</td>
                <td>{money.format(totals.cost)}</td>
                <td>
                  {totals.statementRows > 0
                    ? money.format(totals.statementTotal)
                    : '—'}
                </td>
                <td>—</td>
                <td>
                  {totals.comparableRows > 0
                    ? money.format(totals.comparableRevenue - totals.cost)
                    : '—'}
                </td>
                <td>{totals.partial ? t('Partial coverage') : '—'}</td>
              </tr>
            </tfoot>
          </table>
        </div>
      )}
    </section>
  )
}
