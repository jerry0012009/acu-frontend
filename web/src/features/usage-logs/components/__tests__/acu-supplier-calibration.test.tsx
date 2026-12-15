import assert from 'node:assert/strict'
import { after, test } from 'node:test'

import { Window } from 'happy-dom'
import React from 'react'

const browser = new Window({ url: 'http://localhost/' })
for (const key of [
  'window',
  'document',
  'navigator',
  'HTMLElement',
  'HTMLInputElement',
  'SVGElement',
  'Node',
  'Element',
  'Event',
  'MouseEvent',
  'MutationObserver',
  'ResizeObserver',
  'requestAnimationFrame',
  'cancelAnimationFrame',
  'getComputedStyle',
  'ShadowRoot',
  'Document',
  'HTMLButtonElement',
  'NodeFilter',
  'FocusEvent',
] as const) {
  Object.defineProperty(globalThis, key, {
    configurable: true,
    value: browser[key],
  })
}
Object.defineProperties(globalThis, {
  React: { configurable: true, value: React },
  IS_REACT_ACT_ENVIRONMENT: { configurable: true, value: true },
  matchMedia: { configurable: true, value: browser.matchMedia.bind(browser) },
})
after(() => browser.close())
const { act } = React
const { createRoot } = await import('react-dom/client')
const { createInstance } = await import('i18next')
const { I18nextProvider } = await import('react-i18next')
const { QueryClient, QueryClientProvider, notifyManager } =
  await import('@tanstack/react-query')
const { api } = await import('@/lib/api')
const { ACUSupplierBalances } = await import('../acu-supplier-balances')

test('a lost calibration receipt keeps the original revision on retry and success does not wait for refresh', async () => {
  const i18n = createInstance()
  await i18n.init({ lng: 'en', resources: { en: { translation: {} } } })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, gcTime: Infinity } },
  })
  const wallet = {
    id: 'fixture',
    name: 'Fixture',
    website: 'https://example.invalid',
    balanceCny: '20',
    lowBalanceCny: '0',
    calibratedAt: '2026-12-10T16:19:27.480Z',
  }
  const initial = { wallets: [wallet], channels: [] }
  client.setQueryData(['acu-supplier-balances'], initial)
  client.setQueryData(['acu-supplier-user-charges', 7], [])
  client.setQueryData(['acu-supplier-period-costs', 7], [])
  const adapter = api.defaults.adapter
  const requests: unknown[] = []
  let releaseRefresh!: () => void
  const refresh = new Promise<void>((resolve) => {
    releaseRefresh = resolve
  })
  notifyManager.setScheduler(queueMicrotask)
  api.defaults.adapter = async (config) => {
    const response = { status: 200, statusText: 'OK', headers: {}, config }
    if (config.method === 'put') {
      requests.push(JSON.parse(config.data))
      if (requests.length === 1) throw new Error('connection lost')
      return { ...response, data: { success: true, data: { saved: true } } }
    }
    if (config.url?.endsWith('/supplier-balances')) {
      await refresh
      return {
        ...response,
        data: {
          success: true,
          data: {
            wallets: [{ ...wallet, balanceCny: '119.60' }],
            channels: [],
          },
        },
      }
    }
    return { ...response, data: { success: true, data: [] } }
  }
  const host = document.createElement('div')
  document.body.append(host)
  const root = createRoot(host)
  try {
    await act(async () =>
      root.render(
        <I18nextProvider i18n={i18n}>
          <QueryClientProvider client={client}>
            <ACUSupplierBalances />
          </QueryClientProvider>
        </I18nextProvider>
      )
    )
    const open = [...host.querySelectorAll('button')].find((b) =>
      b.textContent?.includes('Calibrate balance')
    )
    assert.ok(open)
    await act(async () => open.click())
    const input = document.querySelector<HTMLInputElement>(
      'input[id$="-balance"]'
    )
    assert.ok(input)
    await act(async () => {
      Object.getOwnPropertyDescriptor(
        HTMLInputElement.prototype,
        'value'
      )?.set?.call(input, '119.60')
      input.dispatchEvent(new Event('input', { bubbles: true }))
    })
    const save = input.form?.querySelector<HTMLButtonElement>(
      'button[type="submit"]'
    )
    assert.ok(save)
    await act(async () => save.click())
    assert.equal(requests.length, 1)
    assert.match(
      input.form?.querySelector('[role="alert"]')?.textContent ?? '',
      /result unknown/i
    )
    await act(async () =>
      client.setQueryData(['acu-supplier-balances'], {
        wallets: [{ ...wallet, calibratedAt: '2026-12-15T14:13:32.000Z' }],
        channels: [],
      })
    )
    await act(async () => save.click())
    assert.deepEqual(
      requests,
      [0, 1].map(() => ({
        action: 'calibrate',
        id: 'fixture',
        balanceCny: '119.60',
        note: '',
        expectedCalibratedAt: wallet.calibratedAt,
      }))
    )
    assert.equal(document.querySelector('input[id$="-balance"]'), null)
    await act(async () => releaseRefresh())
    assert.match(host.textContent ?? '', /119\.60/)
  } finally {
    releaseRefresh()
    await act(async () => root.unmount())
    host.remove()
    client.clear()
    api.defaults.adapter = adapter
    notifyManager.setScheduler((fn) => setTimeout(fn, 0))
  }
})
