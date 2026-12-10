import assert from 'node:assert/strict'
import { test } from 'node:test'

import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { Window } from 'happy-dom'
import { createInstance } from 'i18next'
import React from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { I18nextProvider } from 'react-i18next'

import zh from '@/i18n/locales/zh.json'

import { ACURetailPricing } from '../acu-retail-pricing'

test('retail pricing keeps the new settlement version visible alongside unchanged historical charges and cost suggestions', async () => {
  const previousReact = Object.getOwnPropertyDescriptor(globalThis, 'React')
  Object.defineProperty(globalThis, 'React', {
    configurable: true,
    value: React,
  })
  const i18n = createInstance()
  await i18n.init({ lng: 'zh', resources: { zh } })
  const client = new QueryClient()
  const dom = new Window()
  try {
    client.setQueryData(['acu-retail-pricing', 'editor'], {
      active: {
        version: 'retail-settlement-fixture',
        models: [
          { modelId: 'deepseek-v4-pro', multiplier: '0.45' },
          { modelId: 'deepseek-v4.1-flash-1017', multiplier: '1.0' },
        ],
      },
      initialModels: [],
      versions: [],
    })
    client.setQueryData(['acu-retail-costs', 7], {
      rows: [
        {
          modelId: 'deepseek-v4-pro',
          kind: 'model',
          calls: 627,
          revenueCny: '1.534473761',
          costCny: '41.143118372',
          comparableCostCny: '4',
          referenceCny: '2',
        },
      ],
    })
    client.setQueryData(['acu-retail-media-costs', 7], { rows: [] })
    client.setQueryData(['acu-retail-profile-ranks'], { profiles: [] })
    client.setQueryData(['pricing'], {
      data: [
        {
          model_name: 'text-embedding-3-small',
          supported_endpoint_types: ['embeddings'],
          quota_type: 0,
          input_price_per_million: 0.01,
          price_semantics: 'fixed_input_token_price',
          payable: { input_cny_per_million: 0.0674 },
          official_reference: { input_cny_per_million: 0.1348 },
        },
      ],
    })
    dom.document.body.innerHTML = renderToStaticMarkup(
      <I18nextProvider i18n={i18n}>
        <QueryClientProvider client={client}>
          <ACURetailPricing />
        </QueryClientProvider>
      </I18nextProvider>
    )
    const columns = Array.from(
      dom.document.querySelectorAll('thead th'),
      (header) => header.textContent
    )
    const fixedColumn = columns.indexOf('固定结算倍率')
    const suggestedColumn = columns.indexOf('基于历史成本的建议倍率')
    assert.ok(fixedColumn >= 0)
    assert.ok(suggestedColumn >= 0)

    const [pro, control, embedding] = dom.document.querySelectorAll('tbody tr')
    assert.match(
      embedding.textContent ?? '',
      /text-embedding-3-small.*¥0\.0674/
    )
    assert.match(embedding.textContent ?? '', /×0\.5000/)
    assert.equal(pro.children[fixedColumn].textContent, '0.45')
    assert.equal(pro.children[suggestedColumn].textContent, '×2.500')
    assert.match(pro.textContent ?? '', /627¥1\.53¥41\.14/)
    assert.equal(control.children[fixedColumn].textContent, '1.0')
    assert.equal(control.children[suggestedColumn].textContent, '—')
    assert.match(
      dom.document.querySelector('dl')?.textContent ?? '',
      /retail-settlement-fixture/
    )
  } finally {
    client.clear()
    await dom.happyDOM.close()
    if (previousReact) Object.defineProperty(globalThis, 'React', previousReact)
    else Reflect.deleteProperty(globalThis, 'React')
  }
})
