import assert from 'node:assert/strict'
import { after, test } from 'node:test'

import { Window } from 'happy-dom'
import React from 'react'

const dom = new Window({ url: 'http://localhost/' })
Object.defineProperty(globalThis, 'React', { configurable: true, value: React })
for (const key of ['window', 'document', 'navigator'] as const) {
  Object.defineProperty(globalThis, key, {
    configurable: true,
    value: dom[key],
  })
}
Object.defineProperty(globalThis, 'IS_REACT_ACT_ENVIRONMENT', {
  configurable: true,
  value: true,
})

const { act } = await import('react')
const { createRoot } = await import('react-dom/client')
const { default: i18next } = await import('i18next')
const { toast } = await import('sonner')
const { api } = await import('@/lib/api')
const { useEmailVerification } = await import('../use-email-verification')

await i18next.init({
  lng: 'en',
  resources: {
    en: {
      translation: {
        'Please enter a new image verification code.': 'Try a fresh image.',
      },
    },
  },
})
after(() => dom.close())

test('a rejected registration challenge shows one localized error and a fresh challenge can be sent', async () => {
  const previousAdapter = api.defaults.adapter
  const email = 'register@example.com'
  const rejected = { captcha_id: 'rejected', captcha_answer: '01234' }
  const fresh = { captcha_id: 'fresh', captcha_answer: '56789' }
  let successfulRetry = false
  api.defaults.adapter = async (config) => {
    assert.equal(config.url, '/api/verification')
    assert.deepEqual(config.params, {
      email,
      ...(successfulRetry ? fresh : rejected),
    })
    return {
      config,
      status: 200,
      statusText: 'OK',
      headers: {},
      data: successfulRetry
        ? { success: true }
        : {
            success: false,
            code: 'CAPTCHA_REQUIRED',
            message: 'Please enter a new image verification code.',
          },
    }
  }

  const container = document.createElement('div')
  document.body.append(container)
  const root = createRoot(container)
  function SendCode({ captcha }: { captcha: typeof rejected }) {
    const { isActive, isSending, sendCode } = useEmailVerification({ captcha })
    return (
      <button
        type='button'
        disabled={isActive || isSending}
        onClick={() => void sendCode(email)}
      >
        Send code
      </button>
    )
  }

  try {
    await act(async () => root.render(<SendCode captcha={rejected} />))
    const button = container.querySelector('button')
    assert.ok(button)

    const before = toast.getHistory().length
    await act(async () => button.click())
    const errors = toast.getHistory().slice(before)
    assert.equal(errors.length, 1)
    assert.ok('title' in errors[0])
    assert.equal(errors[0].title, 'Try a fresh image.')
    assert.equal(button.disabled, false)

    successfulRetry = true
    await act(async () => root.render(<SendCode captcha={fresh} />))
    await act(async () => button.click())
    const success = toast.getHistory().slice(before + 1)
    assert.equal(success.length, 1)
    assert.ok('title' in success[0])
    assert.equal(success[0].title, 'Verification email sent')
    assert.equal(button.disabled, true)
  } finally {
    await act(async () => root.unmount())
    container.remove()
    api.defaults.adapter = previousAdapter
  }
})
