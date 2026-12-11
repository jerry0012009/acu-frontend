import assert from 'node:assert/strict'
import { after, describe, test } from 'node:test'

import { Window } from 'happy-dom'
import React from 'react'

Object.defineProperty(globalThis, 'React', {
  configurable: true,
  value: React,
})

const domWindow = new Window()
const domGlobals = [
  'window',
  'document',
  'navigator',
  'HTMLElement',
  'SVGElement',
  'Node',
  'Element',
  'Event',
  'CustomEvent',
  'MutationObserver',
  'requestAnimationFrame',
  'cancelAnimationFrame',
  'getComputedStyle',
] as const

for (const key of domGlobals) {
  Object.defineProperty(globalThis, key, {
    configurable: true,
    value: domWindow[key],
  })
}

const { act } = await import('react')
const { createRoot } = await import('react-dom/client')
const { createInstance } = await import('i18next')
const { I18nextProvider, initReactI18next } = await import('react-i18next')

const i18n = createInstance()
await i18n.use(initReactI18next).init({
  lng: 'en',
  resources: {
    en: {
      translation: {
        Subscription: 'Subscription',
        'Deducted by subscription': 'Deducted by subscription',
        'Includes tool-call surcharge': 'Includes tool-call surcharge',
        'View official cost reference': 'View official cost reference',
        'Cost reference': 'Cost reference',
        'Actual charge': 'Actual charge',
        'Official reference': 'Official reference',
        'Channel discount': 'Channel discount',
        'Official unit prices': 'Official unit prices',
      },
    },
  },
})

const { LogCostDisplay, FrozenCostReference } =
  await import('../log-cost-display')
const { renderToStaticMarkup } = await import('react-dom/server')
const { formatMultiplier } = await import('../../lib/format')
const { formatLogQuota } = await import('@/lib/format')
const reactTestGlobals = globalThis as typeof globalThis & {
  IS_REACT_ACT_ENVIRONMENT?: boolean
}
reactTestGlobals.IS_REACT_ACT_ENVIRONMENT = true

type RenderedCost = {
  container: HTMLDivElement
  root: ReturnType<typeof createRoot>
}

async function renderCost(
  props: React.ComponentProps<typeof LogCostDisplay>
): Promise<RenderedCost> {
  const container = document.createElement('div')
  document.body.append(container)
  const root = createRoot(container)

  await act(async () => {
    root.render(
      <I18nextProvider i18n={i18n}>
        <LogCostDisplay {...props} />
      </I18nextProvider>
    )
  })

  return { container, root }
}

async function unmountCost(rendered: RenderedCost) {
  await act(async () => rendered.root.unmount())
  rendered.container.remove()
}

function normalizedText(value: string | null): string {
  return (value ?? '').replaceAll(/\s/g, '')
}

describe('log cost display', () => {
  after(() => {
    domWindow.close()
  })

  test('keeps the regular cost visible and adds an accessible surcharge marker', async () => {
    const rendered = await renderCost({
      quota: 12500,
      other: {
        tool_surcharges: [{ name: 'lookup_customer', count: 1, price: 5 }],
      },
    })

    assert.equal(
      normalizedText(rendered.container.textContent).includes(
        normalizedText(formatLogQuota(12500))
      ),
      true
    )
    const marker = rendered.container.querySelector(
      '[data-tool-surcharge-indicator="true"]'
    )
    assert.ok(marker)
    assert.equal(
      marker.getAttribute('aria-label'),
      'Includes tool-call surcharge'
    )
    assert.equal(marker.getAttribute('tabindex'), '0')

    await unmountCost(rendered)
  })

  test('preserves the subscription badge and adds the same legacy surcharge marker', async () => {
    const rendered = await renderCost({
      quota: 5000,
      other: {
        billing_source: 'subscription',
        web_search: true,
        web_search_call_count: 1,
        web_search_price: 10,
      },
    })

    assert.equal(rendered.container.textContent?.includes('Subscription'), true)
    assert.ok(
      rendered.container.querySelector('[data-tool-surcharge-indicator="true"]')
    )

    await unmountCost(rendered)
  })

  test('shows ACU actual CNY charge instead of the internal Quota equivalent', async () => {
    const rendered = await renderCost({
      quota: 848,
      other: { user_charge_cny: '0.0084818400' },
    })

    assert.equal(normalizedText(rendered.container.textContent), '¥0.00848184')
    assert.equal(
      rendered.container.textContent?.includes(formatLogQuota(848)),
      false
    )

    await unmountCost(rendered)
  })

  test('labels the source estimate for migrated quota-only consumption', async () => {
    const rendered = await renderCost({
      quota: 50000,
      other: { migration_estimated_charge_cny: '0.5' },
    })
    try {
      assert.equal(
        normalizedText(rendered.container.textContent),
        '≈¥0.50000000'
      )
    } finally {
      await unmountCost(rendered)
    }
  })

  test('keeps zero-cost ACU records denominated in CNY', async () => {
    const rendered = await renderCost({
      quota: 0,
      other: { user_charge_cny: '0' },
    })

    assert.equal(normalizedText(rendered.container.textContent), '¥0.00000000')

    await unmountCost(rendered)
  })

  test('keeps a tiny positive frozen actual charge visible instead of rounding to zero', async () => {
    const rendered = await renderCost({
      quota: 0,
      other: {
        user_charge_cny: '0.0000000004',
        acu_cost_breakdown: { retail_price_version: 'frozen-v1' },
      },
    })
    try {
      assert.equal(
        normalizedText(rendered.container.textContent),
        '¥0.0000000004'
      )
    } finally {
      await unmountCost(rendered)
    }
  })

  test('uses frozen CNY platform reference and model multiplier instead of legacy official USD discount', async () => {
    const breakdown = {
      retail_price_version: 'frozen-v1',
      retail_reference_type: 'platform',
      retail_reference_currency: 'CNY' as const,
      retail_reference_source: 'Frozen K3 catalog',
      retail_reference_amount_cny: '0.0028740000',
      retail_model_multiplier: '0.6000000001',
      retail_reference_prices: {
        inputPricePerMillion: 4,
        outputPricePerMillion: 12,
      },
      official_reference_cost_usd: '99',
      channel_discount_multiplier: '0.01',
    }
    const rendered = await renderCost({
      quota: 0,
      other: { user_charge_cny: '0.002874', acu_cost_breakdown: breakdown },
    })
    try {
      const trigger =
        rendered.container.querySelector<HTMLButtonElement>('button')
      assert.ok(trigger)
      assert.equal(trigger.getAttribute('aria-label'), 'View cost reference')
      const text = renderToStaticMarkup(
        <I18nextProvider i18n={i18n}>
          <FrozenCostReference breakdown={breakdown} showSettlement />
        </I18nextProvider>
      )
      assert.match(text, /Platform reference/)
      assert.match(text, /Frozen K3 catalog/)
      assert.match(text, /CNY/)
      assert.match(text, /Settlement coefficient/)
      assert.match(text, /0\.6000000001x/)
      assert.match(text, /¥0\.0028740000/)
      assert.doesNotMatch(text, /Channel discount|Official unit prices|\$99/)
    } finally {
      await unmountCost(rendered)
    }
  })

  test('shows the official reference indicator without exposing internal billing', async () => {
    const rendered = await renderCost({
      quota: 848,
      other: {
        user_charge_cny: '0.0020000000',
        acu_cost_breakdown: {
          user_charge_cny: '0.0020000000',
          official_catalog_cost_usd: '0.0048250000',
          official_reference_cost_usd: '0.0048250000',
          official_input_price_per_million_usd: 5,
          official_cached_input_price_per_million_usd: 0.5,
          official_output_price_per_million_usd: 30,
          channel_discount_multiplier: '0.0829015544',
        },
        admin_info: {
          acu_cost_breakdown: {
            billing_multiplier: 0.12,
            provider_balance_charge: 0.001,
            provider_credit_cash_cost_cny: 1,
          },
        },
      },
    })

    assert.ok(
      rendered.container.querySelector('[data-cost-reference-indicator="true"]')
    )
    assert.equal(
      rendered.container.textContent?.includes('0.0048250000'),
      false
    )
    assert.equal(
      rendered.container
        .querySelector('[data-cost-reference-indicator="true"]')
        ?.getAttribute('aria-label'),
      'View official cost reference'
    )

    await unmountCost(rendered)
  })

  test('shows the same cost reference indicator for Private ACU without exposing internal billing', async () => {
    const rendered = await renderCost({
      quota: 0,
      other: {
        user_charge_cny: '0.0001627500',
        acu_cost_breakdown: {
          private_acu: true,
          private_acu_stage: 'learning',
          user_charge_cny: '0.0001627500',
          actual_total_cash_cost_cny: 0.0001302,
          retail_markup_multiplier: 1.25,
        },
      },
    })

    assert.ok(
      rendered.container.querySelector('[data-cost-reference-indicator="true"]')
    )
    assert.equal(rendered.container.textContent?.includes('0.00013020'), false)
    assert.equal(rendered.container.textContent?.includes('1.25'), false)

    await unmountCost(rendered)
  })

  test('formats channel discount multipliers with compact precision', () => {
    assert.equal(formatMultiplier(0.03), '0.030x')
    assert.equal(formatMultiplier(0.003), '0.003x')
    assert.equal(formatMultiplier(0.0104), '0.010x')
    assert.equal(formatMultiplier(0.0412), '0.041x')
    assert.equal(formatMultiplier(0.8), '0.800x')
    assert.equal(formatMultiplier(1), '1.000x')
    assert.equal(formatMultiplier(1.2), '1.200x')
    assert.equal(formatMultiplier(0.03, '×'), '0.030×')
  })
})
