import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ChevronDown, Download } from 'lucide-react'
import { useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { getPricing } from '@/features/pricing/api'
import {
  isFixedEmbeddingPrice,
  isMediaModel,
} from '@/features/pricing/lib/model-helpers'
import { formatACUCNY } from '@/features/pricing/lib/price'
import { relativePricingMultiplier } from '@/features/pricing/lib/pricing-comparison'
import { useIsAdmin } from '@/hooks/use-admin'
import { api } from '@/lib/api'

import {
  costMultiplier,
  groupByModel,
  paidCostTotals,
  pricingData,
  useRetailCostReports,
} from './acu-retail-costs'
import {
  buildRetailPricingReport,
  downloadRetailPricingPdf,
  type MediaCosts,
  type RetailPriceModel,
  type RetailPricingReportKind,
  type RouterPricingProfile,
} from './acu-retail-pricing-pdf'
import { RetailProfileDetails } from './acu-retail-profile-details'

type ModelPrice = {
  modelId: string
  multiplier: string
  visibleToUsers?: boolean
  referenceCurrency: 'USD' | 'CNY'
  referenceSource: string
  referenceObservedAt: string
  referenceVerified?: boolean
  referencePrices: Record<string, unknown>
}
type PriceBook = {
  version: string
  effectiveAt: string
  fxCnyPerUsd: string
  models: ModelPrice[]
}
type PricingResponse = {
  active: PriceBook | null
  initialModels: ModelPrice[]
  versions: Array<{
    version: string
    effective_at: string
    cancelled_at?: string | null
  }>
}

export function ACURetailPricing() {
  const { t } = useTranslation()
  const isAdmin = useIsAdmin()
  const client = useQueryClient()
  const [days, setDays] = useState(7)
  const [modelFilter, setModelFilter] = useState('')
  const [draft, setDraft] = useState<PriceBook | null>(null)
  const [reason, setReason] = useState('')
  const [preview, setPreview] = useState(false)
  const [timing, setTiming] = useState('now')
  const [baseVersion, setBaseVersion] = useState<string | null>(null)
  const [details, setDetails] = useState<string>()
  const [publication, setPublication] = useState<{
    effectiveAt: string
    status: string
  }>()
  const [confirmed, setConfirmed] = useState(false)
  const [references, setReferences] = useState('')
  const [referenceError, setReferenceError] = useState('')
  const [pendingReferences, setPendingReferences] = useState(false)
  const currentDraft = useRef('')
  currentDraft.current = JSON.stringify([draft, timing])
  const query = useQuery({
    queryKey: ['acu-retail-pricing', 'editor'],
    queryFn: ({ signal }) =>
      pricingData<PricingResponse>(
        '/api/option/acu-retail-pricing?view=editor',
        signal
      ),
  })
  const { history, media, ranks } = useRetailCostReports(days)
  const catalog = useQuery({ queryKey: ['pricing'], queryFn: getPricing })
  const published = new Map(
    (catalog.data?.data ?? []).map((row) => [row.model_name, row])
  )
  const detailQuote = published.get(details ?? '')
  const exportReport = useMutation({
    mutationFn: async (request: {
      modelOrder: string[]
      kind: RetailPricingReportKind
    }) => {
      const signal = AbortSignal.timeout(40_000)
      const [router, retail] = await Promise.all([
        request.kind === 'full'
          ? pricingData<{
              generatedAt: string
              profiles: RouterPricingProfile[]
              mediaCosts?: MediaCosts
            }>('/api/option/acu-retail-pricing-report', signal)
          : null,
        pricingData<RetailPriceModel[]>('/api/pricing?view=runtime', signal),
      ])
      const publicModels = new Set(retail.map((model) => model.model_name))
      const modelOrder =
        request.kind === 'customer'
          ? request.modelOrder.filter((modelId) => publicModels.has(modelId))
          : request.modelOrder
      const selected = new Set(modelOrder)
      for (const model of retail) {
        if (
          model.media_pricing &&
          model.model_name.toLowerCase().includes(filter)
        ) {
          selected.add(model.model_name)
        }
      }
      const selectedMediaCosts = Object.fromEntries(
        Object.entries(router?.mediaCosts ?? {}).filter(([modelId]) =>
          selected.has(modelId)
        )
      )
      const report = buildRetailPricingReport(
        router?.profiles ?? [],
        retail,
        router?.generatedAt ?? new Date().toISOString(),
        [...selected],
        selectedMediaCosts
      )
      if (!report.rows.length) throw new Error(t('No models found'))
      await downloadRetailPricingPdf(report, request.kind)
    },
    retry: false,
  })
  const rowsByModel = useMemo(
    () =>
      groupByModel([
        ...(history.data?.rows ?? []),
        ...(media.data?.rows ?? []),
      ]),
    [history.data, media.data]
  )
  const profilesByModel = useMemo(
    () => groupByModel(ranks.data?.profiles ?? []),
    [ranks.data]
  )
  const mutation = useMutation({
    mutationFn: async (publish: boolean) => {
      const submittedDraft = currentDraft.current
      let publicationTiming: number | 'now' | undefined
      if (timing === 'now') publicationTiming = 'now'
      else if (timing !== 'custom') publicationTiming = Number(timing)
      const response = await api.post(
        '/api/option/acu-retail-pricing?view=editor',
        {
          book: draft,
          reason,
          publish,
          expectedActiveVersion: baseVersion,
          timing: publicationTiming,
        }
      )
      if (!response.data.success) {
        throw new Error(response.data.message || 'Pricing update failed')
      }
      return { publish, data: response.data.data, submittedDraft }
    },
    onSuccess: (result) => {
      if (result.publish) {
        setDraft(null)
        setPreview(false)
        setPublication(result.data)
        void client.invalidateQueries({ queryKey: ['acu-retail-pricing'] })
        if (result.data.status === 'effective') {
          void client.invalidateQueries({ queryKey: ['pricing'] })
          void client.invalidateQueries({
            queryKey: ['acu-selection-corridor'],
          })
        }
      } else if (result.submittedDraft === currentDraft.current) {
        setPreview(true)
      }
    },
  })
  const cancellation = useMutation({
    mutationFn: async (version: string) => {
      const response = await api.post('/api/option/acu-retail-pricing', {
        cancelVersion: version,
        reason,
      })
      if (!response.data.success) {
        throw new Error(response.data.message || 'Cancellation failed')
      }
    },
    onSuccess: () => {
      void client.invalidateQueries({ queryKey: ['acu-retail-pricing'] })
    },
  })
  function changeDraft(next: PriceBook) {
    setDraft(next)
    setPreview(false)
    setConfirmed(false)
  }
  if (query.isPending) return <p role='status'>{t('Loading...')}</p>
  if (query.isError) return <p role='alert'>{query.error.message}</p>
  const data = query.data
  const sourcePrices = data.active?.models ?? []
  const modelPrices = draft?.models ?? [
    ...sourcePrices,
    ...data.initialModels.filter(
      (model) => !sourcePrices.some((price) => price.modelId === model.modelId)
    ),
  ]
  const totals = paidCostTotals([...rowsByModel.values()].flat())
  const totalsReady = history.isSuccess && media.isSuccess
  let requestTotal = '—'
  if (totalsReady) requestTotal = totals.calls.toLocaleString()
  else if (history.isPending || media.isPending) requestTotal = '…'
  const allModels = new Map<string, ModelPrice | null>(
    modelPrices.map((model) => [model.modelId, model])
  )
  for (const id of rowsByModel.keys()) {
    if (!allModels.has(id)) allModels.set(id, null)
  }
  for (const id of profilesByModel.keys()) {
    if (!allModels.has(id)) allModels.set(id, null)
  }
  for (const row of published.values()) {
    if (
      (isFixedEmbeddingPrice(row) || isMediaModel(row)) &&
      !allModels.has(row.model_name)
    ) {
      allModels.set(row.model_name, null)
    }
  }
  const filter = modelFilter.trim().toLowerCase()
  const visibleModels = [...allModels].filter(([id]) =>
    id.toLowerCase().includes(filter)
  )
  return (
    <section className='min-w-0 space-y-4'>
      <div className='flex flex-wrap items-center justify-between gap-3'>
        <h2 className='text-lg font-semibold'>{t('ACU Model Multipliers')}</h2>
        <div className='flex flex-wrap items-center gap-2'>
          {isAdmin && (
            <DropdownMenu>
              <DropdownMenuTrigger
                render={
                  <Button
                    size='sm'
                    variant='outline'
                    disabled={exportReport.isPending || !visibleModels.length}
                    aria-busy={exportReport.isPending}
                  />
                }
              >
                <Download aria-hidden='true' />
                {t('Export')} PDF
                <ChevronDown aria-hidden='true' />
              </DropdownMenuTrigger>
              <DropdownMenuContent align='end' className='w-64'>
                <DropdownMenuItem
                  disabled={exportReport.isPending}
                  onClick={() =>
                    exportReport.mutate({
                      modelOrder: visibleModels.map(([id]) => id),
                      kind: 'full',
                    })
                  }
                >
                  {t('Full cost report')}
                </DropdownMenuItem>
                <DropdownMenuItem
                  disabled={exportReport.isPending}
                  onClick={() =>
                    exportReport.mutate({
                      modelOrder: visibleModels.map(([id]) => id),
                      kind: 'customer',
                    })
                  }
                >
                  {t('Customer price report')}
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
          )}
          <Input
            className='w-52'
            aria-label={t('Filter models')}
            placeholder={t('Filter models')}
            value={modelFilter}
            onChange={(event) => setModelFilter(event.target.value)}
          />
          <select
            aria-label={t('Time range')}
            className='border-input h-9 rounded border px-2'
            value={days}
            onChange={(event) => setDays(Number(event.target.value))}
          >
            {[7, 30, 90].map((value) => (
              <option key={value} value={value}>
                {value} {t('days')}
              </option>
            ))}
          </select>
        </div>
      </div>
      {isAdmin && exportReport.isError && (
        <p role='alert' className='text-destructive text-sm'>
          {exportReport.error.message}
        </p>
      )}
      <dl className='flex flex-wrap gap-x-8 gap-y-2 text-sm'>
        <div>
          <dt className='text-muted-foreground'>{t('Requests')}</dt>
          <dd>{requestTotal}</dd>
        </div>
        <div>
          <dt className='text-muted-foreground'>{t('Revenue')}</dt>
          <dd>{totalsReady ? `¥${totals.revenue.toFixed(2)}` : '—'}</dd>
        </div>
        <div>
          <dt className='text-muted-foreground'>
            {t('Paid-call recorded cost')}
          </dt>
          <dd>{totalsReady ? `¥${totals.cost.toFixed(2)}` : '—'}</dd>
        </div>
        <div>
          <dt className='text-muted-foreground'>{t('Price version')}</dt>
          <dd>{data.active?.version ?? t('Not published')}</dd>
        </div>
      </dl>
      {publication && (
        <p role='status' className='text-sm'>
          {t(
            publication.status === 'effective'
              ? 'Price book is effective'
              : 'Price publication scheduled'
          )}{' '}
          · {new Date(publication.effectiveAt).toLocaleString()}
        </p>
      )}
      {(history.isError || media.isError || ranks.isError) && (
        <div role='alert' className='flex items-center gap-2 text-sm'>
          {t('Some cost or ranking data is unavailable')}
          <Button
            size='sm'
            variant='outline'
            onClick={() => {
              if (history.isError) void history.refetch()
              if (media.isError) void media.refetch()
              if (ranks.isError) void ranks.refetch()
            }}
          >
            {t('Retry')}
          </Button>
        </div>
      )}
      {!draft && (
        <Button
          onClick={() => {
            const models = structuredClone(modelPrices)
            setBaseVersion(data.active?.version ?? null)
            setTiming('now')
            setReferences(JSON.stringify(models, null, 2))
            setPendingReferences(false)
            changeDraft({
              version: `retail-${Date.now()}`,
              effectiveAt: new Date().toISOString(),
              fxCnyPerUsd: data.active?.fxCnyPerUsd ?? '6.74',
              models,
            })
          }}
        >
          {t('Create price draft')}
        </Button>
      )}
      {draft && (
        <div className='grid gap-3 sm:grid-cols-3'>
          <label className='space-y-1 text-sm'>
            {t('Price version')}
            <Input
              value={draft.version}
              onChange={(event) =>
                changeDraft({ ...draft, version: event.target.value })
              }
            />
          </label>
          <label className='space-y-1 text-sm'>
            {t('USD/CNY')}
            <Input
              inputMode='decimal'
              value={draft.fxCnyPerUsd}
              onChange={(event) =>
                changeDraft({ ...draft, fxCnyPerUsd: event.target.value })
              }
            />
          </label>
          <label className='space-y-1 text-sm'>
            {t('Effective time')}
            <select
              aria-label={t('Effective time')}
              className='border-input bg-background h-9 w-full rounded border px-2'
              value={timing}
              onChange={(event) => {
                setTiming(event.target.value)
                setPreview(false)
                setConfirmed(false)
              }}
            >
              <option value='now'>{t('Immediately')}</option>
              <option value='15'>{t('In 15 minutes')}</option>
              <option value='60'>{t('In 1 hour')}</option>
              <option value='1440'>{t('In 24 hours')}</option>
              <option value='custom'>{t('Custom time (UTC)')}</option>
            </select>
          </label>
          {timing === 'custom' && (
            <label className='space-y-1 text-sm'>
              {t('Effective at (UTC)')}
              <Input
                type='datetime-local'
                value={draft.effectiveAt ? draft.effectiveAt.slice(0, 16) : ''}
                onChange={(event) =>
                  changeDraft({
                    ...draft,
                    effectiveAt: event.target.value
                      ? `${event.target.value}:00Z`
                      : '',
                  })
                }
              />
            </label>
          )}
        </div>
      )}
      <div className='overflow-x-auto'>
        <table className='w-full min-w-[850px] text-left text-sm'>
          <thead className='border-b text-xs'>
            <tr>
              {[
                t('Model'),
                t('Requests'),
                t('Revenue'),
                t('Paid-call recorded cost'),
                t('Paid-call cost multiplier'),
                t('Suggested multiplier from historical costs'),
                t('Top profiles by protocol'),
                t('Fixed settlement multiplier'),
                t('User visibility'),
                t('Relative to official price'),
                t('Details'),
              ].map((label) => (
                <th className='px-2 py-3 font-medium' key={label}>
                  {label}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {visibleModels.map(([id, model]) => {
              const visibleToUsers = model?.visibleToUsers !== false
              const rows = rowsByModel.get(id) ?? []
              const quote = published.get(id)
              const embedding = quote && isFixedEmbeddingPrice(quote)
              const officialRatio =
                quote?.official_reference &&
                relativePricingMultiplier(
                  quote.payable,
                  quote.official_reference,
                  20_000,
                  embedding ? 0 : 2_000
                )
              const totals = paidCostTotals(rows)
              const leaders = (profilesByModel.get(id) ?? []).filter(
                (profile) => profile.rank === 1
              )
              return (
                <tr key={id} className='border-b'>
                  <th className='px-2 py-2 font-medium'>
                    {id}
                    {embedding && quote?.payable && (
                      <div className='text-muted-foreground text-xs'>
                        {t('Embeddings')} · {t('Input')}{' '}
                        {formatACUCNY(quote.payable.input_cny_per_million)} / 1M
                      </div>
                    )}
                  </th>
                  <td className='px-2 py-2 tabular-nums'>
                    {rows.length ? totals.calls : '—'}
                  </td>
                  <td className='px-2 py-2 tabular-nums'>
                    {rows.length ? `¥${totals.revenue.toFixed(2)}` : '—'}
                  </td>
                  <td className='px-2 py-2 tabular-nums'>
                    {rows.length ? `¥${totals.cost.toFixed(2)}` : '—'}
                  </td>
                  <td className='px-2 py-2 tabular-nums'>
                    {costMultiplier(totals.multiplier)}
                  </td>
                  <td className='px-2 py-2 tabular-nums'>
                    {costMultiplier(totals.suggested, 3)}
                  </td>
                  <td className='min-w-36 px-2 py-2 text-xs'>
                    {leaders.map((profile) => (
                      <div key={profile.executionProfileId}>
                        <span className='text-muted-foreground'>
                          {profile.protocols?.[0]} ·{' '}
                        </span>
                        {profile.channel}{' '}
                        <strong className='tabular-nums'>
                          {costMultiplier(profile.costMultiplier)}
                        </strong>
                      </div>
                    ))}
                    {!leaders.length && (ranks.isPending ? '…' : '—')}
                  </td>
                  <td className='px-2 py-2'>
                    {draft && model ? (
                      <Input
                        aria-label={`${model.modelId} ${t('Fixed settlement multiplier')}`}
                        className='w-24'
                        inputMode='decimal'
                        value={model.multiplier}
                        onChange={(event) =>
                          changeDraft({
                            ...draft,
                            models: draft.models.map((item) =>
                              item.modelId === id
                                ? { ...item, multiplier: event.target.value }
                                : item
                            ),
                          })
                        }
                      />
                    ) : (
                      model?.multiplier || '—'
                    )}
                  </td>
                  <td className='px-2 py-2'>
                    {model ? (
                      <div className='flex items-center gap-3'>
                        {draft && (
                          <Switch
                            aria-label={`${id} ${t('Show to users')}`}
                            checked={visibleToUsers}
                            disabled={
                              mutation.isPending && mutation.variables === true
                            }
                            onCheckedChange={(checked) =>
                              changeDraft({
                                ...draft,
                                models: draft.models.map((item) =>
                                  item.modelId === id
                                    ? { ...item, visibleToUsers: checked }
                                    : item
                                ),
                              })
                            }
                          />
                        )}
                        <span>
                          {visibleToUsers
                            ? t('Shown to users')
                            : t('Hidden from users')}
                        </span>
                      </div>
                    ) : (
                      '—'
                    )}
                  </td>
                  <td className='px-2 py-2 tabular-nums'>
                    {costMultiplier(officialRatio)}
                  </td>
                  <td className='px-2 py-2'>
                    <Button
                      size='sm'
                      variant='outline'
                      aria-label={`${id} ${t('Details')}`}
                      onClick={() => setDetails(id)}
                    >
                      {t('Details')}
                    </Button>
                  </td>
                </tr>
              )
            })}
          </tbody>
        </table>
      </div>
      <RetailProfileDetails
        modelId={details}
        embeddingInputCny={
          detailQuote && isFixedEmbeddingPrice(detailQuote)
            ? detailQuote.payable?.input_cny_per_million
            : undefined
        }
        days={days}
        profiles={profilesByModel.get(details ?? '') ?? []}
        rows={rowsByModel.get(details ?? '') ?? []}
        loading={ranks.isPending}
        failed={ranks.isError}
        close={() => setDetails(undefined)}
      />
      {draft && (
        <div className='space-y-3'>
          <details>
            <summary className='cursor-pointer text-sm'>
              {t('Reference price snapshot')}
            </summary>
            <Textarea
              aria-label={t('Reference price snapshot')}
              className='mt-2 min-h-48 font-mono text-xs'
              value={references}
              onChange={(event) => {
                setReferences(event.target.value)
                setPendingReferences(true)
                setPreview(false)
                setConfirmed(false)
              }}
            />
            <Button
              variant='outline'
              className='mt-2'
              onClick={() => {
                try {
                  const parsed: unknown = JSON.parse(references)
                  if (
                    !Array.isArray(parsed) ||
                    parsed.length !== draft.models.length ||
                    parsed.some(
                      (model) =>
                        !model ||
                        typeof model !== 'object' ||
                        !draft.models.some(
                          (item) => item.modelId === model.modelId
                        )
                    )
                  ) {
                    throw new Error(t('Invalid model reference snapshot'))
                  }
                  changeDraft({
                    ...draft,
                    models: parsed.map((model) => {
                      const current = draft.models.find(
                        (item) => item.modelId === model.modelId
                      )
                      return {
                        ...model,
                        multiplier: current?.multiplier ?? '',
                        visibleToUsers: current?.visibleToUsers,
                      }
                    }),
                  })
                  setReferenceError('')
                  setPendingReferences(false)
                } catch (error) {
                  setReferenceError(
                    error instanceof Error
                      ? error.message
                      : t('Invalid model reference snapshot')
                  )
                }
              }}
            >
              {t('Apply reference snapshot')}
            </Button>
            {referenceError && (
              <p role='alert' className='text-destructive'>
                {referenceError}
              </p>
            )}
          </details>
          <label className='block text-sm'>
            {t('Change reason')}
            <Input
              value={reason}
              onChange={(event) => setReason(event.target.value)}
            />
          </label>
          <div className='flex flex-wrap gap-3'>
            <Button
              variant='outline'
              disabled={mutation.isPending || pendingReferences}
              onClick={() => mutation.mutate(false)}
            >
              {t('Preview')}
            </Button>
            <Button
              variant='outline'
              onClick={() => {
                setDraft(null)
                setPreview(false)
              }}
            >
              {t('Cancel')}
            </Button>
          </div>
          {preview && (
            <label className='flex items-center gap-2 text-sm'>
              <input
                type='checkbox'
                checked={confirmed}
                onChange={(event) => setConfirmed(event.target.checked)}
              />
              {t('Confirm model multipliers, reference prices, and visibility')}
            </label>
          )}
          <Button
            disabled={
              !preview ||
              !confirmed ||
              !reason.trim() ||
              mutation.isPending ||
              pendingReferences
            }
            onClick={() => mutation.mutate(true)}
          >
            {t(
              timing === 'now'
                ? 'Publish immediately'
                : 'Schedule price publication'
            )}
          </Button>
        </div>
      )}
      {mutation.isError && (
        <p role='alert' className='text-destructive'>
          {mutation.error.message}
        </p>
      )}
      {cancellation.isError && (
        <p role='alert' className='text-destructive'>
          {cancellation.error.message}
        </p>
      )}
      {!draft && (
        <label className='block text-sm'>
          {t('Change reason')}
          <Input
            value={reason}
            onChange={(event) => setReason(event.target.value)}
          />
        </label>
      )}
      <ul className='text-muted-foreground space-y-1 text-xs'>
        {data.versions.map((version) => (
          <li key={version.version} className='flex items-center gap-3'>
            {version.version} ·{' '}
            {new Date(version.effective_at).toLocaleString()}
            {version.cancelled_at
              ? ` · ${t('Cancelled')}`
              : new Date(version.effective_at).getTime() > Date.now() && (
                  <Button
                    variant='outline'
                    size='sm'
                    disabled={!reason.trim() || cancellation.isPending}
                    onClick={() => cancellation.mutate(version.version)}
                  >
                    {t('Cancel scheduled publication')}
                  </Button>
                )}
          </li>
        ))}
      </ul>
    </section>
  )
}
