import assert from 'node:assert/strict'
import { test } from 'node:test'

import { createInstance } from 'i18next'
import React from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { I18nextProvider } from 'react-i18next'

import { isManagedSub2API } from '../../lib/acu-supplier-token-share'
import { ACUSupplierTokenShare } from '../acu-supplier-token-share'

Object.defineProperty(globalThis, 'React', { configurable: true, value: React })

test('matches managed Sub2API provider or channel identifiers only', () => {
  assert.equal(
    isManagedSub2API({
      channelId: 'managed-sub2api-55331a0217aa',
      provider: 'internal',
    }),
    true
  )
  assert.equal(
    isManagedSub2API({ channelId: 'external-1', provider: 'sub2api' }),
    true
  )
  assert.equal(
    isManagedSub2API({ channelId: 'external-1', provider: 'other' }),
    false
  )
})

test('renders managed token ratio with period and freshness evidence', async () => {
  const i18n = createInstance()
  await i18n.init({
    lng: 'en',
    resources: {
      en: {
        translation: {
          'Sub2API token share': 'Sub2API token share',
          'Finalized ACU usage': 'Finalized ACU usage',
          'Managed Sub2API': 'Managed Sub2API',
          tokens: 'tokens',
          'Sample requests': 'Sample requests',
          'Latest recorded usage': 'Latest recorded usage',
        },
      },
    },
  })
  const html = renderToStaticMarkup(
    <I18nextProvider i18n={i18n}>
      <ACUSupplierTokenShare
        periodLabel='Last 7 days'
        isLoading={false}
        isError={false}
        rows={[
          {
            channelId: 'managed-sub2api-1',
            tokenCount: 500,
            requestCount: 2,
            latestAt: 1_700_000_000,
          },
          {
            channelId: 'external-1',
            provider: 'other',
            tokenCount: 500,
            requestCount: 3,
            latestAt: 1_700_000_100,
          },
        ]}
      />
    </I18nextProvider>
  )
  assert.match(html, /50\.0%/)
  assert.match(html, /Managed Sub2API/)
  assert.match(html, /500 \/ 1,000 tokens/)
  assert.match(html, /Sample requests/)
  assert.match(html, /Last 7 days/)
})
