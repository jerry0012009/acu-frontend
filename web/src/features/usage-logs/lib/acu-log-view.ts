import { contextPricingRates } from '@/features/pricing/lib/pricing-comparison'
import type { PricingModel } from '@/features/pricing/types'

import { frozenBilledInputTokens } from '../components/dialogs/details-dialog-model'
import type {
  AcuChannelAttempt,
  AcuCostBreakdown,
  LogOtherData,
} from '../types'

export function acuBreakdownForView(
  other: LogOtherData | null,
  isAdmin: boolean
): AcuCostBreakdown | undefined {
  const publicBreakdown = other?.acu_cost_breakdown
  if (!isAdmin) return publicBreakdown

  const adminBreakdown = other?.admin_info?.acu_cost_breakdown
  if (!adminBreakdown) return publicBreakdown
  if (!publicBreakdown) return adminBreakdown

  const publicAttempts = publicBreakdown.channel_attempts ?? []
  const adminAttempts = adminBreakdown.channel_attempts ?? []
  let attempts = publicAttempts
  if (
    !publicAttempts.some((attempt) => attempt.execution_profile_id) &&
    adminAttempts.length > 0
  ) {
    attempts = adminAttempts
  }

  return {
    ...publicBreakdown,
    ...adminBreakdown,
    channel_attempts: attempts,
  }
}

export function acuResolvedReasoningEffort(
  other: LogOtherData | null,
  breakdown?: AcuCostBreakdown
): string {
  const snapshot = breakdown?.route_decision?.decision_snapshot
  const snapshotEffort =
    snapshot?.resolvedReasoningEffort ?? snapshot?.resolved_reasoning_effort
  const value =
    (typeof snapshotEffort === 'string' ? snapshotEffort : undefined) ??
    breakdown?.decision_summary?.resolved_reasoning_effort ??
    breakdown?.reasoning_effort ??
    other?.reasoning_effort
  return value?.trim() || 'default'
}

export function acuSuccessfulAttempt(
  breakdown?: AcuCostBreakdown
): AcuChannelAttempt | undefined {
  const attempts = [...(breakdown?.channel_attempts ?? [])].sort(
    (left, right) => (right.attempt_index ?? 0) - (left.attempt_index ?? 0)
  )
  return attempts.find((attempt) => attempt.status === 'success')
}

export function acuLogProfile(breakdown?: AcuCostBreakdown) {
  const attempts = breakdown?.channel_attempts ?? []
  const attempt = acuSuccessfulAttempt(breakdown) ?? attempts.at(-1)
  const id = breakdown?.execution_profile_id ?? attempt?.execution_profile_id
  if (!id) return undefined
  return {
    id,
    provider:
      attempt?.provider ??
      breakdown?.actual_provider ??
      breakdown?.private_acu_provider,
    channel: attempt?.channel_id ?? attempt?.channel ?? breakdown?.channel_id,
    name:
      attempt?.channel_name ??
      breakdown?.channel_name ??
      breakdown?.routing_group,
    model:
      attempt?.model ??
      breakdown?.canonical_model ??
      breakdown?.private_acu_model,
    protocol: id.split(':').at(-1),
    cost:
      attempt?.effective_cost_cny ??
      breakdown?.effective_provider_cash_cost_cny,
  }
}

export function acuLogProfileName(target: { name?: string; channel?: string }) {
  const name = target.name?.trim()
  if (name && name !== target.channel) return name
  return target.channel?.replace(/^managed-(.+)-[a-f0-9]{12}$/i, '$1')
}

export function acuHasRecovery(breakdown?: AcuCostBreakdown): boolean {
  const attempts = breakdown?.channel_attempts ?? []
  return (
    attempts.some((attempt) => attempt.status === 'success') &&
    attempts.some((attempt) => attempt.status !== 'success')
  )
}

export type AcuPriceComparisonRow = {
  kind: 'input' | 'cached' | 'output'
  payableCnyPerMillion: number
  referenceCnyPerMillion: number
  multiplier: number
  savings: number
}

export type FrozenComparisonUsage = {
  input: number
  cached?: number
  output: number
}

export function frozenOfficialPriceComparison(
  bill: AcuCostBreakdown,
  model?: PricingModel,
  usage?: FrozenComparisonUsage
): { amount: number; multiplier: number; source?: string } | undefined {
  const amount = (value: unknown): number =>
    (typeof value === 'number' ||
      (typeof value === 'string' && value.trim())) &&
    Number.isFinite(Number(value)) &&
    Number(value) >= 0
      ? Number(value)
      : Number.NaN
  const charge = amount(bill.user_charge_cny)
  if (
    !Number.isFinite(charge) ||
    !bill.retail_price_version ||
    bill.retail_unbillable_reason
  ) {
    return
  }
  let official = amount(bill.retail_reference_amount_cny)
  let source = bill.retail_reference_source
  if (bill.retail_reference_type !== 'official') {
    const reference = model?.reference
    if (
      !usage ||
      !model ||
      model.model_name !== bill.retail_model_id ||
      model.pricing_version !== bill.retail_price_version ||
      reference?.source_type !== 'official'
    ) {
      return
    }
    const write = amount(bill.retail_cache_creation_input_tokens)
    const cached = usage.cached ?? Number.NaN
    const input = frozenBilledInputTokens(
      usage.input,
      cached,
      bill.retail_cache_creation_input_tokens,
      bill.retail_input_accounting_mode
    )
    if (
      input == null ||
      ![cached, write, usage.output].every(
        (value) => Number.isSafeInteger(value) && value >= 0
      )
    ) {
      return
    }
    const context = input + cached + write
    if (!Number.isSafeInteger(context)) return
    const rates = contextPricingRates(reference, context)
    if (!rates) return
    const dimensions = [
      [input, rates.input_cny_per_million],
      [cached, rates.cached_input_cny_per_million],
      [write, rates.cache_write_cny_per_million],
      [usage.output, rates.output_cny_per_million],
    ] as const
    official = dimensions.reduce(
      (sum, [tokens, rate]) =>
        tokens ? sum + (tokens * amount(rate)) / 1_000_000 : sum,
      0
    )
    source = reference.source_name
  }
  const multiplier = charge / official
  if (
    Number.isFinite(official) &&
    official > 0 &&
    Number.isFinite(multiplier)
  ) {
    return { amount: official, multiplier, source }
  }
}

export function acuPriceComparisonRows(
  model: PricingModel | undefined,
  protocol?: string
): AcuPriceComparisonRow[] {
  if (!model?.reference) return []
  const protocolKey = protocol?.toLowerCase()
  const payable =
    (protocolKey ? model.payable_by_protocol?.[protocolKey] : undefined) ??
    model.payable
  if (!payable) return []

  const values: Array<
    [AcuPriceComparisonRow['kind'], number | undefined, number | undefined]
  > = [
    [
      'input',
      payable.input_cny_per_million,
      model.reference.input_cny_per_million,
    ],
    [
      'cached',
      payable.cached_input_cny_per_million,
      model.reference.cached_input_cny_per_million,
    ],
    [
      'output',
      payable.output_cny_per_million,
      model.reference.output_cny_per_million,
    ],
  ]

  return values.flatMap(([kind, payablePrice, referencePrice]) => {
    if (
      payablePrice == null ||
      referencePrice == null ||
      !Number.isFinite(payablePrice) ||
      !Number.isFinite(referencePrice) ||
      referencePrice <= 0
    ) {
      return []
    }
    const multiplier = payablePrice / referencePrice
    return [
      {
        kind,
        payableCnyPerMillion: payablePrice,
        referenceCnyPerMillion: referencePrice,
        multiplier,
        savings: 1 - multiplier,
      },
    ]
  })
}
