import assert from 'node:assert/strict'
import { after, test } from 'node:test'

import { Window } from 'happy-dom'

const browser = new Window()
for (const key of [
  'window',
  'document',
  'navigator',
  'HTMLElement',
  'Node',
  'Element',
  'Event',
  'MutationObserver',
  'getComputedStyle',
] as const) {
  Object.defineProperty(globalThis, key, {
    configurable: true,
    value: browser[key],
  })
}
const react = await import('react')
const { act } = react
Object.assign(globalThis, {
  React: react.default,
  IS_REACT_ACT_ENVIRONMENT: true,
})
const { createRoot } = await import('react-dom/client')
const { QueryClient, QueryClientProvider } =
  await import('@tanstack/react-query')
const { createInstance } = await import('i18next')
const { I18nextProvider } = await import('react-i18next')
const { api } = await import('@/lib/api')
const { useAuthStore } = await import('@/stores/auth-store')
const { PreferenceWikiSwitch } = await import('../preference-wiki')
const { AdminMemoryBrowser } = await import('../admin-memory-browser')

test('the default view reads no Wiki and the new view opens real cross-section links and empty sections', async () => {
  const i18n = createInstance()
  await i18n.init({ lng: 'en', resources: { en: { translation: {} } } })
  const client = new QueryClient()
  const container = document.createElement('div')
  document.body.append(container)
  const root = createRoot(container)
  const auth = useAuthStore.getState().auth
  auth.setUser({ id: 1, username: 'fixture', role: 1 })
  const originalAdapter = api.defaults.adapter
  let reads = 0
  api.defaults.adapter = async (request) => {
    reads++
    assert.equal(request.method, 'get')
    assert.equal(request.url, '/api/user/self/acu-preference-wiki')
    const item = {
      id: '1',
      title: 'Use a reproducible build',
      text: 'Record versions',
      tags: [],
      related: [{ kind: 'episodic', id: '2' }],
    }
    const outcome = {
      id: '2',
      title: 'Build recovery',
      observation: 'Build stopped',
      reward: 'Build passed',
      tags: [],
      related: [],
    }
    const entries = { semantic: [item], episodic: [outcome], procedural: [] }
    const items = entries[request.params.kind as keyof typeof entries]
    return {
      config: request,
      headers: {},
      status: 200,
      statusText: 'OK',
      data: {
        success: true,
        data: {
          version: 1,
          available: true,
          project: 'app',
          projects: ['app'],
          counts: { semantic: 1, procedural: 0, episodic: 1 },
          items,
          limit: 10,
          total: items.length,
        },
      },
    }
  }
  async function click(label: string) {
    const control = [...container.querySelectorAll('button')].find((button) =>
      button.textContent?.startsWith(label)
    )
    assert.ok(control, label)
    await act(async () => control.click())
    await act(async () => {
      await browser.happyDOM.waitUntilComplete()
    })
  }
  try {
    await act(async () =>
      root.render(
        <I18nextProvider i18n={i18n}>
          <QueryClientProvider client={client}>
            <PreferenceWikiSwitch>
              <p>Existing preferences</p>
            </PreferenceWikiSwitch>
          </QueryClientProvider>
        </I18nextProvider>
      )
    )
    assert.match(container.textContent ?? '', /Existing preferences/)
    assert.equal(reads, 0)
    assert.equal(container.querySelectorAll('header button').length, 1)
    await click('Switch to the new view')
    assert.equal(
      container.querySelectorAll('nav[aria-label="Preference sections"] button')
        .length,
      3
    )
    assert.match(
      container.querySelector('article')?.textContent ?? '',
      /Record versions/
    )
    await click('Cases and process #2')
    assert.match(
      container.querySelector('article')?.textContent ?? '',
      /Build passed/
    )
    await click('Methods and workflows')
    assert.match(
      container.querySelector('article')?.textContent ?? '',
      /No methods or workflows in this project/
    )
    await click('Switch to the original view')
    assert.match(container.textContent ?? '', /Existing preferences/)
  } finally {
    await act(async () => root.unmount())
    client.clear()
    api.defaults.adapter = originalAdapter
    auth.reset()
    container.remove()
  }
})

test('root switches between exact username and ID without retaining the previous memory', async () => {
  const i18n = createInstance()
  await i18n.init({ lng: 'en', resources: { en: { translation: {} } } })
  const client = new QueryClient()
  const container = document.createElement('div')
  document.body.append(container)
  const root = createRoot(container)
  const auth = useAuthStore.getState().auth
  const originalAdapter = api.defaults.adapter
  const lookups: object[] = []
  api.defaults.adapter = async (request) => {
    assert.equal(request.url, '/api/acu/private/admin/memory')
    assert.equal(request.params.entry, undefined)
    const { username, user_id } = request.params
    lookups.push(username ? { username } : { user_id })
    const name = username ?? 'second'
    return {
      config: request,
      headers: {},
      status: 200,
      statusText: 'OK',
      data: {
        success: true,
        data: {
          user: { id: username ? 12 : 34, username: name },
          memory: {
            version: 1,
            available: true,
            project: 'router',
            projects: ['router'],
            counts: { semantic: 1, procedural: 0, episodic: 0 },
            items: [
              {
                id: '1',
                title: 'Memory',
                text: `${name} record`,
                tags: [],
                related: [],
              },
            ],
            limit: 20,
            total: 1,
          },
        },
      },
    }
  }
  const changeText = async (text: string) => {
    const field = container.querySelector('input')
    assert.ok(field)
    await act(async () => {
      const setter = Object.getOwnPropertyDescriptor(
        window.HTMLInputElement.prototype,
        'value'
      )?.set
      setter?.call(field, text)
      field.dispatchEvent(new Event('input', { bubbles: true }))
    })
  }
  const submit = async () => {
    await act(async () => container.querySelector('button')?.click())
    await act(async () => browser.happyDOM.waitUntilComplete())
  }
  try {
    auth.setUser({ id: 1, username: 'operator', role: 10 })
    await act(async () =>
      root.render(
        <I18nextProvider i18n={i18n}>
          <QueryClientProvider client={client}>
            <AdminMemoryBrowser />
          </QueryClientProvider>
        </I18nextProvider>
      )
    )
    assert.equal(container.querySelector('form'), null)
    assert.deepEqual(lookups, [])
    await act(async () =>
      auth.setUser({ id: 1, username: 'operator', role: 100 })
    )
    await changeText('first')
    await submit()
    assert.match(container.textContent ?? '', /first \(#12\)/)
    assert.match(
      container.querySelector('article')?.textContent ?? '',
      /first record/
    )
    await act(async () => {
      const mode = container.querySelector('select')
      assert.ok(mode)
      mode.value = 'id'
      mode.dispatchEvent(new Event('change', { bubbles: true }))
    })
    assert.equal(container.querySelector('article'), null)
    await changeText('0')
    await submit()
    assert.match(
      container.querySelector('[role="alert"]')?.textContent ?? '',
      /valid user ID/
    )
    await changeText('34')
    await submit()
    assert.match(container.textContent ?? '', /second \(#34\)/)
    assert.match(
      container.querySelector('article')?.textContent ?? '',
      /second record/
    )
    assert.deepEqual(lookups, [{ username: 'first' }, { user_id: '34' }])
  } finally {
    await act(async () => root.unmount())
    client.clear()
    api.defaults.adapter = originalAdapter
    auth.reset()
    container.remove()
  }
})

after(() => browser.close())
