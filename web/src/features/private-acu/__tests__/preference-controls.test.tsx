import assert from 'node:assert/strict'
import { test } from 'node:test'

import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createInstance } from 'i18next'
import { renderToStaticMarkup } from 'react-dom/server'
import { I18nextProvider } from 'react-i18next'

import { useAuthStore } from '@/stores/auth-store'

import { PreferenceControls } from '../preference-controls'

test('saved records expose edit and pause controls without presenting revisions as content', async () => {
  const i18n = createInstance()
  await i18n.init({ lng: 'en', resources: { en: { translation: {} } } })
  const id = useAuthStore.getState().auth.user?.id
  const client = new QueryClient()
  client.setQueryData(
    ['private-acu', 'preference-controls', id],
    [
      {
        id: 'private-id',
        summary: 'Conclusions first',
        scope: 'Weekly reports',
        disabled: false,
        revision: 'private-revision',
      },
    ]
  )
  const html = renderToStaticMarkup(
    <QueryClientProvider client={client}>
      <I18nextProvider i18n={i18n}>
        <PreferenceControls />
      </I18nextProvider>
    </QueryClientProvider>
  )
  assert.match(html, /Conclusions first/)
  assert.match(html, /Edit preference/)
  assert.match(html, /Pause preference/)
  assert.doesNotMatch(html, /private-revision/)
  client.clear()
})
