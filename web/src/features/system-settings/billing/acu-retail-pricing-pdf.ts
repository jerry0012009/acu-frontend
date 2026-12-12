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
  official_reference?: RetailRates
  media_pricing?: {
    unit: string
    output_cny: number
    input_cny_per_million?: number
    text_output_cny_per_million?: number
    official_reference?: { output_usd: number; fx_cny_per_usd: number }
  }
}

export type RouterPricingProfile = {
  canonicalModel: string
  protocol?: string[]
  preferred: boolean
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

type ReportPrices = [string, string, string, string]

type RetailPricingReportRow = {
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

function reportPrices(prices: TokenPrices | undefined): ReportPrices {
  return [
    prices?.inputPricePerMillion,
    prices?.outputPricePerMillion,
    prices?.cachedInputPricePerMillion,
    prices?.cacheWritePricePerMillion,
  ].map((value) => {
    if (value == null || !Number.isFinite(value) || value < 0) return '—'
    return String(Number(value.toPrecision(10)))
  }) as ReportPrices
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
  modelOrder: string[]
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
  for (const modelId of modelOrder) {
    const model = pricesByModel.get(modelId)
    if (!model) continue
    if (model.media_pricing) {
      const media = model.media_pricing
      const reference = media.official_reference
      rows.push({
        modelId,
        tier: '媒体输出',
        unit:
          {
            image: '元/张',
            second: '元/秒',
            million_image_tokens: '元/百万图像 token',
          }[media.unit] ?? media.unit,
        retail: reportPrices({ outputPricePerMillion: media.output_cny }),
        preferred: reportPrices(undefined),
        average: reportPrices(undefined),
        reference: reportPrices({
          outputPricePerMillion: reference
            ? reference.output_usd * reference.fx_cny_per_usd
            : undefined,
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
          preferred: reportPrices(undefined),
          average: reportPrices(undefined),
          reference: reportPrices(undefined),
        })
      }
      continue
    }
    const modelProfiles = profilesByModel.get(modelId) ?? []
    let nativeProtocol = 'chat_completions'
    if (model.model_name.startsWith('claude')) nativeProtocol = 'messages'
    else if (model.model_name.startsWith('gpt')) nativeProtocol = 'responses'
    else if (model.model_name.startsWith('gemini')) nativeProtocol = 'gemini'
    const leaders = modelProfiles.filter((profile) => profile.preferred)
    const preferred =
      leaders.find((profile) => profile.protocol?.[0] === nativeProtocol) ??
      leaders.find((profile) => profile.protocol?.includes(nativeProtocol)) ??
      leaders[0]
    if (
      preferred?.supplierPricing &&
      preferred.supplierPricing.currency !== 'CNY'
    ) {
      throw new Error('Supplier pricing must be expressed in CNY')
    }
    const averages = modelProfiles[0]?.availableSupplierPricingAverage ?? []
    const retailThreshold = model.payable?.context_tiers?.thresholdTokens
    const officialThreshold =
      model.official_reference?.context_tiers?.thresholdTokens
    const supplierThreshold = preferred?.supplierPricing?.tiers.find(
      (entry) => entry.thresholdTokens != null
    )?.thresholdTokens
    const costThreshold =
      supplierThreshold ?? retailThreshold ?? officialThreshold
    const thresholds = [
      ...new Set(
        [retailThreshold, officialThreshold, supplierThreshold].filter(
          (value): value is number => value != null
        )
      ),
    ].sort((left, right) => left - right)
    for (const [index, threshold] of [...thresholds, Infinity].entries()) {
      const lower = index === 0 ? 0 : thresholds[index - 1]
      const contextTokens = lower + 1
      const supplierTier =
        supplierThreshold != null && contextTokens > supplierThreshold
          ? 'long_context'
          : 'standard'
      const averageTier =
        costThreshold != null && contextTokens > costThreshold
          ? 'long_context'
          : 'standard'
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
      const supplier = preferred?.supplierPricing?.tiers.find(
        (entry) => entry.tier === supplierTier
      )
      const average = averages.find((entry) => entry.tier === averageTier)
      if (average && average.currency !== 'CNY') {
        throw new Error('Average supplier pricing must be expressed in CNY')
      }
      const row: RetailPricingReportRow = {
        modelId,
        tier: tierLabel,
        unit: '元/百万 token',
        retail: reportPrices(retailRates(model.payable, contextTokens)),
        preferred: reportPrices(supplier?.prices),
        average: reportPrices(average?.prices),
        reference: reportPrices(
          retailRates(model.official_reference, contextTokens)
        ),
      }
      if (['acu-auto', 'acu-high'].includes(modelId) && !model.payable) {
        row.retail = ['随选型', '随选型', '随选型', '随选型']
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

export async function createRetailPricingPdf(report: RetailPricingReport) {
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
      '短横表示无该项费率或缺少同单位的已验证成本。供应均价按供应商声明的计费档位，对当前可用 Profile 等权计算。',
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
      canvas.toDataURL('image/png'),
      'PNG',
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
      drawFittedText(
        context,
        value,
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

export async function downloadRetailPricingPdf(report: RetailPricingReport) {
  const pdf = await createRetailPricingPdf(report)
  pdf.save('acu-model-pricing.pdf')
}
