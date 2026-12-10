import { ArrowUpRight, Info } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { formatMultiplier } from '@/lib/format'

import { TOKEN_UNIT_DIVISORS } from '../constants'
import { formatACUCNY } from '../lib/price'
import {
  contextPricingRates,
  relativePricingMultiplier,
} from '../lib/pricing-comparison'
import type { PricingModel, TokenUnit } from '../types'

export function ACUPriceSummary(props: {
  model: PricingModel
  tokenUnit: TokenUnit
}) {
  const { t } = useTranslation()
  const quote = props.model.acu_quote
  const price = props.model.payable
  let referenceLabel = t('Public reference')
  let relativeLabel = t('Relative to public reference')
  if (props.model.reference?.source_type === 'official') {
    referenceLabel = t('Official reference')
    relativeLabel = t('Relative to official price')
  } else if (props.model.reference?.source_type === 'platform') {
    referenceLabel = t('Platform reference')
    relativeLabel = t('Relative to platform reference')
  }
  if (price?.model_multiplier) {
    const official = props.model.official_reference
    const reference = official ?? props.model.reference
    const fixed = formatMultiplier(price.retail_model_multiplier)
    const comparable =
      reference &&
      (official ||
        (!fixed &&
          (reference.source_type === 'official' ||
            reference.source_type === 'openrouter' ||
            reference.original_currency === 'USD')))
    const input = comparable
      ? relativePricingMultiplier(price, reference, 1, 0)
      : undefined
    const output = comparable
      ? relativePricingMultiplier(price, reference, 0, 1)
      : undefined
    const uniform =
      input != null && output != null && Math.abs(input - output) < 1e-10
    let label = `${t('Fixed retail price')} · ${relativeLabel}`
    if (official) label = t('Relative to official price')
    else if (fixed) label = t('Fixed settlement multiplier')
    const multiplier = uniform ? formatMultiplier(input) : undefined
    return (
      <div className='space-y-1'>
        <div className='text-muted-foreground text-xs'>{label}</div>
        <strong
          className='font-mono text-2xl font-semibold tabular-nums'
          aria-label={t('Price multiplier')}
        >
          {(official ? multiplier : (fixed ?? multiplier)) ?? '—'}
        </strong>
        {!uniform && comparable && (
          <div className='text-sm tabular-nums'>
            {t('Input')} {formatMultiplier(input) ?? '-'} · {t('Output')}{' '}
            {formatMultiplier(output) ?? '-'}
          </div>
        )}
        <div className='font-mono text-sm tabular-nums'>
          {t('Input')}{' '}
          {formatACUCNY(
            price.input_cny_per_million / TOKEN_UNIT_DIVISORS[props.tokenUnit]
          )}{' '}
          · {t('Output')}{' '}
          {formatACUCNY(
            (price.output_cny_per_million ?? Number.NaN) /
              TOKEN_UNIT_DIVISORS[props.tokenUnit]
          )}
        </div>
        <div className='text-muted-foreground text-xs'>
          {official && fixed && (
            <>
              {t('Fixed settlement multiplier')} {fixed} ·{' '}
            </>
          )}
          {price.price_version}
        </div>
      </div>
    )
  }
  if (quote?.status === 'loading') {
    return (
      <span
        role='status'
        aria-busy='true'
        className='text-muted-foreground text-xs'
      >
        {t('Updating price')}
      </span>
    )
  }
  if (quote?.status === 'error') {
    return (
      <span role='status' className='text-muted-foreground text-xs'>
        {t('Unable to load current price')}
      </span>
    )
  }
  if (!price) {
    return (
      <span role='status' className='text-muted-foreground text-xs'>
        {t('Unavailable for current settings')}
      </span>
    )
  }
  const divisor = TOKEN_UNIT_DIVISORS[props.tokenUnit]
  const inputTokens = quote?.input_tokens ?? 100_000
  const outputTokens = quote?.output_tokens ?? 4_000
  const reference = contextPricingRates(props.model.reference, inputTokens)
  const multiplier = relativePricingMultiplier(
    price,
    reference,
    inputTokens,
    outputTokens
  )
  const protocolLabels = {
    chat_completions: 'Chat',
    responses: 'Responses',
    messages: 'Messages',
    gemini: 'Gemini',
  }
  const strategyLabels = {
    balanced: t('Balanced routing'),
    lowest_cost: t('Lowest cost routing'),
    low_latency: t('Low latency routing'),
    high_reliability: t('High reliability routing'),
  }
  return (
    <div className='w-full min-w-0 space-y-2'>
      <div className='text-muted-foreground flex items-center gap-1 text-xs'>
        <span>{relativeLabel}</span>
        <Tooltip>
          <TooltipTrigger
            type='button'
            aria-label={t('Pricing details')}
            className='inline-flex size-5 shrink-0 items-center justify-center'
          >
            <Info className='size-3.5' aria-hidden='true' />
          </TooltipTrigger>
          <TooltipContent className='max-w-80'>
            <p>
              {t(
                'Estimated model charge divided by reference cost for {{input}} input and {{output}} output tokens. Judge evaluations carry no additional charge.',
                {
                  input: inputTokens.toLocaleString(),
                  output: outputTokens.toLocaleString(),
                }
              )}
            </p>
            {t(
              'Models are billed at their fixed retail prices. Judge evaluations carry no additional charge.'
            )}
          </TooltipContent>
        </Tooltip>
      </div>
      <div className='flex min-h-8 flex-wrap items-baseline gap-x-2 gap-y-1'>
        {multiplier == null ? (
          <span className='text-muted-foreground text-xs'>
            {t('No comparable public reference price')}
          </span>
        ) : (
          <strong
            className='text-foreground font-mono text-2xl leading-8 font-semibold tabular-nums'
            aria-label={t('Price multiplier')}
          >
            {formatMultiplier(multiplier)}
          </strong>
        )}
      </div>
      <table className='text-muted-foreground w-full table-fixed text-left text-xs'>
        <thead>
          <tr>
            <th scope='col' className='pr-2 font-normal'>
              {t('Price')}
            </th>
            <th scope='col' className='text-right font-normal'>
              {t('Input')}
            </th>
            <th scope='col' className='text-right font-normal'>
              {t('Output')}
            </th>
          </tr>
        </thead>
        <tbody>
          <tr>
            <th scope='row' className='py-1 pr-2 font-normal'>
              {t('Current estimate')}
            </th>
            <td className='text-foreground text-right font-mono break-all tabular-nums'>
              {formatACUCNY(price.input_cny_per_million / divisor)}
            </td>
            <td className='text-foreground text-right font-mono break-all tabular-nums'>
              {formatACUCNY(
                (price.output_cny_per_million ?? Number.NaN) / divisor
              )}
            </td>
          </tr>
          {reference && (
            <tr>
              <th scope='row' className='py-1 pr-2 font-normal'>
                {referenceLabel}
              </th>
              <td className='text-right font-mono break-all tabular-nums'>
                {formatACUCNY(reference.input_cny_per_million / divisor)}
              </td>
              <td className='text-right font-mono break-all tabular-nums'>
                {formatACUCNY(reference.output_cny_per_million / divisor)}
              </td>
            </tr>
          )}
        </tbody>
      </table>
      <div className='text-muted-foreground text-[11px]'>
        / {props.tokenUnit === 'K' ? '1K' : '1M'} tokens
      </div>
      {quote && (
        <p className='text-muted-foreground text-[11px] break-words'>
          {protocolLabels[quote.protocol]} ·{' '}
          {strategyLabels[quote.supply_strategy ?? 'balanced']} ·{' '}
          {t('{{count}} available routes', { count: quote.routes.length })}
        </p>
      )}
    </div>
  )
}

export function ACURouteDetails(props: {
  model: PricingModel
  tokenUnit: TokenUnit
}) {
  const { t } = useTranslation()
  const quote = props.model.acu_quote
  if (props.model.payable?.model_multiplier) return null
  if (quote?.status !== 'ready' || !props.model.payable) return null
  const divisor = TOKEN_UNIT_DIVISORS[props.tokenUnit]
  const price = props.model.payable
  const inputTokens = quote.input_tokens ?? 100_000
  const outputTokens = quote.output_tokens ?? 4_000
  return (
    <div className='mt-4 space-y-3'>
      <div className='max-w-full overflow-x-auto'>
        <table className='w-full min-w-[340px] text-left text-xs'>
          <caption className='text-muted-foreground mb-2 text-left'>
            {t('Available routes')} ·{' '}
            {t('Price per {{unit}} tokens', {
              unit: props.tokenUnit === 'K' ? '1K' : '1M',
            })}
          </caption>
          <thead className='text-muted-foreground border-b'>
            <tr>
              <th scope='col' className='py-2 pr-3 font-medium'>
                {t('Route')}
              </th>
              <th scope='col' className='py-2 pr-3 font-medium'>
                {t('Price multiplier')}
              </th>
              <th scope='col' className='py-2 pr-3 font-medium'>
                {t('Input')}
              </th>
              <th scope='col' className='py-2 pr-3 font-medium'>
                {t('Output')}
              </th>
              <th scope='col' className='py-2 font-medium'>
                {t('Status')}
              </th>
            </tr>
          </thead>
          <tbody>
            {quote.routes.map((route) => {
              const ratio = relativePricingMultiplier(
                route.payable,
                props.model.reference,
                inputTokens,
                outputTokens
              )
              return (
                <tr key={route.id} className='border-b last:border-0'>
                  <th
                    scope='row'
                    className='max-w-40 py-2 pr-3 font-normal break-words'
                  >
                    <span className='block whitespace-nowrap'>
                      {/^\d{4}$/.test(route.line_code ?? '')
                        ? t('Line {{number}}', { number: route.line_code })
                        : t('Route')}
                    </span>
                    {route.public_note && (
                      <span className='text-muted-foreground mt-1 block max-w-48 [overflow-wrap:anywhere] break-words whitespace-pre-wrap'>
                        {route.public_note}
                      </span>
                    )}
                  </th>
                  <td className='py-2 pr-3 font-mono font-semibold tabular-nums'>
                    {ratio == null ? '-' : formatMultiplier(ratio)}
                  </td>
                  <td className='py-2 pr-3 font-mono tabular-nums'>
                    {formatACUCNY(
                      route.payable.input_cny_per_million / divisor
                    )}
                  </td>
                  <td className='py-2 pr-3 font-mono tabular-nums'>
                    {formatACUCNY(
                      (route.payable.output_cny_per_million ?? Number.NaN) /
                        divisor
                    )}
                  </td>
                  <td className='py-2'>
                    {route.selected
                      ? t('Currently estimated selection')
                      : t('Available')}
                  </td>
                </tr>
              )
            })}
          </tbody>
        </table>
      </div>
      <div className='flex flex-wrap items-center justify-between gap-x-3 gap-y-2 border-t pt-3'>
        <p className='text-muted-foreground text-xs'>
          {t(
            'Manage route availability and priority weights in the Model Supply Monitor.'
          )}
        </p>
        <a
          href='/usage-logs/channel-monitor'
          className='text-foreground hover:bg-muted inline-flex shrink-0 items-center gap-1 rounded-sm py-1 text-xs font-medium underline-offset-4 hover:underline'
        >
          {t('Manage routes')}
          <ArrowUpRight className='size-3.5' aria-hidden='true' />
        </a>
      </div>
      {price.cached_input_cny_per_million != null && (
        <p className='text-muted-foreground text-xs'>
          {t('Cached input')}:{' '}
          {formatACUCNY(price.cached_input_cny_per_million / divisor)} /{' '}
          {props.tokenUnit === 'K' ? '1K' : '1M'} tokens
        </p>
      )}
      {price.cache_write_cny_per_million != null && (
        <p className='text-muted-foreground text-xs'>
          {t('Cache write')}:{' '}
          {formatACUCNY(price.cache_write_cny_per_million / divisor)} /{' '}
          {props.tokenUnit === 'K' ? '1K' : '1M'} tokens
        </p>
      )}
      {price.context_tiers && (
        <p className='text-muted-foreground text-xs'>
          {t('Long-context pricing applies above {{count}} input tokens.', {
            count: price.context_tiers.thresholdTokens,
          })}
        </p>
      )}
      <p className='text-muted-foreground text-xs'>
        {t(
          'Final charges use the selected model fixed retail price and actual usage. Judge evaluations carry no additional charge.'
        )}
      </p>
      {quote.generated_at && (
        <p className='text-muted-foreground text-xs'>
          {t('Updated')}:{' '}
          <time dateTime={quote.generated_at}>
            {new Date(quote.generated_at).toLocaleString()}
          </time>
        </p>
      )}
    </div>
  )
}
