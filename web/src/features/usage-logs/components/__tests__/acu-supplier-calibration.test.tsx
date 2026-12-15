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

const wallet = {
  id: 'fixture',
  name: 'Fixture',
  website: 'https://example.invalid',
  balanceCny: '20',
  lowBalanceCny: '0',
  calibratedAt: '2026-12-10T16:19:27.480Z',
}
const updated = {
  ...wallet,
  balanceCny: '119.6000000001',
  calibratedAt: '2026-12-15T14:13:32.000Z',
}

async function calibrationFixture() {
  const i18n = createInstance()
  await i18n.init({ lng: 'en', resources: { en: { translation: {} } } })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, gcTime: Infinity } },
  })
  const initial = { wallets: [wallet], channels: [] }
  client.setQueryData(['acu-supplier-balances'], initial)
  client.setQueryData(['acu-supplier-user-charges', 7], [])
  client.setQueryData(['acu-supplier-period-costs', 7], [])
  const adapter = api.defaults.adapter
  notifyManager.setScheduler(queueMicrotask)
  const host = document.createElement('div')
  document.body.append(host)
  const root = createRoot(host)
  await act(async () =>
    root.render(
      <I18nextProvider i18n={i18n}>
        <QueryClientProvider client={client}>
          <ACUSupplierBalances />
        </QueryClientProvider>
      </I18nextProvider>
    )
  )
  return {
    client,
    host,
    async cleanup() {
      await act(async () => root.unmount())
      host.remove()
      client.clear()
      api.defaults.adapter = adapter
      notifyManager.setScheduler((fn) => setTimeout(fn, 0))
    },
  }
}

async function clickButton(label: string) {
  const button = [...document.querySelectorAll('button')].find(
    (b) => b.textContent?.trim() === label
  )
  assert.ok(button, label)
  await act(async () => button.click())
}

async function openCalibration(amount?: string) {
  await clickButton('Calibrate balance')
  const input = document.querySelector<HTMLInputElement>(
    'input[id$="-balance"]'
  )
  assert.ok(input)
  if (amount) {
    await act(async () => {
      Object.getOwnPropertyDescriptor(
        HTMLInputElement.prototype,
        'value'
      )?.set?.call(input, amount)
      input.dispatchEvent(new Event('input', { bubbles: true }))
    })
  }
  const save = input.form?.querySelector<HTMLButtonElement>(
    'button[type="submit"]'
  )
  assert.ok(save)
  return { input, save }
}

test('a lost calibration receipt keeps the original revision on retry and success does not wait for refresh', async () => {
  const { client, host, cleanup } = await calibrationFixture()
  const requests: unknown[] = []
  let releaseRefresh!: () => void
  const refresh = new Promise<void>((resolve) => {
    releaseRefresh = resolve
  })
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
  try {
    const { input, save } = await openCalibration('119.60')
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
    await cleanup()
  }
})

test('a first pre-read failure permits a retry but cannot clear an earlier lost receipt after reopening', async () => {
  const { cleanup } = await calibrationFixture()
  const requests: { expectedCalibratedAt: string; balanceCny: string }[] = []
  api.defaults.adapter = async (config) => {
    const response = { status: 200, statusText: 'OK', headers: {}, config }
    if (config.method === 'put') {
      requests.push(JSON.parse(config.data))
      const code = [
        'calibration_not_saved',
        'calibration_unknown',
        'calibration_not_saved',
        'calibration_changed',
      ][requests.length - 1]
      return { ...response, data: { success: false, code } }
    }
    return {
      ...response,
      data: { success: true, data: { wallets: [updated], channels: [] } },
    }
  }
  try {
    const { input, save } = await openCalibration(updated.balanceCny)
    const feedback = () =>
      input.form?.querySelector('[role="alert"]')?.textContent ?? ''
    await act(async () => save.click())
    assert.match(feedback(), /save failed, please retry/i)
    assert.equal(save.disabled, false)
    await act(async () => save.click())
    assert.match(feedback(), /result unknown/i)
    await act(async () => save.click())
    assert.match(feedback(), /result unknown/i)
    assert.doesNotMatch(feedback(), /save failed/i)
    await clickButton('Close')
    const reopened = await openCalibration()
    assert.equal(reopened.input.value, updated.balanceCny)
    assert.equal(reopened.input.readOnly, true)
    assert.match(reopened.input.form?.textContent ?? '', /result unknown/i)
    await act(async () => reopened.save.click())
    assert.equal(requests.length, 4)
    for (const request of requests) {
      assert.equal(request.expectedCalibratedAt, wallet.calibratedAt)
      assert.equal(request.balanceCny, updated.balanceCny)
    }
    assert.equal(reopened.save.disabled, true)
  } finally {
    await cleanup()
  }
})

for (const cache of ['empty', 'nonempty']) {
  test(`${cache} cached history cannot confirm an unknown write until fresh history is reviewed`, async () => {
    const { client, cleanup } = await calibrationFixture()
    const entry = {
      observedCny: updated.balanceCny,
      cursor: 'latest',
      recordedAt: updated.calibratedAt,
      periodUntil: updated.calibratedAt,
      note: 'confirmed',
    }
    client.setQueryData(
      ['acu-supplier-detail', wallet.id, 'calibrations', ''],
      cache === 'empty' ? [] : [{ ...entry, note: 'stale' }]
    )
    let rejectHistory!: () => void
    const delayed = new Promise<void>((resolve) => {
      rejectHistory = resolve
    })
    const revisions: string[] = []
    let reads = 0
    api.defaults.adapter = async (config) => {
      const response = { status: 200, statusText: 'OK', headers: {}, config }
      if (config.method === 'put') {
        revisions.push(JSON.parse(config.data).expectedCalibratedAt)
        if (revisions.length === 1) {
          return {
            ...response,
            data: { success: false, code: 'calibration_unknown' },
          }
        }
        return { ...response, data: { success: true, data: { saved: true } } }
      }
      if (config.url?.endsWith('/calibrations')) {
        if (++reads === 1) {
          await delayed
          throw new Error('unavailable')
        }
        return { ...response, data: { success: true, data: [entry] } }
      }
      return {
        ...response,
        data: { success: true, data: { wallets: [updated], channels: [] } },
      }
    }
    try {
      const { save } = await openCalibration(updated.balanceCny)
      await act(async () => save.click())
      await clickButton('Close')
      await clickButton('Calibration history')
      const dialog = () =>
        document.querySelector('[role="dialog"]')?.textContent ?? ''
      assert.match(dialog(), /Loading/)
      assert.doesNotMatch(dialog(), /No records|stale|I have reviewed/)
      await act(async () => rejectHistory())
      assert.match(dialog(), /could not confirm calibration history/i)
      assert.doesNotMatch(dialog(), /No records|stale|I have reviewed/)
      if (cache === 'empty') {
        await clickButton('Close')
        const reopened = await openCalibration()
        assert.equal(reopened.input.value, updated.balanceCny)
        await clickButton('Close')
        await clickButton('Calibration history')
      } else {
        await clickButton('Retry')
      }
      assert.match(dialog(), /confirmed/)
      await clickButton('I have reviewed the calibration history')
      const independent = await openCalibration(updated.balanceCny)
      await act(async () => independent.save.click())
      assert.deepEqual(revisions, [wallet.calibratedAt, updated.calibratedAt])
      assert.equal(document.querySelector('input[id$="-balance"]'), null)
    } finally {
      rejectHistory()
      await cleanup()
    }
  })
}
