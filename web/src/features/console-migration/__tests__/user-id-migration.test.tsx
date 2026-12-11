import assert from 'node:assert/strict'
import { after, test } from 'node:test'

import { Window } from 'happy-dom'
import React from 'react'

const dom = new Window({ url: 'http://localhost/' })
Object.defineProperty(globalThis, 'React', { configurable: true, value: React })
for (const key of [
  'window',
  'document',
  'navigator',
  'HTMLElement',
  'HTMLInputElement',
  'Node',
  'Element',
  'Event',
  'MouseEvent',
  'MutationObserver',
] as const) {
  Object.defineProperty(globalThis, key, {
    configurable: true,
    value: dom[key],
  })
}
Object.defineProperty(globalThis, 'IS_REACT_ACT_ENVIRONMENT', {
  configurable: true,
  value: true,
})
Object.defineProperty(globalThis, 'requestAnimationFrame', {
  configurable: true,
  value: dom.requestAnimationFrame.bind(dom),
})
Object.defineProperty(globalThis, 'cancelAnimationFrame', {
  configurable: true,
  value: dom.cancelAnimationFrame.bind(dom),
})

const { act } = await import('react')
const { createRoot } = await import('react-dom/client')
const { createInstance } = await import('i18next')
const { I18nextProvider } = await import('react-i18next')
const { api } = await import('@/lib/api')
const { ROLE } = await import('@/lib/roles')
const { useAuthStore } = await import('@/stores/auth-store')
const { UserIDMigration } = await import('../UserIDMigration')
const i18n = createInstance()
await i18n.init({ lng: 'en', resources: {} })
after(() => dom.close())

test('Root can retry a failed advance, cancel a waiting ID change, and start a new attempt', async () => {
  const priorAdapter = api.defaults.adapter
  const node = document.createElement('div')
  document.body.append(node)
  const root = createRoot(node)
  const operationID = '00596bfd-15ef-4b50-aa0f-e9503a052529'
  const statuses = [
    { phase: 'idle', maintenance: false },
    {
      phase: 'blocked',
      maintenance: true,
      blockers: ['external_plugmem'],
      operation_id: operationID,
      can_abort: true,
    },
    { phase: 'eligible', maintenance: true, operation_id: operationID },
    null,
    {
      phase: 'draining',
      maintenance: true,
      can_abort: true,
      operation_id: operationID,
    },
    {
      phase: 'abort_pending',
      maintenance: true,
      can_abort: true,
      operation_id: operationID,
    },
    { phase: 'aborted', maintenance: true, operation_id: operationID },
    { phase: 'eligible', maintenance: true, operation_id: operationID },
    { phase: 'released', maintenance: true },
  ]
  const requests: unknown[] = []
  api.defaults.adapter = async (config) => {
    assert.equal(config.url, '/api/user/id-migration')
    requests.push(JSON.parse(config.data))
    const data = statuses.shift()
    return {
      config,
      status: 200,
      statusText: 'OK',
      headers: {},
      data: { success: data !== null, data },
    }
  }
  let completed = 0
  try {
    useAuthStore
      .getState()
      .auth.setUser({ id: 2, username: 'admin', role: ROLE.ADMIN })
    await act(async () => {
      root.render(
        <I18nextProvider i18n={i18n}>
          <UserIDMigration onComplete={() => completed++} />
        </I18nextProvider>
      )
    })
    assert.equal(node.querySelector('button'), null)
    await act(async () => {
      useAuthStore
        .getState()
        .auth.setUser({ id: 1, username: 'root', role: ROLE.SUPER_ADMIN })
    })
    await act(async () => {
      node.querySelector('button')?.click()
    })
    const dialog = document.querySelector('[role="dialog"]')
    assert.ok(dialog)
    const oldInput = dialog.querySelector<HTMLInputElement>(
      'input[id="console-move-old"]'
    )
    const newInput = dialog.querySelector<HTMLInputElement>(
      'input[id="console-move-new"]'
    )
    assert.ok(oldInput?.labels?.[0]?.textContent?.includes('Source user ID'))
    assert.ok(newInput?.labels?.[0]?.textContent?.includes('Target user ID'))
    const valueSetter = Object.getOwnPropertyDescriptor(
      HTMLInputElement.prototype,
      'value'
    )?.set
    const check = dialog.querySelector<HTMLButtonElement>(
      'button[type="submit"]'
    )
    assert.ok(check)
    await act(async () => {
      valueSetter?.call(oldInput, '21')
      oldInput?.dispatchEvent(new Event('input', { bubbles: true }))
      valueSetter?.call(newInput, '42')
      newInput?.dispatchEvent(new Event('input', { bubbles: true }))
    })
    await act(async () => {
      check.click()
    })
    assert.match(
      dialog.querySelector('[role="status"]')?.textContent ?? '',
      /PlugMem/
    )
    assert.equal(dialog.querySelector('button[value="execute"]'), null)
    assert.ok(dialog.querySelector('button[value="abort"]'))
    await act(async () => {
      check.click()
    })
    const execute = dialog.querySelector<HTMLButtonElement>(
      'button[value="execute"]'
    )
    assert.ok(execute)
    await act(async () => {
      execute.click()
    })
    assert.match(
      dialog.querySelector('[role="alert"]')?.textContent ?? '',
      /retry/
    )
    assert.equal(completed, 0)
    await act(async () => {
      execute.click()
    })
    const abort = dialog.querySelector<HTMLButtonElement>(
      'button[value="abort"]'
    )
    assert.ok(abort)
    await act(async () => {
      abort.click()
    })
    assert.match(
      dialog.querySelector('[role="status"]')?.textContent ?? '',
      /Cancellation is pending/
    )
    assert.equal(dialog.querySelector('button[value="execute"]'), null)
    await act(async () => {
      abort.click()
    })
    assert.match(
      dialog.querySelector('[role="status"]')?.textContent ?? '',
      /original ID is retained/
    )
    assert.equal(completed, 0)
    assert.equal(dialog.querySelector('button[value="abort"]'), null)
    await act(async () => {
      check.click()
    })
    await act(async () => {
      dialog
        .querySelector<HTMLButtonElement>('button[value="execute"]')
        ?.click()
    })
    assert.match(
      dialog.querySelector('[role="status"]')?.textContent ?? '',
      /User ID changed/
    )
    assert.equal(completed, 1)
    assert.deepEqual(
      requests.slice(1),
      [
        'check',
        'check',
        'execute',
        'execute',
        'abort',
        'abort',
        'check',
        'execute',
      ].map((action) => ({
        old_user_id: 21,
        new_user_id: 42,
        execute: action === 'execute',
        ...(action === 'execute' ? { operation_id: operationID } : {}),
        ...(action === 'abort' ? { abort_operation_id: operationID } : {}),
      }))
    )
    assert.deepEqual(requests[0], { find_active: true })
  } finally {
    await act(async () => root.unmount())
    node.remove()
    api.defaults.adapter = priorAdapter
    useAuthStore.getState().auth.reset()
  }
})
