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
          balanceCny: '-4',
          lowBalanceCny: '0',
          spentCny: '2',
          totalSpentCny: '6',
          calibratedAt: '2026-11-29T12:00:00Z',
          lastAccountedAt: '2026-11-29T12:00:00Z',
          calibrationDeltaCny: null,
        },
        {
          id: 'unknown',
          name: 'QA uncalibrated wallet',
          balanceCny: null,
          totalSpentCny: '12.5',
        },
      ],
      channels: [
        {
          id: 'relay-a',
          name: 'A',
          endpoints: ['https://example.com'],
          apiKeyMasked: 'sk-a********1234',
          walletId: 'qa',
        },
        { id: 'relay-b', name: 'B', endpoints: [], walletId: 'qa' },
      ],
    })
    client.setQueryData(
      ['acu-supplier-user-charges', 'with-tokens', 7],
      [
        { channelId: 'relay-a', chargeCny: '1.5', missingCnySnapshots: 0 },
        { channelId: 'relay-b', chargeCny: '2', missingCnySnapshots: 0 },
        { channelId: 'unbound', chargeCny: '0.75', missingCnySnapshots: 0 },
      ]
    )
    client.setQueryData(
      ['acu-supplier-period-costs', 7],
      [
        {
          kind: 'private',
          channelId: 'relay-a',
          costCny: '1.25',
          incomplete: '0',
        },
        {
          kind: 'probe',
          channelId: 'unbound',
          costCny: '0.125',
          incomplete: '0',
        },
        {
          kind: 'image',
          endpoint: 'https://example.com',
          costCny: '0.5',
          mediaChargeCny: '0.25',
          incomplete: '0',
        },
      ]
    )
    const html = renderToStaticMarkup(
      <I18nextProvider i18n={i18n}>
        <QueryClientProvider client={client}>
          <ACUSupplierBalances />
        </QueryClientProvider>
      </I18nextProvider>
    )
    assert.match(html, /QA dated wallet/)
    assert.match(html, /ACU user charges<\/th>/)
    const header = html.match(/<thead[^>]*>(.*?)<\/thead>/)?.[1] ?? ''
    assert.deepEqual(
      Array.from(
        header.matchAll(/<th scope="col">(.*?)<\/th>/g),
        (match) => match[1]
      ),
      [
        'Supplier',
        'Estimated balance',
        'ACU user charges',
        'Period supplier cost incl. estimates',
        'Actions',
      ]
    )
    assert.match(html, /sk-a\*{8}1234/)
    assert.match(
      html,
      /<a href="\/usage-logs\/channel-monitor\?monitorTab=retail-pricing"[^>]*>.*?Static model prices<\/a>/
    )
    assert.match(
      html,
      /QA dated wallet[\s\S]*?3\.75<\/td><td[^>]*>[^<]*1\.75<\/td>/
    )
    assert.match(
      html,
      /Without a supplier binding<\/th><td[^>]*>[^<]*0\.75<\/td><td[^>]*>[^<]*0\.125/
    )
    assert.match(
      html,
      /Period total<\/th><td[^>]*>[^<]*4\.50<\/td><td[^>]*>[^<]*1\.875/
    )
    assert.doesNotMatch(
      html,
      /Spend since calibration|Low balance|Record supplier debit/
    )
    assert.doesNotMatch(html, /Estimated upstream credits/)
    assert.match(html, /Historical model economics/)
    assert.match(html, /QA uncalibrated wallet[\s\S]*Not calibrated/)
    client.clear()
  })
}
