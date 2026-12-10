import assert from 'node:assert/strict'
import { after, test } from 'node:test'

import { Window } from 'happy-dom'
import React from 'react'

const domWindow = new Window({ url: 'http://localhost/' })
Object.defineProperty(globalThis, 'React', { configurable: true, value: React })
for (const key of [
  'window',
  'document',
  'navigator',
  'HTMLElement',
  'Node',
  'Element',
  'Event',
  'MouseEvent',
  'MutationObserver',
  'ResizeObserver',
  'requestAnimationFrame',
  'cancelAnimationFrame',
  'getComputedStyle',
] as const) {
  Object.defineProperty(globalThis, key, {
    configurable: true,
    value: domWindow[key],
  })
}
Object.defineProperty(globalThis, 'IS_REACT_ACT_ENVIRONMENT', {
  configurable: true,
  value: true,
})
after(() => domWindow.close())

const { act } = await import('react')
const { createRoot } = await import('react-dom/client')
const { createInstance } = await import('i18next')
const { I18nextProvider } = await import('react-i18next')
const { QueryClient, QueryClientProvider } =
  await import('@tanstack/react-query')
const { ROLE } = await import('@/lib/roles')
const { useAuthStore } = await import('@/stores/auth-store')
const { ACULogProfile } = await import('../acu-log-profile')

const i18n = createInstance()
await i18n.init({ lng: 'en', resources: { en: { translation: {} } } })

const target = {
  id: 'blackai:gpt-sol:chat_completions',
  provider: 'blackai',
  channel: 'blackai',
  name: 'BlackAI Codex mix low',
  model: 'gpt-sol',
  protocol: 'chat_completions',
  cost: 0.007,
}

for (const scenario of [
  {
    name: 'shows the current supplier factor alongside billing and cash cost',
    factor: 0.0314,
    role: ROLE.SUPER_ADMIN,
    value: '0.031×',
  },
  {
    name: 'shows a dash when the official comparison is unavailable',
    factor: null,
    role: ROLE.SUPER_ADMIN,
    value: '—',
  },
  {
    name: 'keeps the supplier comparison in Root diagnostics',
    factor: 0.0314,
    role: ROLE.ADMIN,
    value: undefined,
  },
]) {
  test(`clicking an execution Profile ${scenario.name}`, async () => {
    const originalUser = useAuthStore.getState().auth.user
    const queryClient = new QueryClient()
    const host = document.createElement('div')
    document.body.append(host)
    const root = createRoot(host)
    useAuthStore.getState().auth.setUser({
      id: 1,
      username: 'fixture',
      role: scenario.role,
    })
    queryClient.setQueryData(
      ['acu-channel-monitor', '24h', 'balanced', 'standard', '48h', 'all'],
      {
        success: true,
        data: {
          profiles: [
            {
              executionProfileId: target.id,
              channel: target.channel,
              protocol: ['chat_completions'],
              state: 'healthy',
              supplierCostFactor: scenario.factor,
              effectivePriceMultiplier: 0.05,
            },
          ],
        },
      }
    )
    queryClient.setQueryData(
      ['acu-supplier-profiles', target.channel],
      [{ id: target.id, multiplier: 1.4, creditsPerCny: 6.66 }]
    )
    queryClient.setQueryData(['acu-supplier-balances'], { channels: [] })
    queryClient.setQueryData(['acu-supplier-user-charges', 7], [])
    queryClient.setQueryData(['acu-log-profile-cost', target.id, 7], {
      costCny: '0.007',
    })
    try {
      await act(async () =>
        root.render(
          <I18nextProvider i18n={i18n}>
            <QueryClientProvider client={queryClient}>
              <ACULogProfile target={target} />
            </QueryClientProvider>
          </I18nextProvider>
        )
      )
      await act(async () => host.querySelector('button')?.click())
      const dialog = document.querySelector('[role="dialog"]')
      assert.ok(dialog)
      const rows = new Map(
        [...dialog.querySelectorAll('dt')].map((label) => [
          label.textContent,
          label.nextElementSibling?.textContent,
        ])
      )
      assert.equal(
        rows.get('Current supplier cost vs. official API price'),
        scenario.value
      )
      if (scenario.value !== undefined) {
        assert.equal(rows.get('Supplier billing multiplier'), '×1.4')
        assert.equal(rows.get('USD credits per CNY'), '6.66')
        assert.equal(rows.get('Actual provider cash cost (CNY)'), '¥0.007')
      }
    } finally {
      await act(async () => root.unmount())
      queryClient.clear()
      host.remove()
      useAuthStore.getState().auth.setUser(originalUser)
    }
  })
}
