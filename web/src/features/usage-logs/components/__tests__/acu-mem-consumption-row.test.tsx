import assert from 'node:assert/strict'
import { test } from 'node:test'

import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import {
  flexRender,
  getCoreRowModel,
  useReactTable,
} from '@tanstack/react-table'
import { createInstance } from 'i18next'
import React from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { I18nextProvider } from 'react-i18next'

import { formatLogQuota } from '@/lib/format'

import { usageLogSchema, type UsageLog } from '../../data/schema'
import type { LogOtherData } from '../../types'
import { useCommonLogsColumns } from '../columns/common-logs-columns'

Object.defineProperty(globalThis, 'React', { configurable: true, value: React })

function ConsumptionRow({ log }: { log: UsageLog }) {
  const table = useReactTable({
    data: [log],
    columns: useCommonLogsColumns(false),
    getCoreRowModel: getCoreRowModel(),
    initialState: {
      columnVisibility: Object.fromEntries(
        [
          'created_at',
          'channel',
          'token_name',
          'is_stream',
          'use_time',
          'request_id',
          'actions',
        ].map((id) => [id, false])
      ),
    },
  })
  const visible = new Set(['model_name', 'prompt_tokens', 'quota'])
  return (
    <table>
      <tbody>
        {table.getRowModel().rows.map((row) => (
          <tr key={row.id}>
            {row
              .getVisibleCells()
              .filter((cell) => visible.has(cell.column.id))
              .map((cell) => (
                <td key={cell.id}>
                  {flexRender(cell.column.columnDef.cell, cell.getContext())}
                </td>
              ))}
          </tr>
        ))}
      </tbody>
    </table>
  )
}

async function renderConsumption(
  other: Partial<LogOtherData>,
  modelName: string,
  quota: number,
  output = 0
) {
  const log = usageLogSchema.parse({
    id: 1,
    user_id: 10,
    created_at: 1,
    type: 2,
    content: 'acu-mem',
    model_name: modelName,
    prompt_tokens: 7,
    completion_tokens: output,
    quota,
    other: JSON.stringify(other),
  })
  const i18n = createInstance()
  await i18n.init({
    lng: 'en',
    resources: { en: { translation: { Unknown: 'Unknown' } } },
  })
  const router = createRouter({
    routeTree: createRootRoute({
      component: () => <ConsumptionRow log={log} />,
    }),
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })
  await router.load()
  return renderToStaticMarkup(
    <I18nextProvider i18n={i18n}>
      <RouterProvider router={router} />
    </I18nextProvider>
  )
}

test('regular consumption rows show acu-mem, actual model, usage and settled cost', async () => {
  const embedding = await renderConsumption(
    { source: 'acu-mem', actual_model: 'fixture-upstream' },
    'fixture-billed',
    7
  )
  const chat = await renderConsumption(
    { source: 'acu-mem', user_charge_cny: '0.031' },
    'fixture-chat',
    20,
    3
  )
  const partial = await renderConsumption(
    { source: 'acu-mem', billing_status: 'unknown' },
    'fixture-billed',
    7
  )
  const subscription = await renderConsumption(
    { source: 'acu-mem', billing_source: 'subscription' },
    'fixture-billed',
    7
  )
  const pending = await renderConsumption(
    { source: 'acu-mem', acu_pending_finalize: true },
    'fixture-chat',
    0
  )
  assert.match(embedding, /acu-mem · fixture-upstream/)
  assert.match(embedding, /fixture-billed/)
  assert.match(embedding, /7 \/ 0/)
  const embeddingAmount = formatLogQuota(7).replace(/^[^0-9+\-.,\s]+/, '')
  assert.ok(embedding.includes(`>${embeddingAmount}<`))
  assert.match(subscription, /Subscription/)
  assert.ok(subscription.includes(`>${embeddingAmount}<`))
  assert.match(chat, /acu-mem · fixture-chat/)
  assert.match(chat, /7 \/ 3/)
  assert.match(chat, /¥0\.03100000/)
  assert.match(partial, /Unknown/)
  assert.ok(!partial.includes(`>${embeddingAmount}<`))
  assert.match(pending, /Waiting for ACU finalize/)
})
