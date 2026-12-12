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
] as const) {
  Object.defineProperty(globalThis, key, {
    configurable: true,
    value: browser[key],
  })
}
const React = await import('react')
Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true })
const { act } = React
const { createRoot } = await import('react-dom/client')
const { QueryClient, QueryClientProvider } =
  await import('@tanstack/react-query')
const { createInstance } = await import('i18next')
const { I18nextProvider } = await import('react-i18next')
const { api } = await import('@/lib/api')
const { useAuthStore } = await import('@/stores/auth-store')
const { UserLabelGroupCell } = await import('../components/user-label-groups')

after(() => browser.close())

test('changing the label dropdown assigns the selected group and can clear it', async () => {
  const i18n = createInstance()
  await i18n.init({ lng: 'en', resources: { en: { translation: {} } } })
  const queryClient = new QueryClient()
  const container = document.createElement('div')
  document.body.append(container)
  const root = createRoot(container)
  const originalAdapter = api.defaults.adapter
  const originalUser = useAuthStore.getState().auth.user
  const requests: unknown[] = []
  api.defaults.adapter = async (config) => {
    requests.push([config.method, config.url, JSON.parse(config.data)])
    return {
      config,
      data: { success: true },
      status: 200,
      statusText: 'OK',
      headers: {},
    }
  }
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'operator', role: 10 })
  const user = {
    id: 23,
    username: 'member',
    display_name: 'Member',
    role: 1,
    status: 1,
    group: 'default',
    quota: 0,
    used_quota: 0,
    request_count: 0,
  }
  const render = async (label: string) => {
    await act(async () => {
      root.render(
        <QueryClientProvider client={queryClient}>
          <I18nextProvider i18n={i18n}>
            <UserLabelGroupCell
              user={{ ...user, label_group: label }}
              groups={['Pilot', 'Beta']}
            />
          </I18nextProvider>
        </QueryClientProvider>
      )
    })
    const select = container.querySelector<HTMLSelectElement>(
      'select[aria-label="Label group: member"]'
    )
    assert.ok(select)
    return select
  }
  const choose = async (select: HTMLSelectElement, name: string) => {
    await act(async () => {
      select.value = name
      select.dispatchEvent(new Event('change', { bubbles: true }))
    })
  }
  try {
    await choose(await render('Pilot'), 'Beta')
    await choose(await render('Beta'), '')
    assert.deepEqual(requests, [
      ['put', '/api/user/23/label-group', { name: 'Beta' }],
      ['put', '/api/user/23/label-group', { name: '' }],
    ])
  } finally {
    await act(async () => root.unmount())
    queryClient.clear()
    container.remove()
    api.defaults.adapter = originalAdapter
    useAuthStore.getState().auth.setUser(originalUser)
  }
})
