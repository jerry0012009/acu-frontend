import assert from 'node:assert/strict'
import { test } from 'node:test'

import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createInstance } from 'i18next'
import React from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { I18nextProvider } from 'react-i18next'

import { ACUSupplierBalances } from '../acu-supplier-balances'

Object.defineProperty(globalThis, 'React', { configurable: true, value: React })

for (const language of ['zhCN', 'zhTW']) {
  test(`supplier balances render dated wallets in ${language}`, async () => {
    const i18n = createInstance()
    await i18n.init({
      lng: language,
      resources: {
        [language]: {
          translation: { 'Supplier balances': 'Supplier balances' },
        },
      },
    })
    assert.equal(i18n.resolvedLanguage, language)
    const client = new QueryClient()
    client.setQueryData(['acu-supplier-balances'], {
      wallets: [
        {
          id: 'qa',
          name: 'QA dated wallet',
          website: 'https://example.com',
          balanceCredits: '8',
          lowBalanceCredits: '0',
          spentCredits: '0',
          spentCny: '0',
          calibratedAt: '2026-11-29T12:00:00Z',
          lastDebitAt: '2026-11-29T12:00:00Z',
          calibrationDeltaCredits: null,
        },
      ],
      channels: [],
    })
    const html = renderToStaticMarkup(
      <I18nextProvider i18n={i18n}>
        <QueryClientProvider client={client}>
          <ACUSupplierBalances />
        </QueryClientProvider>
      </I18nextProvider>
    )
    assert.match(html, /QA dated wallet/)
    assert.match(html, /Historical model economics/)
    client.clear()
  })
}
