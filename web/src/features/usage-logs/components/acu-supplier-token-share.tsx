import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { toIntlLocale } from '@/i18n/languages'

import {
  isManagedSub2API,
  type SupplierTokenUsageRow,
} from '../lib/acu-supplier-token-share'

export function ACUSupplierTokenShare(props: {
  rows?: SupplierTokenUsageRow[]
  periodLabel: string
  isLoading: boolean
  isError: boolean
}) {
  const { t, i18n } = useTranslation()
  const summary = useMemo(() => {
    let managedTokens = 0
    let totalTokens = 0
    let requestCount = 0
    let latestAt = 0
    for (const row of props.rows ?? []) {
      const tokenCount = Math.max(Number(row.tokenCount) || 0, 0)
      totalTokens += tokenCount
      requestCount += Math.max(Number(row.requestCount) || 0, 0)
      latestAt = Math.max(latestAt, Number(row.latestAt) || 0)
      if (isManagedSub2API(row)) managedTokens += tokenCount
    }
    return {
      managedTokens,
      totalTokens,
      requestCount,
      latestAt,
      ratio: totalTokens > 0 ? managedTokens / totalTokens : null,
    }
  }, [props.rows])
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const numberFormat = new Intl.NumberFormat(locale)
  const latestLabel = summary.latestAt
    ? new Date(summary.latestAt * 1000).toLocaleString(locale)
    : '—'
  let value = '—'
  if (summary.ratio !== null) value = `${(summary.ratio * 100).toFixed(1)}%`

  return (
    <section
      className='bg-muted/20 rounded-md border p-4'
      aria-label={t('Sub2API token share')}
    >
      <div className='flex flex-wrap items-start justify-between gap-3'>
        <div>
          <h3 className='text-sm font-semibold'>{t('Sub2API token share')}</h3>
          <p className='text-muted-foreground text-xs'>
            {t('Finalized ACU usage')} · {props.periodLabel}
          </p>
        </div>
        <strong className='text-2xl tabular-nums'>{value}</strong>
      </div>
      {props.isLoading && <p role='status'>{t('Loading')}</p>}
      {props.isError && (
        <p role='alert' className='text-destructive mt-2 text-sm'>
          {t('Token share unavailable')}
        </p>
      )}
      {!props.isLoading && !props.isError && summary.ratio === null && (
        <p className='text-muted-foreground mt-2 text-sm'>
          {t('No finalized token usage in this window')}
        </p>
      )}
      {!props.isLoading && !props.isError && summary.ratio !== null && (
        <div className='text-muted-foreground mt-3 flex flex-wrap gap-x-4 gap-y-1 text-xs tabular-nums'>
          <span>
            {t('Managed Sub2API')}: {numberFormat.format(summary.managedTokens)}{' '}
            / {numberFormat.format(summary.totalTokens)} {t('tokens')}
          </span>
          <span>
            {t('Sample requests')}: {numberFormat.format(summary.requestCount)}
          </span>
          <span>
            {t('Latest recorded usage')}: {latestLabel}
          </span>
        </div>
      )}
    </section>
  )
}
