import assert from 'node:assert/strict'
import { after, test } from 'node:test'

import { Window } from 'happy-dom'

const browser = new Window({ url: 'http://localhost/users?page=2&pageSize=2' })
browser.document.write('<!doctype html><html><body></body></html>')
for (const key of [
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
  'ResizeObserver',
  'requestAnimationFrame',
  'cancelAnimationFrame',
  'getComputedStyle',
] as const) {
  Object.defineProperty(globalThis, key, {
    configurable: true,
    value: browser[key],
  })
}
const React = await import('react')
Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true })
globalThis.scrollTo = browser.scrollTo.bind(browser)
const { act } = React
const { createRoot } = await import('react-dom/client')
const { QueryClient, QueryClientProvider } =
  await import('@tanstack/react-query')
const {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  RouterProvider,
} = await import('@tanstack/react-router')
const { createInstance } = await import('i18next')
const { I18nextProvider } = await import('react-i18next')
const { api } = await import('@/lib/api')
const { TooltipProvider } = await import('@/components/ui/tooltip')
const { Users } = await import('..')

after(() => browser.close())

test('users page 2 hides IDs until a row explicitly reveals its account ID', async () => {
  const users = [
    {
      id: 9571,
      username: 'fixture-river',
      created_at: 1_700_000_300,
      inviter_id: 9572,
    },
    { id: 9572, username: 'fixture-forest', created_at: 1_700_000_200 },
  ].map((user) => ({
    group: 'default',
    status: 1,
    role: 1,
    quota: 0,
    used_quota: 0,
    request_count: 0,
    ...user,
  }))
  const originalAdapter = api.defaults.adapter
  const requests: unknown[] = []
  api.defaults.adapter = async (config) => {
    if (config.url === '/api/user/') requests.push(config.params)
    const data = config.url === '/api/user/' ? { items: users, total: 4 } : []
    return {
      config,
      data: { success: true, data },
      status: 200,
      statusText: 'OK',
      headers: {},
    }
  }
  const rootRoute = createRootRoute()
  const authenticated = createRoute({
    getParentRoute: () => rootRoute,
    id: '_authenticated',
  })
  const usersRoute = createRoute({
    getParentRoute: () => authenticated,
    path: '/users/',
    component: Users,
  })
  const router = createRouter({
    routeTree: rootRoute.addChildren([authenticated.addChildren([usersRoute])]),
    history: createMemoryHistory({
      initialEntries: ['/users?page=2&pageSize=2'],
    }),
  })
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false, gcTime: 0 } },
  })
  const i18n = createInstance()
  await i18n.init({ lng: 'en', resources: { en: { translation: {} } } })
  const container = document.createElement('div')
  document.body.append(container)
  const root = createRoot(container)
  try {
    await router.load()
    await act(async () => {
      root.render(
        <QueryClientProvider client={queryClient}>
          <I18nextProvider i18n={i18n}>
            <TooltipProvider>
              <RouterProvider router={router} />
            </TooltipProvider>
          </I18nextProvider>
        </QueryClientProvider>
      )
    })
    await act(async () => {
      await browser.happyDOM.waitUntilComplete()
    })
    assert.deepEqual(requests, [
      { p: 2, page_size: 2, sort_by: 'created_at', sort_order: 'desc' },
    ])
    const riverRow = [...document.querySelectorAll('tbody tr')].find((row) =>
      row.textContent?.includes('fixture-river')
    )
    assert.ok(riverRow)
    assert.doesNotMatch(container.textContent ?? '', /9571|9572/)

    const menu = riverRow.querySelector<HTMLButtonElement>(
      'button[aria-label="Open menu"]'
    )
    assert.ok(menu)
    await act(async () => menu.click())
    assert.doesNotMatch(document.body.textContent ?? '', /9571|9572/)
    const viewId = [
      ...document.querySelectorAll<HTMLElement>('[role="menuitem"]'),
    ].find((item) => item.textContent?.trim() === 'View ID')
    assert.ok(viewId)
    await act(async () => viewId.click())
    const dialog = document.querySelector('[role="dialog"]')
    assert.ok(dialog)
    assert.match(dialog.textContent ?? '', /User ID.*fixture-river.*9571/)
    assert.doesNotMatch(dialog.textContent ?? '', /9572/)
    const close = dialog.querySelector<HTMLButtonElement>('button')
    assert.ok(close)
    await act(async () => close.click())
    assert.doesNotMatch(document.body.textContent ?? '', /9571|9572/)
  } finally {
    await act(async () => root.unmount())
    container.remove()
    queryClient.clear()
    api.defaults.adapter = originalAdapter
  }
})
