import assert from 'node:assert/strict'
import { test } from 'node:test'

import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { Window } from 'happy-dom'
import { createInstance } from 'i18next'
import React, { act } from 'react'
import { createRoot } from 'react-dom/client'
import { I18nextProvider } from 'react-i18next'

import zh from '@/i18n/locales/zh.json'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { ACURetailPricing } from '../acu-retail-pricing'

test('retail pricing preserves settlement and historical charges while restricting PDF export to admins', async () => {
  const i18n = createInstance()
  await i18n.init({ lng: 'zh', resources: { zh } })
  const client = new QueryClient({
    defaultOptions: { queries: { staleTime: Infinity } },
  })
  const dom = new Window()
  const globals = {
    React,
    window: dom,
    document: dom.document,
    HTMLElement: dom.HTMLElement,
    IS_REACT_ACT_ENVIRONMENT: true,
  }
  const previousGlobals = Object.entries(globals).map(([key, value]) => {
    const previous = Object.getOwnPropertyDescriptor(globalThis, key)
    Object.defineProperty(globalThis, key, { configurable: true, value })
    return [key, previous] as const
  })
  const root = createRoot(document.body)
  const previousUser = useAuthStore.getState().auth.user
  try {
    useAuthStore.getState().auth.setUser({
      id: 1,
      username: 'admin',
      role: ROLE.SUPER_ADMIN,
    })
    client.setQueryData(['acu-retail-pricing', 'editor'], {
      active: {
        version: 'retail-settlement-fixture',
        models: [
          { modelId: 'deepseek-v4-pro', multiplier: '0.45' },
          {
            modelId: 'deepseek-v4.1-flash-1017',
            multiplier: '1.0',
            visibleToUsers: false,
          },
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
    await act(async () =>
      root.render(
        <I18nextProvider i18n={i18n}>
          <QueryClientProvider client={client}>
            <ACURetailPricing />
          </QueryClientProvider>
        </I18nextProvider>
      )
    )
    assert.match(dom.document.body.textContent ?? '', /导出 PDF/)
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
    const visibilityColumn = columns.indexOf(zh.translation['User visibility'])
    assert.ok(visibilityColumn >= 0)
    assert.equal(
      pro.children[visibilityColumn].textContent,
      zh.translation['Shown to users']
    )
    assert.equal(
      control.children[visibilityColumn].textContent,
      zh.translation['Hidden from users']
    )
    assert.equal(embedding.children[visibilityColumn].textContent, '—')
    assert.equal(dom.document.querySelectorAll('[role="switch"]').length, 0)
    assert.match(
      dom.document.querySelector('dl')?.textContent ?? '',
      /retail-settlement-fixture/
    )

    await act(async () =>
      useAuthStore.getState().auth.setUser({
        id: 2,
        username: 'user',
        role: ROLE.USER,
      })
    )
    assert.doesNotMatch(dom.document.body.textContent ?? '', /导出 PDF/)

    const draftButton = [...dom.document.querySelectorAll('button')].find(
      (button) => button.textContent === zh.translation['Create price draft']
    )
    assert.ok(draftButton)
    await act(async () => draftButton.click())
    const label = zh.translation['Show to users']
    const shown = dom.document.querySelector(
      `[role="switch"][aria-label="deepseek-v4-pro ${label}"]`
    )
    const hidden = dom.document.querySelector(
      `[role="switch"][aria-label="deepseek-v4.1-flash-1017 ${label}"]`
    )
    assert.equal(shown?.getAttribute('aria-checked'), 'true')
    assert.equal(hidden?.getAttribute('aria-checked'), 'false')
    const cancel = [...dom.document.querySelectorAll('button')].find(
      (button) => button.textContent === zh.translation.Cancel
    )
    assert.ok(cancel)
    await act(async () => cancel.click())
    assert.equal(dom.document.querySelectorAll('[role="switch"]').length, 0)
  } finally {
    await act(async () => root.unmount())
    client.clear()
    await dom.happyDOM.close()
    for (const [key, previous] of previousGlobals) {
      if (previous) Object.defineProperty(globalThis, key, previous)
      else Reflect.deleteProperty(globalThis, key)
    }
    useAuthStore.getState().auth.setUser(previousUser)
  }
})
