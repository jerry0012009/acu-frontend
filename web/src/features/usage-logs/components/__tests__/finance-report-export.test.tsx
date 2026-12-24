import assert from 'node:assert/strict'
import { after, test } from 'node:test'

import { Window } from 'happy-dom'

const browser = new Window()
for (const key of [
  'window',
  'document',
  'navigator',
  'Event',
  'HTMLElement',
  'Element',
  'Node',
  'ShadowRoot',
  'MouseEvent',
  'FormData',
  'MutationObserver',
] as const) {
  Object.defineProperty(globalThis, key, {
    configurable: true,
    value: browser[key],
  })
}
Object.assign(globalThis, {
  requestAnimationFrame: browser.requestAnimationFrame.bind(browser),
  cancelAnimationFrame: browser.cancelAnimationFrame.bind(browser),
  getComputedStyle: browser.getComputedStyle.bind(browser),
})
const React = await import('react')
Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true })
const { act } = React
const { createRoot } = await import('react-dom/client')
const { defaultScheduler, notifyManager, QueryClient, QueryClientProvider } =
  await import('@tanstack/react-query')
const { createInstance } = await import('i18next')
const { I18nextProvider } = await import('react-i18next')
const { api } = await import('@/lib/api')
const { useAuthStore } = await import('@/stores/auth-store')
const { FinanceReportExport } = await import('../finance-report-export')

after(() => browser.close())

test('only Root can open the export and a new report defaults to all history', async () => {
  const i18n = createInstance()
  await i18n.init({ lng: 'en', resources: { en: { translation: {} } } })
  const queryClient = new QueryClient()
  const container = document.createElement('div')
  document.body.append(container)
  const root = createRoot(container)
  const originalUser = useAuthStore.getState().auth.user
  const originalAdapter = api.defaults.adapter
  let sent: unknown
  let respond!: () => void
  const responseGate = new Promise<void>((resolve) => {
    respond = resolve
  })
  api.defaults.adapter = async (request) => {
    if (request.method === 'post') {
      sent = JSON.parse(request.data)
      await responseGate
    }
    return {
      config: request,
      data: { data: { id: 'finance-test', status: 'generating' } },
      status: 200,
      statusText: 'OK',
      headers: {},
    }
  }
  // Flush React Query's observer notifications within act while the POST is pending.
  notifyManager.setScheduler(queueMicrotask)
  try {
    useAuthStore.getState().auth.setUser({ id: 1, username: 'admin', role: 10 })
    await act(async () => {
      root.render(
        <QueryClientProvider client={queryClient}>
          <I18nextProvider i18n={i18n}>
            <FinanceReportExport />
          </I18nextProvider>
        </QueryClientProvider>
      )
    })
    assert.equal(container.querySelector('button'), null)
    await act(async () => {
      useAuthStore
        .getState()
        .auth.setUser({ id: 2, username: 'root', role: 100 })
    })
    const trigger = container.querySelector('button')
    assert.ok(trigger)
    await act(async () => trigger.click())
    const dialog = document.querySelector('[role="dialog"]')
    assert.ok(dialog)
    const form = dialog.querySelector('form')
    assert.ok(form)
    await act(async () => {
      form.dispatchEvent(
        new Event('submit', { bubbles: true, cancelable: true })
      )
    })
    assert.deepEqual(sent, { scope: 'all', start: '', end: '' })
    assert.ok(dialog.querySelector('[role="status"]'))
    assert.equal(
      dialog.querySelector<HTMLButtonElement>('button[type="submit"]')
        ?.disabled,
      true
    )
  } finally {
    await act(async () => {
      root.unmount()
      respond()
    })
    queryClient.clear()
    notifyManager.setScheduler(defaultScheduler)
    api.defaults.adapter = originalAdapter
    useAuthStore.getState().auth.setUser(originalUser)
    container.remove()
  }
})
