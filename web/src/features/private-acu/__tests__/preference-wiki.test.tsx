import assert from 'node:assert/strict'
import { after, test } from 'node:test'

import { AxiosError } from 'axios'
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

test('root can correct an exact username miss and open the same memory by ID', async () => {
  const i18n = createInstance()
  await i18n.init({ lng: 'en', resources: { en: { translation: {} } } })
  const client = new QueryClient()
  const container = document.createElement('div')
  document.body.append(container)
  const root = createRoot(container)
  const auth = useAuthStore.getState().auth
  const originalAdapter = api.defaults.adapter
  const lookups: object[] = []
  const first = { id: 12, username: 'Fixture-Lab' }
  const second = { id: 34, username: 'second' }
  api.defaults.adapter = async (request) => {
    assert.equal(request.url, '/api/acu/private/admin/memory')
    assert.equal(request.params.entry, undefined)
    const { username, user_id } = request.params
    lookups.push(username ? { username } : { user_id })
    const user = [first, second].find(
      (account) =>
        account.username === username || String(account.id) === user_id
    )
    if (!user) {
      const failures = {
        'reader-miss': { status: 404, data: '' },
        unavailable: { status: 503, data: '' },
        forbidden: {
          status: 403,
          data: { message: 'Internal fixture detail' },
        },
      }
      const failure = failures[username as keyof typeof failures] ?? {
        status: 404,
        data: { success: false, code: 'ACU_MEM_ACCOUNT_NOT_FOUND' },
      }
      throw new AxiosError<
        string | { success?: boolean; code?: string; message?: string }
      >('Internal fixture detail', undefined, request, undefined, {
        config: request,
        headers: {},
        statusText: '',
        ...failure,
      })
    }
    return {
      config: request,
      headers: {},
      status: 200,
      statusText: 'OK',
      data: {
        success: true,
        data: {
          user,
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
                text: `${user.username} record`,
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
    await changeText('Fixture_Lab')
    await submit()
    assert.match(
      container.querySelector('[role="alert"]')?.textContent ?? '',
      /No account matches that exact username.*search by user ID/
    )
    assert.doesNotMatch(container.textContent ?? '', /Fixture-Lab/)

    await changeText('Fixture-Lab')
    await submit()
    assert.match(container.textContent ?? '', /Fixture-Lab \(#12\)/)
    assert.match(
      container.querySelector('article')?.textContent ?? '',
      /Fixture-Lab record/
    )
    for (const [username, expected] of [
      ['reader-miss', /Could not load this memory view/],
      ['unavailable', /Memory lookup is temporarily unavailable/],
      ['forbidden', /Root access is required/],
    ] as const) {
      await changeText(username)
      await submit()
      assert.match(
        container.querySelector('[role="alert"]')?.textContent ?? '',
        expected
      )
      assert.doesNotMatch(
        container.textContent ?? '',
        /No account matches|Internal fixture detail|Fixture-Lab record/
      )
    }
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
    await changeText('99')
    await submit()
    assert.match(
      container.querySelector('[role="alert"]')?.textContent ?? '',
      /No account matches that user ID/
    )
    await changeText('12')
    await submit()
    assert.match(container.textContent ?? '', /Fixture-Lab \(#12\)/)
    assert.match(
      container.querySelector('article')?.textContent ?? '',
      /Fixture-Lab record/
    )
    await changeText('34')
    await submit()
    assert.match(container.textContent ?? '', /second \(#34\)/)
    assert.match(
      container.querySelector('article')?.textContent ?? '',
      /second record/
    )
    assert.doesNotMatch(container.textContent ?? '', /Fixture-Lab record/)
    assert.deepEqual(lookups, [
      { username: 'Fixture_Lab' },
      { username: 'Fixture-Lab' },
      { username: 'reader-miss' },
      { username: 'unavailable' },
      { username: 'forbidden' },
      { user_id: '99' },
      { user_id: '12' },
      { user_id: '34' },
    ])
  } finally {
    await act(async () => root.unmount())
    client.clear()
    api.defaults.adapter = originalAdapter
    auth.reset()
    container.remove()
  }
})

after(() => browser.close())
