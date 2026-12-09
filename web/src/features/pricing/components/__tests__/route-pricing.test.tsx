import assert from 'node:assert/strict'
import test from 'node:test'

import { Window } from 'happy-dom'
import { createInstance } from 'i18next'
import React from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { I18nextProvider } from 'react-i18next'

import { formatACUCNY } from '../../lib/price'
import {
  applyPricingPreview,
  modelPricingProtocol,
} from '../../lib/pricing-comparison'
import type { ACUSelectionCorridor, PricingModel } from '../../types'
import { ACUPriceSummary, ACURouteDetails } from '../acu-price-summary'
import { ModelPerfBadge } from '../model-perf-badge'

const i18n = createInstance()
await i18n.init({
  lng: 'en',
  resources: { en: { translation: {} } },
  interpolation: { escapeValue: false },
})

const price = {
  input_cny_per_million: 1.25,
  output_cny_per_million: 5,
  status: 'estimated' as const,
  pricing_policy_version: 'test',
}

test('profile first-token latency replaces model total latency without substituting it when unknown', () => {
  for (const value of [1200, undefined]) {
    const window = render(
      <ModelPerfBadge
        perf={{ avg_latency_ms: 15000, avg_tps: 90, success_rate: 98 }}
        latency={{ label: 'Top route first token', value }}
      />
    )
    try {
      const latency = window.document.querySelector(
        '[title="Top route first token"]'
      )
      assert.ok(latency)
      assert.doesNotMatch(latency.textContent ?? '', /15s/)
      if (value) assert.match(latency.textContent ?? '', /1\.20s/)
      else assert.doesNotMatch(latency.textContent ?? '', /\d+s/)
    } finally {
      window.close()
    }
  }
})
const model: PricingModel = {
  id: 1,
  model_name: 'test',
  quota_type: 0,
  model_ratio: 0.625,
  completion_ratio: 4,
  enable_groups: [],
  payable: price,
  reference: {
    input_cny_per_million: 125 / 3,
    output_cny_per_million: 500 / 3,
    source_type: 'official',
    source_name: 'Fixture official pricing',
    observed_at: '2026-10-22',
    original_currency: 'CNY',
  },
  acu_quote: {
    status: 'ready',
    protocol: 'chat_completions',
    supply_strategy: 'balanced',
    routes: [
      {
        id: 'a',
        display_name: 'Private Supplier',
        line_code: '1234',
        public_note: 'Suitable for long conversations',
        selected: true,
        payable: price,
      },
      {
        id: 'b',
        display_name: 'Other Supplier',
        line_code: '5678',
        selected: false,
        payable: { ...price, input_cny_per_million: 2.5 },
      },
    ],
  },
}

function render(element: React.ReactNode) {
  const window = new Window()
  window.document.body.innerHTML = renderToStaticMarkup(
    <I18nextProvider i18n={i18n}>{element}</I18nextProvider>
  )
  return window
}

test('summary identifies the protocol, strategy, route count and token unit', () => {
  const window = render(<ACUPriceSummary model={model} tokenUnit='M' />)
  try {
    const text = window.document.body.textContent ?? ''
    assert.match(text, /Input.*¥1\.25/)
    assert.match(text, /Output.*¥5/)
    assert.match(text, /1M tokens/)
    assert.match(text, /Chat · Balanced routing · 2 available routes/)
    assert.equal(
      window.document.querySelector('[aria-label="Price multiplier"]')
        ?.textContent,
      '0.030x'
    )
    assert.match(text, /Official reference/)
    assert.ok(text.indexOf('0.030x') < text.indexOf('¥1.25'))
    assert.equal(
      window.document.querySelector('button')?.getAttribute('aria-label'),
      'Pricing details'
    )
  } finally {
    window.close()
  }
})

test('fixed model multiplier stays visible when route preview is unavailable', () => {
  const fixed = {
    ...model,
    payable: { ...price, model_multiplier: '0.13', price_version: 'retail-v1' },
  }
  const previewed = applyPricingPreview(
    [fixed],
    undefined,
    'responses',
    'error'
  )[0]
  assert.equal(previewed.payable?.model_multiplier, '0.13')
  const window = render(<ACUPriceSummary model={previewed} tokenUnit='M' />)
  try {
    assert.equal(
      window.document.querySelector('[aria-label="Price multiplier"]')
        ?.textContent,
      '0.030x'
    )
    assert.doesNotMatch(
      window.document.body.textContent ?? '',
      /evaluation fees|Updating price|Unable to load/
    )
    assert.equal(
      renderToStaticMarkup(
        <I18nextProvider i18n={i18n}>
          <ACURouteDetails model={fixed} tokenUnit='M' />
        </I18nextProvider>
      ),
      ''
    )
  } finally {
    window.close()
  }
})

test('published fixed pricing uses the settlement multiplier with the payable amounts', () => {
  const window = render(
    <ACUPriceSummary
      model={{
        ...model,
        payable: {
          ...price,
          model_multiplier: '0.020',
          retail_model_multiplier: '0.45',
          price_version: 'retail-fixture',
          input_cny_per_million: 0.1782,
          output_cny_per_million: 0.5346,
        },
      }}
      tokenUnit='M'
    />
  )
  try {
    const text = window.document.body.textContent ?? ''
    assert.match(
      text,
      /Fixed settlement multiplier.*0\.450x.*¥0\.1782.*¥0\.5346.*retail-fixture/
    )
    assert.doesNotMatch(text, /official|0\.020x/)
  } finally {
    window.close()
  }
})

test('platform references are never labelled official in fixed or estimated summaries', () => {
  assert.ok(model.reference)
  for (const model_multiplier of [undefined, '0.13']) {
    const window = render(
      <ACUPriceSummary
        model={{
          ...model,
          payable: { ...price, model_multiplier },
          reference: {
            ...model.reference,
            source_type: 'platform',
            source_name: 'Platform baseline',
          },
        }}
        tokenUnit='M'
      />
    )
    try {
      const text = window.document.body.textContent ?? ''
      assert.match(text, /platform reference/i)
      assert.doesNotMatch(text, /official|Official|public reference/)
    } finally {
      window.close()
    }
  }
})

test('details list the same prices and mark only the current estimated selection', () => {
  const window = render(<ACURouteDetails model={model} tokenUnit='M' />)
  try {
    const rows = window.document.querySelectorAll('tbody tr')
    assert.equal(rows.length, 2)
    assert.match(
      rows[0].textContent ?? '',
      /Line 1234.*Suitable for long conversations.*¥1\.25.*¥5.*Currently estimated selection/
    )
    assert.match(rows[1].textContent ?? '', /Line 5678.*¥2\.5.*Available/)
    assert.doesNotMatch(
      window.document.body.textContent ?? '',
      /Private Supplier|Other Supplier/
    )
    assert.equal(window.document.querySelectorAll('th[scope=col]').length, 5)
    const monitorLink = window.document.querySelector(
      'a[href="/usage-logs/channel-monitor"]'
    )
    assert.ok(monitorLink)
    assert.equal(monitorLink.textContent?.trim(), 'Manage routes')
    assert.match(
      window.document.body.textContent ?? '',
      /Manage route availability and priority weights/
    )
    assert.match(
      window.document.body.textContent ?? '',
      /Final charges use the selected model fixed retail price and actual usage\. Judge evaluations carry no additional charge\./
    )
  } finally {
    window.close()
  }
})

test('loading, error and unavailable quotes show no stale price or route table', () => {
  const quote = model.acu_quote
  assert.ok(quote)
  for (const status of ['loading', 'error', 'ready'] as const) {
    const current = {
      ...model,
      payable: undefined,
      acu_quote: { ...quote, status, routes: [] },
    }
    const window = render(
      <>
        <ACUPriceSummary model={current} tokenUnit='M' />
        <ACURouteDetails model={current} tokenUnit='M' />
      </>
    )
    try {
      const text = window.document.body.textContent ?? ''
      assert.doesNotMatch(text, /¥|Selected route/)
      assert.equal(window.document.querySelector('table'), null)
      assert.ok(window.document.querySelector('[role=status]'))
      assert.equal(
        window.document.querySelector('[aria-busy=true]') != null,
        status === 'loading'
      )
    } finally {
      window.close()
    }
  }
})

test('1K display scales the summary and each route consistently', () => {
  const window = render(
    <>
      <ACUPriceSummary model={model} tokenUnit='K' />
      <ACURouteDetails model={model} tokenUnit='K' />
    </>
  )
  try {
    assert.match(window.document.body.textContent ?? '', /¥0\.00125/)
    assert.match(
      window.document.querySelector('tbody tr')?.textContent ?? '',
      /¥0\.00125.*¥0\.005/
    )
  } finally {
    window.close()
  }
})

test('small positive CNY token prices never display as free after 1K scaling', () => {
  assert.equal(formatACUCNY(0.000000123), '¥0.000000123')
  assert.equal(formatACUCNY(0), '¥0')
})

test('a Messages-only model renders Messages retail prices and routes from a Chat-default page', () => {
  const opus: PricingModel = {
    ...model,
    model_name: 'claude-opus-5-5',
    supported_endpoint_types: ['anthropic'],
    price_currency: 'CNY',
    price_semantics: 'estimated_user_payable_price',
  }
  const protocol = modelPricingProtocol(opus, 'chat_completions')
  const corridor = {
    supplyStrategy: 'balanced',
    pricing: {
      [opus.model_name]: {
        executionProfileId: 'messages-only',
        routes: [
          {
            executionProfileId: 'messages-only',
            displayName: 'Messages route',
            lineCode: '4321',
            publicNote: 'Public Messages note',
            selected: true,
            payable: {
              inputCnyPerMillion: 1.225,
              outputCnyPerMillion: 6.125,
              status: 'estimated',
              pricingPolicyVersion: 'test',
            },
          },
        ],
      },
    },
  } as unknown as ACUSelectionCorridor
  const current = applyPricingPreview([opus], corridor, protocol, 'ready')[0]
  const window = render(
    <>
      <ACUPriceSummary model={current} tokenUnit='M' />
      <ACURouteDetails model={current} tokenUnit='M' />
    </>
  )
  try {
    const text = window.document.body.textContent ?? ''
    assert.match(text, /Messages · Balanced routing/)
    assert.match(text, /¥1\.225/)
    assert.match(text, /¥6\.125/)
    assert.match(text, /Line 4321/)
    assert.match(text, /Public Messages note/)
    assert.doesNotMatch(text, /Messages route/)
    assert.doesNotMatch(text, /Unavailable for current settings/)
  } finally {
    window.close()
  }
})

test('routes without a valid anonymous code never fall back to an internal display name', () => {
  const quote = model.acu_quote
  assert.ok(quote)
  for (const line_code of [undefined, 'supplier:model', '<unsafe>']) {
    const current: PricingModel = {
      ...model,
      acu_quote: {
        ...quote,
        routes: [{ ...quote.routes[0], line_code, public_note: undefined }],
      },
    }
    const window = render(<ACURouteDetails model={current} tokenUnit='M' />)
    try {
      assert.equal(
        window.document.querySelector('tbody th')?.textContent,
        'Route'
      )
      assert.doesNotMatch(
        window.document.body.textContent ?? '',
        /Private Supplier|supplier:model|unsafe/
      )
    } finally {
      window.close()
    }
  }
})
