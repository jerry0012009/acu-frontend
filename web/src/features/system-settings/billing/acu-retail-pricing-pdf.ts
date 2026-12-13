type TokenPrices = {
  inputPricePerMillion?: number
  outputPricePerMillion?: number
  cachedInputPricePerMillion?: number
  cacheWritePricePerMillion?: number
}

type RetailRates = {
  input_cny_per_million: number
  output_cny_per_million?: number
  cached_input_cny_per_million?: number
  cache_write_cny_per_million?: number
  context_tiers?: {
    thresholdTokens: number
    standard: TokenPrices
    longContext: TokenPrices
  }
}

export type RetailPriceModel = {
  model_name: string
  payable?: RetailRates
  reference?: RetailRates
  official_reference?: RetailRates
  media_pricing?: {
    unit: string
    output_cny: number
    input_cny_per_million?: number
    text_output_cny_per_million?: number
    official_reference?: {
      output_usd: number
      fx_cny_per_usd: number
      basis?: string
    }
  }
}

export type RouterPricingProfile = {
  canonicalModel: string
  protocol?: string[]
  preferred: boolean
  routingEligibility?: string
  supplierCostFactor?: number | null
  conversionFactor?: number
  supplierPricing?: {
    currency: string
    tiers: Array<{
      tier: string
      thresholdTokens?: number
      prices: TokenPrices
    }>
  }
  availableSupplierPricingAverage: Array<{
    tier: string
    currency: string
    prices: TokenPrices
  }>
}

export type MediaCosts = Record<
  string,
  Array<{ unit: string; costCny: number; referenceCny?: number }>
>

type ReportPrices = [string, string, string, string]

export type RetailPricingReportRow = {
  modelId: string
  tier: string
  unit: string
  retail: ReportPrices
  preferred: ReportPrices
  average: ReportPrices
  reference: ReportPrices
}

type RetailPricingReport = {
  generatedAt: string
  rows: RetailPricingReportRow[]
}

export type RetailPricingReportKind = 'full' | 'customer'

const fields = [
  'inputPricePerMillion',
  'outputPricePerMillion',
  'cachedInputPricePerMillion',
  'cacheWritePricePerMillion',
] as const

function valid(value: number | undefined | null): value is number {
  return value != null && Number.isFinite(value) && value >= 0
}

function amount(value: number | undefined) {
  if (!valid(value)) return '—'
  return String(Number(value.toPrecision(10)))
}

function reportPrices(prices: TokenPrices | undefined): ReportPrices {
  return fields.map((field) => amount(prices?.[field])) as ReportPrices
}

function supplierThreshold(profile: RouterPricingProfile) {
  const quote = profile.supplierPricing
  return quote?.tiers.find((t) => t.thresholdTokens != null)?.thresholdTokens
}

function supplierCosts(
  model: RetailPriceModel,
  profiles: RouterPricingProfile[],
  leader: RouterPricingProfile | undefined,
  context: number
) {
  const official = retailRates(model.official_reference, context)
  const reference = retailRates(model.reference, context)
  const retail = retailRates(model.payable, context)
  const samples = profiles.map((profile) => {
    const quote = profile.supplierPricing
    if (quote && quote.currency !== 'CNY') {
      throw new Error('Supplier pricing must be expressed in CNY')
    }
    const tier =
      context > (supplierThreshold(profile) ?? Infinity)
        ? 'long_context'
        : 'standard'
    const rates = quote?.tiers.find((entry) => entry.tier === tier)?.prices
    return { profile, rates }
  })
  const preferred: ReportPrices = ['—', '—', '—', '—']
  const average: ReportPrices = ['—', '—', '—', '—']
  for (const [index, field] of fields.entries()) {
    const base = official[field] ?? reference[field] ?? retail[field]
    const values = samples.flatMap((sample) => {
      const { profile, rates } = sample
      const direct = rates?.[field]
      if (valid(direct)) return [{ profile, value: direct }]
      if (!valid(base)) return []
      let factor = profile.supplierCostFactor
      if (
        !valid(factor) &&
        valid(rates?.inputPricePerMillion) &&
        official.inputPricePerMillion &&
        official.inputPricePerMillion > 0
      ) {
        factor = rates.inputPricePerMillion / official.inputPricePerMillion
      }
      if (!valid(factor)) factor = profile.conversionFactor
      if (!valid(factor) || !valid(base * factor)) return []
      return [{ profile, value: base * factor }]
    })
    const best = values.find((v) => v.profile === leader)
    let mean = base
    if (values.length) {
      mean = values.reduce((sum, v) => sum + v.value, 0) / values.length
    }
    preferred[index] = amount(best?.value ?? mean)
    average[index] = amount(mean)
  }
  return { preferred, average }
}

function retailRates(rates: RetailRates | undefined, contextTokens: number) {
  if (rates?.context_tiers) {
    return contextTokens > rates.context_tiers.thresholdTokens
      ? rates.context_tiers.longContext
      : rates.context_tiers.standard
  }
  return {
    inputPricePerMillion: rates?.input_cny_per_million,
    outputPricePerMillion: rates?.output_cny_per_million,
    cachedInputPricePerMillion: rates?.cached_input_cny_per_million,
    cacheWritePricePerMillion: rates?.cache_write_cny_per_million,
  }
}

export function buildRetailPricingReport(
  profiles: RouterPricingProfile[],
  priceModels: RetailPriceModel[],
  generatedAt: string,
  modelOrder: string[],
  mediaCosts: MediaCosts = {}
): RetailPricingReport {
  const profilesByModel = new Map<string, RouterPricingProfile[]>()
  for (const profile of profiles) {
    const rows = profilesByModel.get(profile.canonicalModel) ?? []
    rows.push(profile)
    profilesByModel.set(profile.canonicalModel, rows)
  }
  const pricesByModel = new Map(
    priceModels.map((model) => [model.model_name, model])
  )
  const rows: RetailPricingReportRow[] = []
  const exportOrder = [
    ...modelOrder,
    ...Object.keys(mediaCosts).filter(
      (modelId) => !modelOrder.includes(modelId)
    ),
  ]
  for (const modelId of exportOrder) {
    const configuredModel = pricesByModel.get(modelId)
    const mediaEntries = mediaCosts[modelId] ?? []
    const fallbackMedia = mediaEntries[0]
    const model =
      configuredModel ??
      (fallbackMedia
        ? {
            model_name: modelId,
            media_pricing: { unit: fallbackMedia.unit, output_cny: 0 },
          }
        : undefined)
    if (!model) continue
    if (model.media_pricing) {
      const media = model.media_pricing
      const reference = media.official_reference
      const seedance720 =
        media.unit === 'second' &&
        modelId.startsWith('doubao-seedance-') &&
        reference?.basis === 'official_720p_5s_example'
      // Match the video adaptor's pixel-area billing to the 16:9 reference.
      const scale = seedance720 ? (1280 * 720) / (864 * 480) : 1
      let tier = '媒体输出'
      if (seedance720) tier += ' 720p'
      else if (reference?.basis === 'video_480p') tier += ' 480p'
      const costs = mediaEntries.filter(
        (c) => c.unit === media.unit && valid(c.costCny)
      )
      const first = costs[0]?.costCny ?? media.output_cny
      const mean = costs.length
        ? costs.reduce((sum, c) => sum + c.costCny, 0) / costs.length
        : first
      rows.push({
        modelId,
        tier,
        unit:
          {
            image: '元/张',
            call: '元/次',
            second: '元/秒',
            million_image_tokens: '元/百万图像 token',
          }[media.unit] ?? media.unit,
        retail: configuredModel
          ? reportPrices({ outputPricePerMillion: media.output_cny * scale })
          : reportPrices(undefined),
        preferred: ['—', amount(first * scale), '—', '—'],
        average: ['—', amount(mean * scale), '—', '—'],
        reference: reportPrices({
          outputPricePerMillion: reference
            ? reference.output_usd * reference.fx_cny_per_usd
            : fallbackMedia?.referenceCny,
        }),
      })
      if (
        media.input_cny_per_million != null ||
        media.text_output_cny_per_million != null
      ) {
        rows.push({
          modelId,
          tier: '文本',
          unit: '元/百万 token',
          retail: reportPrices({
            inputPricePerMillion: media.input_cny_per_million,
            outputPricePerMillion: media.text_output_cny_per_million,
          }),
          preferred: [
            amount(media.input_cny_per_million),
            amount(media.text_output_cny_per_million),
            '—',
            '—',
          ],
          average: [
            amount(media.input_cny_per_million),
            amount(media.text_output_cny_per_million),
            '—',
            '—',
          ],
          reference: reportPrices(undefined),
        })
      }
      continue
    }
    const configured = profilesByModel.get(modelId) ?? []
    const active = configured.filter((p) => p.routingEligibility === 'eligible')
    const modelProfiles = active.length
      ? active
      : configured.filter((p) => p.routingEligibility !== 'profile_disabled')
    let nativeProtocol = 'chat_completions'
    if (model.model_name.startsWith('claude')) nativeProtocol = 'messages'
    else if (model.model_name.startsWith('gpt')) nativeProtocol = 'responses'
    else if (model.model_name.startsWith('gemini')) nativeProtocol = 'gemini'
    const leaders = modelProfiles.filter((profile) => profile.preferred)
    const preferred =
      leaders.find((profile) => profile.protocol?.[0] === nativeProtocol) ??
      leaders.find((profile) => profile.protocol?.includes(nativeProtocol)) ??
      leaders[0]
    const retailThreshold = model.payable?.context_tiers?.thresholdTokens
    const officialThreshold =
      model.official_reference?.context_tiers?.thresholdTokens
    const thresholds = [
      ...new Set(
        [
          retailThreshold,
          officialThreshold,
          model.reference?.context_tiers?.thresholdTokens,
          ...modelProfiles.map(supplierThreshold),
        ].filter((value): value is number => valid(value) && value > 0)
      ),
    ].sort((left, right) => left - right)
    for (const [index, threshold] of [...thresholds, Infinity].entries()) {
      const lower = index === 0 ? 0 : thresholds[index - 1]
      const contextTokens = lower + 1
      let tierLabel = '标准'
      if (thresholds.length > 0) {
        const format = (count: number) => count.toLocaleString('en-US')
        if (index === 0) {
          tierLabel = `≤${format(threshold)} tokens`
        } else if (threshold === Infinity) {
          tierLabel = `>${format(lower)} tokens`
        } else if (lower + 1 === threshold) {
          tierLabel = `${format(threshold)} tokens`
        } else {
          tierLabel = `${format(lower + 1)}–${format(threshold)} tokens`
        }
      }
      const costs = supplierCosts(
        model,
        modelProfiles,
        preferred,
        contextTokens
      )
      const row: RetailPricingReportRow = {
        modelId,
        tier: tierLabel,
        unit: '元/百万 token',
        retail: reportPrices(retailRates(model.payable, contextTokens)),
        ...costs,
        reference: reportPrices(
          retailRates(model.official_reference, contextTokens)
        ),
      }
      if (['acu-auto', 'acu-high'].includes(modelId) && !model.payable) {
        row.retail = ['随选型', '随选型', '随选型', '随选型']
        row.preferred = row.average = row.retail
      }
      rows.push(row)
    }
  }
  return { generatedAt, rows }
}

const pageWidth = 1191
const pageHeight = 842
const margin = 28
const modelWidth = 247
const priceWidth = (pageWidth - margin * 2 - modelWidth) / 16
const fontFamily = 'Arial, "WenQuanYi Zen Hei", sans-serif'

function drawFittedText(
  context: CanvasRenderingContext2D,
  text: string,
  x: number,
  y: number,
  width: number,
  size: number,
  bold = false
) {
  context.font = `${bold ? 'bold ' : ''}${size}px ${fontFamily}`
  const measured = context.measureText(text).width
  if (measured > width) {
    context.font = `${bold ? 'bold ' : ''}${(size * width) / measured}px ${fontFamily}`
  }
  context.fillText(text, x, y)
}

async function createFullRetailPricingPdf(report: RetailPricingReport) {
  const { jsPDF } = await import('jspdf')
  const pdf = new jsPDF({
    orientation: 'landscape',
    unit: 'pt',
    format: [pageWidth, pageHeight],
    compress: true,
  })
  pdf.setProperties({ title: 'ACU 模型价格', author: 'ACU' })
  const canvas = document.createElement('canvas')
  canvas.width = pageWidth * 2
  canvas.height = pageHeight * 2
  const context = canvas.getContext('2d')
  if (!context) throw new Error('PDF canvas is unavailable')
  context.scale(2, 2)
  let y = 0
  let pageNumber = 0

  const startPage = () => {
    context.fillStyle = '#ffffff'
    context.fillRect(0, 0, pageWidth, pageHeight)
    context.fillStyle = '#171717'
    drawFittedText(context, 'ACU 模型价格', margin, 38, 420, 24, true)
    context.textAlign = 'right'
    drawFittedText(
      context,
      `快照 ${report.generatedAt} · ${modelCount} 个精确 ID`,
      pageWidth - margin,
      38,
      500,
      12
    )
    context.textAlign = 'left'
    context.fillStyle = '#e8e8e8'
    context.fillRect(margin, 63, pageWidth - margin * 2, 51)
    context.fillStyle = '#171717'
    drawFittedText(
      context,
      '精确模型 ID / 规格与计价单位',
      margin + 8,
      93,
      modelWidth - 16,
      13,
      true
    )
    for (const [index, label] of [
      'ACU 用户',
      '实时供应成本',
      '平均供应成本',
      '官方 API 基准（元）',
    ].entries()) {
      const left = margin + modelWidth + index * priceWidth * 4
      context.fillStyle = index % 2 === 0 ? '#dfdfdf' : '#e8e8e8'
      context.fillRect(left, 63, priceWidth * 4, 51)
      context.fillStyle = '#171717'
      drawFittedText(
        context,
        label,
        left + 8,
        82,
        priceWidth * 4 - 16,
        14,
        true
      )
      for (const [field, heading] of [
        '输入',
        '输出',
        '缓存读',
        '缓存写',
      ].entries()) {
        drawFittedText(
          context,
          heading,
          left + field * priceWidth + 4,
          104,
          priceWidth - 8,
          11
        )
      }
    }
    y = 114
    pageNumber += 1
  }
  const finishPage = () => {
    context.fillStyle = '#525252'
    drawFittedText(
      context,
      '供应成本按配置计算，均价按同档可用线路等权。缺项按参考价或用户价补齐；短横表示不适用。',
      margin,
      pageHeight - 21,
      1000,
      11
    )
    drawFittedText(
      context,
      String(pageNumber),
      pageWidth - 50,
      pageHeight - 21,
      25,
      12
    )
    pdf.addImage(
      canvas.toDataURL('image/jpeg', 0.92),
      'JPEG',
      0,
      0,
      pageWidth,
      pageHeight
    )
  }

  const tierCounts = new Map<string, number>()
  for (const row of report.rows) {
    tierCounts.set(row.modelId, (tierCounts.get(row.modelId) ?? 0) + 1)
  }
  const modelCount = tierCounts.size
  startPage()
  let previousModel = ''
  let shade = true
  for (const row of report.rows) {
    const showModel = previousModel !== row.modelId
    const groupHeight = 58 + ((tierCounts.get(row.modelId) ?? 1) - 1) * 42
    if (showModel && y + groupHeight > pageHeight - 45) {
      finishPage()
      pdf.addPage([pageWidth, pageHeight], 'landscape')
      startPage()
    }
    const rowHeight = showModel ? 58 : 42
    if (showModel) shade = !shade
    if (shade) {
      context.fillStyle = '#f7f7f7'
      context.fillRect(margin, y, pageWidth - margin * 2, rowHeight)
    }
    context.fillStyle = '#171717'
    if (showModel) {
      drawFittedText(
        context,
        row.modelId,
        margin + 8,
        y + 22,
        modelWidth - 16,
        13,
        true
      )
    }
    context.fillStyle = '#525252'
    drawFittedText(
      context,
      `${row.tier} · ${row.unit}`,
      margin + 8,
      y + (showModel ? 43 : 26),
      modelWidth - 16,
      11
    )
    context.fillStyle = '#171717'
    for (const [field, value] of [
      ...row.retail,
      ...row.preferred,
      ...row.average,
      ...row.reference,
    ].entries()) {
      const displayed =
        field >= 4 &&
        field < 12 &&
        value.length > 7 &&
        Number.isFinite(Number(value))
          ? String(Number(Number(value).toPrecision(5)))
          : value
      drawFittedText(
        context,
        displayed,
        margin + modelWidth + field * priceWidth + 4,
        y + (showModel ? 34 : 26),
        priceWidth - 8,
        15,
        true
      )
    }
    context.strokeStyle = '#e5e5e5'
    context.beginPath()
    context.moveTo(margin, y + rowHeight)
    context.lineTo(pageWidth - margin, y + rowHeight)
    context.stroke()
    y += rowHeight
    previousModel = row.modelId
  }
  finishPage()
  return pdf
}

export function relativeRetailPrices(
  row: RetailPricingReportRow
): ReportPrices {
  return row.retail.map((value, index) => {
    const retail = Number(value)
    const reference = Number(row.reference[index])
    return Number.isFinite(retail) &&
      Number.isFinite(reference) &&
      reference > 0
      ? `×${Number((retail / reference).toPrecision(6))}`
      : '—'
  }) as ReportPrices
}

async function createCustomerRetailPricingPdf(report: RetailPricingReport) {
  const groups = [
    {
      label: 'ACU 用户价格',
      prices: (row: RetailPricingReportRow) => row.retail,
    },
    {
      label: '官方 API 基准（元）',
      prices: (row: RetailPricingReportRow) => row.reference,
    },
    { label: '相对官方倍率', prices: relativeRetailPrices },
  ]
  const displayedColumnCount = groups.length * 4
  const displayedPriceWidth =
    (pageWidth - margin * 2 - modelWidth) / displayedColumnCount
  const { jsPDF } = await import('jspdf')
  const pdf = new jsPDF({
    orientation: 'landscape',
    unit: 'pt',
    format: [pageWidth, pageHeight],
    compress: true,
  })
  pdf.setProperties({
    title: 'ACU 模型用户价格',
    author: 'ACU',
  })
  const canvas = document.createElement('canvas')
  canvas.width = pageWidth * 2
  canvas.height = pageHeight * 2
  const context = canvas.getContext('2d')
  if (!context) throw new Error('PDF canvas is unavailable')
  context.scale(2, 2)
  let y = 0
  let pageNumber = 0
  const tierCounts = new Map<string, number>()
  for (const row of report.rows) {
    tierCounts.set(row.modelId, (tierCounts.get(row.modelId) ?? 0) + 1)
  }
  const modelCount = tierCounts.size

  const startPage = () => {
    context.fillStyle = '#ffffff'
    context.fillRect(0, 0, pageWidth, pageHeight)
    context.fillStyle = '#171717'
    drawFittedText(context, 'ACU 模型用户价格', margin, 38, 420, 24, true)
    context.textAlign = 'right'
    drawFittedText(
      context,
      `快照 ${report.generatedAt} · ${modelCount} 个精确 ID`,
      pageWidth - margin,
      38,
      500,
      12
    )
    context.textAlign = 'left'
    context.fillStyle = '#e8e8e8'
    context.fillRect(margin, 63, pageWidth - margin * 2, 51)
    context.fillStyle = '#171717'
    drawFittedText(
      context,
      '精确模型 ID / 规格与计价单位',
      margin + 8,
      93,
      modelWidth - 16,
      13,
      true
    )
    groups.forEach((group, index) => {
      const left = margin + modelWidth + index * displayedPriceWidth * 4
      context.fillStyle = index % 2 === 0 ? '#dfdfdf' : '#e8e8e8'
      context.fillRect(left, 63, displayedPriceWidth * 4, 51)
      context.fillStyle = '#171717'
      drawFittedText(
        context,
        group.label,
        left + 8,
        82,
        displayedPriceWidth * 4 - 16,
        14,
        true
      )
      for (const [field, heading] of [
        '输入',
        '输出',
        '缓存读',
        '缓存写',
      ].entries()) {
        drawFittedText(
          context,
          heading,
          left + field * displayedPriceWidth + 4,
          104,
          displayedPriceWidth - 8,
          11
        )
      }
    })
    y = 114
    pageNumber += 1
  }
  const finishPage = () => {
    context.fillStyle = '#525252'
    drawFittedText(
      context,
      '用户价格按当前 ACU 标价。倍率 = ACU 用户价 ÷ 官方 API 基准；无官方基准时显示短横。',
      margin,
      pageHeight - 21,
      1050,
      11
    )
    drawFittedText(
      context,
      String(pageNumber),
      pageWidth - 50,
      pageHeight - 21,
      25,
      12
    )
    pdf.addImage(
      canvas.toDataURL('image/jpeg', 0.92),
      'JPEG',
      0,
      0,
      pageWidth,
      pageHeight
    )
  }

  startPage()
  let previousModel = ''
  let shade = true
  for (const row of report.rows) {
    const showModel = previousModel !== row.modelId
    const groupHeight = 58 + ((tierCounts.get(row.modelId) ?? 1) - 1) * 42
    if (showModel && y + groupHeight > pageHeight - 45) {
      finishPage()
      pdf.addPage([pageWidth, pageHeight], 'landscape')
      startPage()
    }
    const rowHeight = showModel ? 58 : 42
    if (showModel) shade = !shade
    if (shade) {
      context.fillStyle = '#f7f7f7'
      context.fillRect(margin, y, pageWidth - margin * 2, rowHeight)
    }
    context.fillStyle = '#171717'
    if (showModel) {
      drawFittedText(
        context,
        row.modelId,
        margin + 8,
        y + 22,
        modelWidth - 16,
        13,
        true
      )
    }
    context.fillStyle = '#525252'
    drawFittedText(
      context,
      `${row.tier} · ${row.unit}`,
      margin + 8,
      y + (showModel ? 43 : 26),
      modelWidth - 16,
      11
    )
    context.fillStyle = '#171717'
    const values = groups.flatMap((group) => group.prices(row))
    values.forEach((value, field) => {
      const displayed =
        field >= 4 &&
        field < displayedColumnCount - 4 &&
        value.length > 7 &&
        Number.isFinite(Number(value))
          ? String(Number(Number(value).toPrecision(5)))
          : value
      drawFittedText(
        context,
        displayed,
        margin + modelWidth + field * displayedPriceWidth + 4,
        y + (showModel ? 34 : 26),
        displayedPriceWidth - 8,
        15,
        true
      )
    })
    context.strokeStyle = '#e5e5e5'
    context.beginPath()
    context.moveTo(margin, y + rowHeight)
    context.lineTo(pageWidth - margin, y + rowHeight)
    context.stroke()
    y += rowHeight
    previousModel = row.modelId
  }
  finishPage()
  return pdf
}

export async function downloadRetailPricingPdf(
  report: RetailPricingReport,
  kind: RetailPricingReportKind = 'full'
) {
  const pdf =
    kind === 'customer'
      ? await createCustomerRetailPricingPdf(report)
      : await createFullRetailPricingPdf(report)
  pdf.save(
    kind === 'customer' ? 'acu-model-user-pricing.pdf' : 'acu-model-pricing.pdf'
  )
}
