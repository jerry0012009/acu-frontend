import { ChevronRight, Copy, Info } from 'lucide-react'
import { memo, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { useCopyToClipboard } from '@/hooks/use-copy-to-clipboard'
import { getLobeIcon } from '@/lib/lobe-icon'
import { cn } from '@/lib/utils'

import { DEFAULT_TOKEN_UNIT } from '../constants'
import {
  getDynamicDisplayGroupRatio,
  getDynamicPricingSummary,
  isDynamicPricingModel,
} from '../lib/dynamic-price'
import { parseTags } from '../lib/filters'
import {
  isFixedEmbeddingPrice,
  isTokenBasedModel,
  mediaPriceUnit,
} from '../lib/model-helpers'
import {
  formatACUCNY,
  formatPrice,
  formatPublicReferenceSource,
  formatRequestPrice,
} from '../lib/price'
import {
  defaultACUPricingProtocol,
  selectedACUPricingPayable,
} from '../lib/pricing-comparison'
import type {
  PricingDisplayMode,
  PricingModel,
  PricingPayable,
  PricingReference,
  TokenUnit,
} from '../types'
import { ACUPriceSummary } from './acu-price-summary'
import { ModelBillingModeBadge } from './model-billing-mode-badge'
import { ModelPerfBadge, type ModelPerfBadgeData } from './model-perf-badge'

export interface ModelCardProps {
  model: PricingModel
  onClick: () => void
  priceRate?: number
  usdExchangeRate?: number
  tokenUnit?: TokenUnit
  showRechargePrice?: boolean
  selectedGroup?: string
  perf?: ModelPerfBadgeData
  pricingDisplayMode: PricingDisplayMode
}

function ACUPricingTooltip(props: {
  payable?: PricingPayable
  payableByProtocol?: Record<string, PricingPayable>
  reference?: PricingReference
}) {
  const { t } = useTranslation()
  const protocolPrices = [
    {
      key: 'responses',
      label: t('OpenAI Responses (Codex)'),
    },
    {
      key: 'messages',
      label: t('Anthropic Messages (Claude protocol)'),
    },
    {
      key: 'chat_completions',
      label: t('OpenAI Chat Completions'),
    },
    { key: 'gemini', label: t('Gemini') },
  ]
    .map((protocol) => ({
      ...protocol,
      price: props.payableByProtocol?.[protocol.key],
    }))
    .filter(
      (protocol): protocol is typeof protocol & { price: PricingPayable } =>
        protocol.price !== undefined
    )
  const defaultProtocol = defaultACUPricingProtocol(props.payableByProtocol)
  const protocolLabels = {
    responses: t('Responses'),
    messages: t('Messages'),
    chat_completions: t('Chat Completions'),
    gemini: t('Gemini'),
  }
  const defaultProtocolLabel = defaultProtocol
    ? protocolLabels[defaultProtocol]
    : undefined
  return (
    <TooltipProvider delay={100}>
      <Tooltip>
        <TooltipTrigger
          type='button'
          aria-label={t('Pricing details')}
          className='text-muted-foreground hover:text-foreground inline-flex size-5 items-center justify-center rounded-sm'
        >
          <Info className='size-3.5' />
        </TooltipTrigger>
        <TooltipContent className='block max-w-80 space-y-3 p-3 leading-relaxed'>
          {props.payable && (
            <div>
              <p className='font-semibold'>
                {t('Current platform estimate')}
                {defaultProtocolLabel ? ` · ${defaultProtocolLabel}` : ''}
              </p>
              {props.payable.context_tiers && (
                <p>
                  {t('Standard')}: {t('Input')} &lt;={' '}
                  {props.payable.context_tiers.thresholdTokens.toLocaleString()}{' '}
                  Tokens
                </p>
              )}
              <p>
                {t('Input')}:{' '}
                {formatACUCNY(props.payable.input_cny_per_million)} / 1M Tokens
              </p>
              <p>
                {t('Output')}:{' '}
                {formatACUCNY(props.payable.output_cny_per_million)} / 1M Tokens
              </p>
              {props.payable.cached_input_cny_per_million !== undefined && (
                <p>
                  {t('Cached')}:{' '}
                  {formatACUCNY(props.payable.cached_input_cny_per_million)} /
                  1M Tokens
                </p>
              )}
              {props.payable.status === 'estimated' && (
                <p>
                  {t('Price status')}: {t('Estimated')}
                </p>
              )}
              {props.payable.context_tiers && (
                <div className='border-background/20 mt-2 border-t pt-2'>
                  <p>
                    {t('Input')} &gt;{' '}
                    {props.payable.context_tiers.thresholdTokens.toLocaleString()}{' '}
                    Tokens
                  </p>
                  <p>
                    {t('Input')}:{' '}
                    {formatACUCNY(
                      props.payable.context_tiers.longContext
                        .inputPricePerMillion
                    )}{' '}
                    / 1M
                  </p>
                  <p>
                    {t('Output')}:{' '}
                    {formatACUCNY(
                      props.payable.context_tiers.longContext
                        .outputPricePerMillion
                    )}{' '}
                    / 1M
                  </p>
                  {props.payable.context_tiers.longContext
                    .cachedInputPricePerMillion !== undefined && (
                    <p>
                      {t('Cached')}:{' '}
                      {formatACUCNY(
                        props.payable.context_tiers.longContext
                          .cachedInputPricePerMillion
                      )}{' '}
                      / 1M
                    </p>
                  )}
                </div>
              )}
            </div>
          )}
          {protocolPrices.length > 1 && (
            <div className='border-background/20 border-t pt-2'>
              {protocolPrices.map((protocol) => (
                <p key={protocol.key}>
                  {protocol.label}: {t('Input')}{' '}
                  {formatACUCNY(protocol.price.input_cny_per_million)} /{' '}
                  {t('Output')}{' '}
                  {formatACUCNY(protocol.price.output_cny_per_million)} / 1M
                  Tokens
                </p>
              ))}
            </div>
          )}
          {props.reference ? (
            <div>
              <p className='font-semibold'>
                {t('Official or public reference')}
              </p>
              <p>
                {t('Input')}:{' '}
                {formatACUCNY(props.reference.input_cny_per_million)} / 1M
                Tokens
              </p>
              <p>
                {t('Output')}:{' '}
                {formatACUCNY(props.reference.output_cny_per_million)} / 1M
                Tokens
              </p>
              {props.reference.context_tiers && (
                <div className='border-background/20 mt-2 border-t pt-2'>
                  <p>
                    {t('Input')} &gt;{' '}
                    {props.reference.context_tiers.thresholdTokens.toLocaleString()}{' '}
                    Tokens
                  </p>
                  <p>
                    {t('Input')}:{' '}
                    {formatACUCNY(
                      props.reference.context_tiers.longContext
                        .inputPricePerMillion
                    )}{' '}
                    / 1M
                  </p>
                  <p>
                    {t('Output')}:{' '}
                    {formatACUCNY(
                      props.reference.context_tiers.longContext
                        .outputPricePerMillion
                    )}{' '}
                    / 1M
                  </p>
                </div>
              )}
              {props.reference.cached_input_cny_per_million !== undefined && (
                <p>
                  {t('Cached')}:{' '}
                  {formatACUCNY(props.reference.cached_input_cny_per_million)} /
                  1M Tokens
                </p>
              )}
              <p>
                {t('Reference source')}:{' '}
                {formatPublicReferenceSource(
                  props.reference,
                  t('Official pricing'),
                  t('OpenRouter public pricing')
                )}
              </p>
              <p>
                {t('Updated')}: {props.reference.observed_at}
              </p>
            </div>
          ) : (
            <p>{t('No comparable public reference price')}</p>
          )}
          <p className='border-background/20 border-t pt-2 opacity-80'>
            {t(
              'Models are billed at their fixed retail prices. Judge evaluations carry no additional charge.'
            )}
          </p>
        </TooltipContent>
      </Tooltip>
    </TooltipProvider>
  )
}

export const ModelCard = memo(function ModelCard(props: ModelCardProps) {
  const { t } = useTranslation()
  const { copyToClipboard } = useCopyToClipboard()
  const tokenUnit = props.tokenUnit ?? DEFAULT_TOKEN_UNIT
  const priceRate = props.priceRate ?? 1
  const usdExchangeRate = props.usdExchangeRate ?? 1
  const showRechargePrice = props.showRechargePrice ?? false
  const isTokenBased = isTokenBasedModel(props.model)
  const inputOnly = isFixedEmbeddingPrice(props.model)
  const tokenUnitLabel = tokenUnit === 'K' ? '1K' : '1M'
  const tags = parseTags(props.model.tags)
  const groups = props.model.enable_groups || []
  const endpoints = props.model.supported_endpoint_types || []
  const modelIconKey = props.model.icon || props.model.vendor_icon
  const modelIcon = modelIconKey ? getLobeIcon(modelIconKey, 28) : null
  const displayName = props.model.display_name || props.model.model_name
  const initial = displayName?.charAt(0).toUpperCase() || '?'
  const isDynamicPricing = isDynamicPricingModel(props.model)
  const hasCachedPrice = isTokenBased && props.model.cache_ratio != null
  const dynamicSummary = isDynamicPricing
    ? getDynamicPricingSummary(props.model, {
        tokenUnit,
        showRechargePrice,
        priceRate,
        usdExchangeRate,
        groupRatioMultiplier: getDynamicDisplayGroupRatio(
          props.model,
          props.selectedGroup
        ),
      })
    : null

  const hasRouteQuote = props.model.acu_quote != null
  const primaryGroup = groups.find(
    (group) => !hasRouteQuote || group !== 'default'
  )
  const bottomTags = hasRouteQuote
    ? [...new Set(tags)].filter(
        (tag) =>
          !['Messages', 'Responses', 'Chat', 'Chat Completions'].includes(tag)
      )
    : [...endpoints.slice(0, 2), ...tags.slice(0, 2)]
  const hiddenCount = hasRouteQuote
    ? 0
    : Math.max(groups.length - 1, 0) +
      Math.max(endpoints.length - 2, 0) +
      Math.max(tags.length - 2, 0)
  const description = props.model.description
  const repeatedDescription =
    hasRouteQuote &&
    description?.split(' · ').every((part) => tags.includes(part.trim()))
  const defaultProtocol = defaultACUPricingProtocol(
    props.model.payable_by_protocol
  )
  const protocolLabels = {
    responses: t('Responses'),
    messages: t('Messages'),
    chat_completions: t('Chat Completions'),
    gemini: t('Gemini'),
  }
  const defaultProtocolLabel = defaultProtocol
    ? protocolLabels[defaultProtocol]
    : undefined
  const displayedACUPayable = selectedACUPricingPayable(props.model)

  const handleCopy = (e: React.MouseEvent) => {
    e.stopPropagation()
    copyToClipboard(props.model.model_name || '')
  }

  let priceSummary: ReactNode
  if (props.model.payable?.model_multiplier) {
    priceSummary = <ACUPriceSummary model={props.model} tokenUnit={tokenUnit} />
  } else if (props.model.billing_mode === 'acu_dynamic') {
    priceSummary = (
      <span className='text-muted-foreground text-sm'>
        {props.model.pricing_label || t('Dynamic Pricing')}
      </span>
    )
  } else if (props.model.acu_quote) {
    priceSummary = <ACUPriceSummary model={props.model} tokenUnit={tokenUnit} />
  } else if (displayedACUPayable && !inputOnly) {
    const displayed = displayedACUPayable
    priceSummary = (
      <div className='flex min-w-0 flex-col gap-1'>
        <div className='text-muted-foreground flex items-center gap-1 text-xs font-medium'>
          {t('Current routed estimate')}
          {defaultProtocolLabel ? ` · ${defaultProtocolLabel}` : ''}
          <ACUPricingTooltip
            payable={displayedACUPayable}
            payableByProtocol={props.model.payable_by_protocol}
            reference={props.model.reference}
          />
        </div>
        <div className='flex flex-wrap items-baseline gap-x-3 gap-y-0.5'>
          <span>
            {t('Input')}{' '}
            <strong className='font-mono'>
              {formatACUCNY(displayed.input_cny_per_million)}
            </strong>
          </span>
          <span>
            {t('Output')}{' '}
            <strong className='font-mono'>
              {formatACUCNY(displayed.output_cny_per_million)}
            </strong>
          </span>
          {displayed.cached_input_cny_per_million !== undefined && (
            <span>
              {t('Cached')}{' '}
              <strong className='font-mono'>
                {formatACUCNY(displayed.cached_input_cny_per_million)}
              </strong>
            </span>
          )}
        </div>
      </div>
    )
  } else if (dynamicSummary) {
    if (dynamicSummary.isSpecialExpression) {
      priceSummary = (
        <span className='min-w-0'>
          <span className='text-amber-700 dark:text-amber-300'>
            {t('Special billing expression')}
          </span>
          <code className='text-muted-foreground/70 mt-0.5 line-clamp-1 block font-mono text-[11px] break-all'>
            {dynamicSummary.rawExpression}
          </code>
        </span>
      )
    } else if (dynamicSummary.primaryEntries.length > 0) {
      priceSummary = (
        <>
          {dynamicSummary.primaryEntries.map((entry) => (
            <span
              key={entry.key}
              className='text-muted-foreground whitespace-nowrap'
            >
              {t(entry.shortLabel)}{' '}
              <span className='text-foreground font-mono font-semibold'>
                {entry.formatted}
              </span>
            </span>
          ))}
        </>
      )
    } else {
      priceSummary = (
        <span className='text-muted-foreground text-sm'>
          {props.model.pricing_label || t('Dynamic Pricing')}
        </span>
      )
    }
  } else if (isTokenBased) {
    priceSummary = (
      <>
        <span className='text-muted-foreground whitespace-nowrap'>
          {t('Input')}{' '}
          <span className='text-foreground font-mono font-semibold'>
            {formatPrice(
              props.model,
              'input',
              tokenUnit,
              showRechargePrice,
              priceRate,
              usdExchangeRate,
              props.selectedGroup
            )}
          </span>
        </span>
        {!inputOnly && (
          <span className='text-muted-foreground whitespace-nowrap'>
            {t('Output')}{' '}
            <span className='text-foreground font-mono font-semibold'>
              {formatPrice(
                props.model,
                'output',
                tokenUnit,
                showRechargePrice,
                priceRate,
                usdExchangeRate,
                props.selectedGroup
              )}
            </span>
          </span>
        )}
        {hasCachedPrice && (
          <span className='text-muted-foreground whitespace-nowrap'>
            {t('Cached')}{' '}
            <span className='text-foreground font-mono font-semibold'>
              {formatPrice(
                props.model,
                'cache',
                tokenUnit,
                showRechargePrice,
                priceRate,
                usdExchangeRate,
                props.selectedGroup
              )}
            </span>
          </span>
        )}
      </>
    )
  } else {
    priceSummary = (
      <span className='text-muted-foreground whitespace-nowrap'>
        <span className='text-foreground font-mono font-semibold'>
          {formatRequestPrice(
            props.model,
            showRechargePrice,
            priceRate,
            usdExchangeRate,
            props.selectedGroup
          )}
        </span>{' '}
        / {t(mediaPriceUnit(props.model))}
      </span>
    )
  }

  return (
    <article
      aria-label={displayName}
      className={cn(
        'group relative flex h-full min-w-0 flex-col rounded-lg border p-4 transition-colors sm:p-5',
        'hover:bg-muted/20'
      )}
    >
      <header className='flex items-start justify-between gap-3'>
        <div className='flex min-w-0 items-start gap-2.5 sm:gap-3'>
          <div className='bg-muted/40 flex size-9 shrink-0 items-center justify-center rounded-lg sm:size-10'>
            {modelIcon || (
              <span className='text-muted-foreground text-sm font-bold'>
                {initial}
              </span>
            )}
          </div>
          <div className='min-w-0'>
            <h3 className='text-foreground text-[15px] leading-snug font-semibold [overflow-wrap:anywhere] break-words'>
              {displayName}
            </h3>
            {displayName !== props.model.model_name && (
              <div className='text-muted-foreground mt-1 font-mono text-[11px] leading-relaxed [overflow-wrap:anywhere] break-words'>
                {props.model.model_name}
              </div>
            )}
          </div>
        </div>

        <div className='shrink-0'>
          <button
            type='button'
            onClick={handleCopy}
            className='text-muted-foreground hover:text-foreground hover:bg-muted rounded-md border p-1.5 transition-colors'
            title={t('Copy')}
            aria-label={t('Copy')}
          >
            <Copy className='size-3.5' />
          </button>
        </div>
      </header>

      <div
        className={cn(
          'mt-4 min-w-0 text-sm',
          !hasRouteQuote && 'flex flex-wrap items-baseline gap-x-3 gap-y-1'
        )}
      >
        {priceSummary}
      </div>

      {description && !repeatedDescription && (
        <p className='text-muted-foreground mt-3 line-clamp-2 text-xs leading-relaxed'>
          {description}
        </p>
      )}

      <footer className='mt-4 flex flex-1 flex-col justify-end gap-3'>
        <div className='text-muted-foreground flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1 text-xs'>
          {primaryGroup && <span className='font-medium'>{primaryGroup}</span>}
          {bottomTags.map((item) => (
            <span key={item}>{item}</span>
          ))}
          {!hasRouteQuote && isTokenBasedModel(props.model) && (
            <span className='text-muted-foreground/50 text-xs'>
              {tokenUnitLabel}
            </span>
          )}
          {hiddenCount > 0 && (
            <span className='text-muted-foreground/40 text-xs'>
              +{hiddenCount}
            </span>
          )}
        </div>
        <div className='flex flex-wrap items-center justify-between gap-3 border-t pt-3'>
          <div className='flex min-w-0 flex-wrap items-center gap-3'>
            <ModelBillingModeBadge model={props.model} />
            <ModelPerfBadge
              perf={props.perf}
              latency={
                props.model.acu_quote
                  ? {
                      label: t('Top route first token'),
                      value: props.model.acu_quote.routes.find(
                        (route) => route.selected
                      )?.first_token_latency_ms,
                    }
                  : undefined
              }
            />
          </div>
          <button
            type='button'
            onClick={props.onClick}
            className='text-muted-foreground hover:text-foreground inline-flex shrink-0 items-center gap-1 py-1 text-xs transition-colors'
          >
            {t('Details')}
            <ChevronRight className='size-3.5' />
          </button>
        </div>
      </footer>
    </article>
  )
})
