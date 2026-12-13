import assert from 'node:assert/strict'
import { test } from 'node:test'

import {
  buildRetailPricingReport,
  relativeRetailPrices,
  type RetailPriceModel,
  type RouterPricingProfile,
} from '../acu-retail-pricing-pdf'

const timestamp = '2026-12-12T12:00:00Z'
const retail: RetailPriceModel = {
  model_name: 'gpt-test',
  payable: {
    input_cny_per_million: 1.2,
    context_tiers: {
      thresholdTokens: 272000,
      standard: {
        inputPricePerMillion: 1.2,
        outputPricePerMillion: 4.5,
        cachedInputPricePerMillion: 0.12,
        cacheWritePricePerMillion: 1.8,
      },
      longContext: {
        inputPricePerMillion: 2.4,
        outputPricePerMillion: 8,
      },
    },
  },
  official_reference: {
    input_cny_per_million: 53.92,
    output_cny_per_million: 269.6,
    cached_input_cny_per_million: 2.696,
    cache_write_cny_per_million: 67.4,
  },
}
const preferred: RouterPricingProfile = {
  canonicalModel: retail.model_name,
  preferred: true,
  protocol: ['responses'],
  supplierPricing: {
    currency: 'CNY',
    tiers: [
      {
        tier: 'standard',
        thresholdTokens: 272000,
        prices: { inputPricePerMillion: 0.01, cacheWritePricePerMillion: 0 },
      },
      {
        tier: 'long_context',
        thresholdTokens: 272000,
        prices: { inputPricePerMillion: 0.02 },
      },
    ],
  },
  availableSupplierPricingAverage: [
    {
      tier: 'standard',
      currency: 'CNY',
      prices: { inputPricePerMillion: 0.015 },
    },
    {
      tier: 'long_context',
      currency: 'CNY',
      prices: { inputPricePerMillion: 0.035 },
    },
  ],
}

test('report keeps exact Runtime retail prices and joins the native preferred and average rates by billing tier', () => {
  const report = buildRetailPricingReport(
    [
      {
        ...preferred,
        protocol: ['chat_completions'],
        supplierPricing: undefined,
      },
      preferred,
    ],
    [retail],
    timestamp,
    [retail.model_name]
  )
  assert.equal(report.generatedAt, timestamp)
  assert.deepEqual(relativeRetailPrices(report.rows[0]), [
    '×0.0222552',
    '×0.0166914',
    '×0.0445104',
    '×0.0267062',
  ])
  assert.deepEqual(report.rows, [
    {
      modelId: retail.model_name,
      tier: '≤272,000 tokens',
      unit: '元/百万 token',
      retail: ['1.2', '4.5', '0.12', '1.8'],
      preferred: ['0.01', '0.05', '0.0005', '0'],
      average: ['0.01', '0.05', '0.0005', '0'],
      reference: ['53.92', '269.6', '2.696', '67.4'],
    },
    {
      modelId: retail.model_name,
      tier: '>272,000 tokens',
      unit: '元/百万 token',
      retail: ['2.4', '8', '—', '—'],
      preferred: ['0.02', '0.1', '0.001', '0.025'],
      average: ['0.02', '0.1', '0.001', '0.025'],
      reference: ['53.92', '269.6', '2.696', '67.4'],
    },
  ])
})

test('report does not label a supplier-credit amount as yuan', () => {
  assert.throws(
    () =>
      buildRetailPricingReport(
        [
          {
            ...preferred,
            supplierPricing: { currency: 'USD_CREDIT', tiers: [] },
          },
        ],
        [retail],
        timestamp,
        [retail.model_name]
      ),
    /must be expressed in CNY/
  )
})

test('flat retail prices remain unchanged across supplier and official context boundaries', () => {
  const flatRetail: RetailPriceModel = {
    model_name: retail.model_name,
    payable: { input_cny_per_million: 2.696 },
    official_reference: {
      input_cny_per_million: 67.4,
      context_tiers: {
        thresholdTokens: 300000,
        standard: { inputPricePerMillion: 67.4 },
        longContext: { inputPricePerMillion: 134.8 },
      },
    },
  }
  const { rows } = buildRetailPricingReport(
    [preferred],
    [flatRetail],
    timestamp,
    [flatRetail.model_name]
  )
  assert.deepEqual(
    rows.map((row) => [
      row.tier,
      row.retail[0],
      row.preferred[0],
      row.reference[0],
    ]),
    [
      ['≤272,000 tokens', '2.696', '0.01', '67.4'],
      ['272,001–300,000 tokens', '2.696', '0.02', '67.4'],
      ['>300,000 tokens', '2.696', '0.02', '134.8'],
    ]
  )
})

test('report keeps the displayed model order and excludes nonmatching prices', () => {
  const embedding: RetailPriceModel = {
    model_name: 'text-embedding-3-small',
    payable: { input_cny_per_million: 0.0674 },
  }
  const report = buildRetailPricingReport(
    [],
    [retail, embedding, { ...retail, model_name: 'other-model' }],
    timestamp,
    [embedding.model_name, retail.model_name, 'not-published']
  )
  assert.deepEqual(
    report.rows.map(({ modelId }) => modelId),
    [embedding.model_name, retail.model_name, retail.model_name]
  )
  assert.deepEqual(report.rows[0].retail, ['0.0674', '—', '—', '—'])
})

test('report does not present per-token supplier prices as per-image costs', () => {
  const image: RetailPriceModel = {
    model_name: 'image-test',
    media_pricing: {
      unit: 'image',
      output_cny: 0.125,
      input_cny_per_million: 1.5,
      text_output_cny_per_million: 3,
    },
  }
  const { rows } = buildRetailPricingReport(
    [{ ...preferred, canonicalModel: image.model_name }],
    [image],
    timestamp,
    [image.model_name]
  )
  assert.deepEqual(
    rows.map(({ unit, retail: prices, preferred: cost }) => [
      unit,
      prices,
      cost,
    ]),
    [
      ['元/张', ['—', '0.125', '—', '—'], ['—', '0.125', '—', '—']],
      ['元/百万 token', ['1.5', '3', '—', '—'], ['1.5', '3', '—', '—']],
    ]
  )
})

test('preferred estimate and verified peer contribute equally, excluding cooldown and respecting each threshold', () => {
  const first = {
    ...preferred,
    routingEligibility: 'eligible',
    supplierPricing: undefined,
    supplierCostFactor: 0.1,
  }
  const second = {
    ...preferred,
    preferred: false,
    routingEligibility: 'eligible',
    supplierPricing: {
      currency: 'CNY',
      tiers: [{ tier: 'standard', prices: { inputPricePerMillion: 2 } }],
    },
  }
  const { rows } = buildRetailPricingReport(
    [first, second, { ...second, routingEligibility: 'cooldown' }],
    [retail],
    timestamp,
    [retail.model_name]
  )
  assert.equal(rows[0].preferred[0], '5.392')
  assert.equal(rows[0].average[0], '3.696')
  assert.equal(rows[1].average[0], '3.696')
})

test('no active leader uses estimated configured prices without treating a disabled route as live', () => {
  const item = {
    ...preferred,
    preferred: false,
    routingEligibility: 'cooldown',
  }
  const { rows } = buildRetailPricingReport([item], [retail], timestamp, [
    retail.model_name,
  ])
  assert.equal(rows[1].preferred[0], '0.02')
  assert.equal(rows[1].average[0], '0.02')
})

test('per-call prices stay separate from token prices and average same-unit channels only', () => {
  const model = {
    model_name: 'test',
    media_pricing: { unit: 'call', output_cny: 1 },
  }
  const { rows } = buildRetailPricingReport([], [model], timestamp, ['test'], {
    test: [
      { unit: 'call', costCny: 0.2 },
      { unit: 'call', costCny: 0.4 },
      { unit: 'second', costCny: 9 },
    ],
  })
  assert.equal(rows[0].unit, '元/次')
  assert.equal(rows[0].preferred[1], '0.2')
  assert.equal(rows[0].average[1], '0.3')
})

test('Seedance compares retail and supply per second at the reference resolution', () => {
  const id = 'doubao-seedance-2.5'
  const { rows } = buildRetailPricingReport(
    [],
    [
      {
        model_name: id,
        media_pricing: {
          unit: 'second',
          output_cny: 0.45,
          official_reference: {
            output_usd: 0.2,
            fx_cny_per_usd: 5,
            basis: 'official_720p_5s_example',
          },
        },
      },
    ],
    timestamp,
    [],
    { [id]: [{ unit: 'second', costCny: 0.225 }] }
  )
  assert.equal(rows[0].tier, '媒体输出 720p')
  assert.equal(rows[0].retail[1], '1')
  assert.equal(rows[0].preferred[1], '0.5')
  assert.equal(rows[0].average[1], '0.5')
  assert.equal(relativeRetailPrices(rows[0])[1], '×1')
})

test('media channel prices add missing video models to the export', () => {
  const { rows } = buildRetailPricingReport([], [], timestamp, [], {
    'doubao-seedance-2.0': [
      { unit: 'second', costCny: 0.3, referenceCny: 2.022 },
    ],
  })
  assert.deepEqual(rows[0], {
    modelId: 'doubao-seedance-2.0',
    tier: '媒体输出',
    unit: '元/秒',
    retail: ['—', '—', '—', '—'],
    preferred: ['—', '0.3', '—', '—'],
    average: ['—', '0.3', '—', '—'],
    reference: ['—', '2.022', '—', '—'],
  })
})
