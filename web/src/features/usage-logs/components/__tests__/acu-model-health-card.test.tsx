import assert from 'node:assert/strict'
import { after, test } from 'node:test'

import { Window } from 'happy-dom'
import React from 'react'

Object.defineProperty(globalThis, 'React', {
  configurable: true,
  value: React,
})
const domWindow = new Window({ url: 'http://localhost/' })
for (const key of [
  'window',
  'document',
  'navigator',
  'HTMLElement',
  'HTMLInputElement',
  'SVGElement',
  'Node',
  'Element',
  'Event',
  'MouseEvent',
  'CustomEvent',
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
Object.defineProperty(globalThis, 'matchMedia', {
  configurable: true,
  value: domWindow.matchMedia.bind(domWindow),
})

const { act } = await import('react')
const { createRoot } = await import('react-dom/client')
const { createInstance } = await import('i18next')
const { I18nextProvider, initReactI18next } = await import('react-i18next')
const { ACUModelHealthCard } = await import('../acu-model-health-card')
const { ACUMonitorProfile } = await import('../acu-monitor-profile')
const { ACUModelPriceRange } = await import('../acu-model-price-range')

const i18n = createInstance()
await i18n
  .use(initReactI18next)
  .init({ lng: 'en', resources: { en: { translation: {} } } })
;(
  globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT?: boolean }
).IS_REACT_ACT_ENVIRONMENT = true
after(() => domWindow.close())

test('expanded model shows each Profile probe bar without opening its details', async () => {
  const container = document.createElement('div')
  document.body.append(container)
  const root = createRoot(container)
  const at = Date.UTC(2026, 11, 1, 10)
  const profiles = ['pass', 'fail', 'empty'].map((id) => ({
    executionProfileId: id,
    canonicalModel: 'test-model',
    channel: id,
    provider: id,
    protocol: ['messages'],
    routingEnabled: true,
    state: 'healthy',
  })) as Parameters<typeof ACUMonitorProfile>[0]['profile'][]
  try {
    await act(async () => {
      root.render(
        <I18nextProvider i18n={i18n}>
          <ACUModelHealthCard
            probeRange='24h'
            monitorProtocol='messages'
            probeBars={
              new Map([
                ['', [{ at, result: 0 }]],
                ['pass', [{ at, result: 1 }]],
                ['fail', [{ at, result: 2 }]],
              ])
            }
            model={{
              modelId: 'test-model',
              profiles,
              buckets: [],
              probeBuckets: [],
              totalCount: 3,
              eligibleCount: 3,
              requestCount: 0,
              successCount: 0,
              availability: null,
            }}
          />
        </I18nextProvider>
      )
    })
    const timeline = '[aria-label="Probe · 24h timeline"]'
    const colors = () =>
      [...container.querySelectorAll(`${timeline} > span`)].map((cell) =>
        cell.getAttribute('title')?.split(' · ').at(-1)
      )
    assert.deepEqual(colors(), ['Success'])
    assert.ok(container.querySelector(`${timeline} > .bg-success`))
    await act(async () => container.querySelector('button')?.click())
    assert.deepEqual(colors(), ['Success', 'Success', 'Failed', 'No samples'])
    assert.equal(
      container.querySelectorAll('article button[aria-expanded="false"]')
        .length,
      3
    )
  } finally {
    await act(async () => root.unmount())
    container.remove()
  }
})

test('renders anonymous model lines and isolates user-facing supply evidence', async () => {
  const container = document.createElement('div')
  document.body.append(container)
  const root = createRoot(container)
  const buckets = Array.from({ length: 60 }, (_, index) => ({
    bucket: new Date(Date.UTC(2026, 7, 5, 0, index)).toISOString(),
    request_count: index === 59 ? 5 : 0,
    success_count: index === 59 ? 5 : 0,
    error_count: 0,
  }))
  const probeBuckets = Array.from({ length: 24 }, (_, index) => ({
    bucket: new Date(Date.UTC(2026, 7, 5, 0, index)).toISOString(),
    fullPoolCount: index === 23 ? 1 : 0,
    targetedCount: 0,
    historicalCount: 0,
    successCount: index === 23 ? 1 : 0,
    totalCount: index === 23 ? 3 : 0,
  }))
  await act(async () => {
    root.render(
      <I18nextProvider i18n={i18n}>
        <ACUModelHealthCard
          showDiagnostics={false}
          tokenProfileActions={{
            tokenName: 'primary',
            maskedKey: 'sk-fixture',
            scope: {
              tokenId: 7,
              custom: false,
              globalProfileIds: ['cx006:gpt-5.6-luna:responses'],
              configuredProfileIds: [],
              effectiveProfileIds: ['cx006:gpt-5.6-luna:responses'],
            },
            isPending: () => false,
            onToggle: () => undefined,
            onApply: async () => undefined,
          }}
          model={{
            modelId: 'gpt-5.6-luna',
            eligibleCount: 1,
            totalCount: 1,
            requestCount: 5,
            successCount: 5,
            availability: 1,
            buckets: buckets as never,
            probeBuckets,
            profiles: [
              {
                executionProfileId: 'cx006:gpt-5.6-luna:responses',
                canonicalModel: 'gpt-5.6-luna',
                provider: 'lucen',
                channel: 'cx006',
                protocol: ['responses'],
                publicNote: 'Preferred route for long coding tasks',
                multiplier: 0.85,
                effectivePriceMultiplier: 0.03,
                supplierCostFactor: 0.014,
                p50FirstModelEventLatencyMs: 1200,
                profileLatencyMs: 7800,
                metricSource: 'full_pool_probe_latency',
                requestCount: 5,
                successCount: 5,
                routingEligible: true,
                state: 'healthy',
                probeStatus: 'success',
                probeBuckets,
              } as never,
            ],
          }}
        />
      </I18nextProvider>
    )
  })
  const header = container.querySelector('button')
  assert.ok(header)
  await act(async () =>
    header.dispatchEvent(new MouseEvent('click', { bubbles: true }))
  )
  const text = container.textContent ?? ''
  assert.match(text, /gpt-5\.6-luna/)
  assert.match(text, /ACU 线路 \d{4}/)
  assert.match(text, /Relative to public reference\s*0\.030×/)
  assert.doesNotMatch(
    text,
    /0\.0140?×|Supplier cost factor|Not the user model multiplier|factor range|Routing score|¥/
  )
  assert.equal(container.querySelector('[aria-label="Minimum factor"]'), null)
  assert.ok(container.querySelector('[aria-label="Enable for this API key"]'))
  assert.match(text, /Response latency/)
  assert.match(text, /Preferred route for long coding tasks/)
  assert.match(text, /7\.8 s/)
  assert.ok(container.querySelector('[title="Probe-led latency score"]'))
  assert.doesNotMatch(text, /0\.85x/)
  assert.doesNotMatch(text, /P50 first event/)
  assert.doesNotMatch(text, /lucen/)
  assert.doesNotMatch(text, /cx006/)
  assert.doesNotMatch(text, /cx006:gpt-5\.6-luna:responses/)
  assert.equal(
    container.querySelectorAll('[aria-label="Production timeline"] span')
      .length,
    0
  )
  assert.doesNotMatch(text, /Production/)
  assert.equal(
    container.querySelectorAll('[aria-label="Probe · 48h timeline"] span')
      .length,
    48
  )
  const probeTimelines = container.querySelectorAll(
    '[aria-label="Probe · 48h timeline"]'
  )
  assert.equal(probeTimelines.length, 2)
  assert.match(
    probeTimelines[0]?.querySelectorAll('span').item(23)?.className ?? '',
    /bg-success/
  )
  assert.match(
    probeTimelines[1]?.querySelectorAll('span').item(23)?.className ?? '',
    /bg-warning/
  )
  await act(async () => root.unmount())
  container.remove()
})

test('price range rendered directly without admin permission exposes no cost controls', async () => {
  const container = document.createElement('div')
  document.body.append(container)
  const root = createRoot(container)
  try {
    await act(async () =>
      root.render(
        <I18nextProvider i18n={i18n}>
          <ACUModelPriceRange
            modelId='fixture'
            profiles={[]}
            scope={{ globalProfileIds: [], effectiveProfileIds: [] }}
            isAdmin={false}
            pending={false}
            targetLabel='This API key'
            onApply={async () => undefined}
          />
        </I18nextProvider>
      )
    )
    assert.equal(container.textContent, '')
    assert.equal(container.querySelector('form'), null)
  } finally {
    await act(async () => root.unmount())
    container.remove()
  }
})

test('shows production evidence for an admin model view', async () => {
  const container = document.createElement('div')
  document.body.append(container)
  const root = createRoot(container)
  await act(async () => {
    root.render(
      <I18nextProvider i18n={i18n}>
        <ACUModelHealthCard
          showDiagnostics
          model={{
            modelId: 'gpt-5.6-luna',
            eligibleCount: 0,
            totalCount: 0,
            requestCount: 0,
            successCount: 0,
            availability: null,
            buckets: [
              {
                bucket: '2026-08-19T00:00:00.000Z',
                request_count: 0,
                success_count: 0,
                error_count: 0,
              },
            ] as never,
            probeBuckets: [],
            profiles: [],
          }}
        />
      </I18nextProvider>
    )
  })
  const text = container.textContent ?? ''
  assert.equal(
    container.querySelectorAll('[aria-label="Production timeline"] span')
      .length,
    1
  )
  assert.match(text, /No production traffic/)
  await act(async () => root.unmount())
  container.remove()
})

test('previews line details before applying a multiplier range to the current key', async () => {
  const container = document.createElement('div')
  document.body.append(container)
  const root = createRoot(container)
  const applied: Array<Record<string, boolean>> = []
  await act(async () => {
    root.render(
      <I18nextProvider i18n={i18n}>
        <ACUModelHealthCard
          showDiagnostics
          tokenProfileActions={{
            tokenName: 'primary',
            maskedKey: 'sk-test',
            scope: {
              tokenId: 7,
              custom: true,
              globalProfileIds: ['line-low', 'line-high'],
              configuredProfileIds: [],
              effectiveProfileIds: ['line-low', 'line-high'],
            },
            isPending: () => false,
            onToggle: () => undefined,
            onApply: async (_modelId, states) => {
              applied.push(states)
            },
          }}
          model={{
            modelId: 'opus-5.5',
            eligibleCount: 2,
            totalCount: 2,
            requestCount: 0,
            successCount: 0,
            availability: null,
            buckets: [],
            probeBuckets: [],
            profiles: [
              {
                executionProfileId: 'line-low',
                canonicalModel: 'opus-5.5',
                provider: 'provider-a',
                channel: 'channel-101',
                protocol: ['responses'],
                publicNote: 'Lower cost',
                supplierCostFactor: 0.03,
              },
              {
                executionProfileId: 'line-high',
                canonicalModel: 'opus-5.5',
                provider: 'provider-b',
                channel: 'channel-202',
                protocol: ['responses'],
                publicNote: 'Fast response',
                supplierCostFactor: 0.2,
              },
            ] as never,
          }}
        />
      </I18nextProvider>
    )
  })
  const heading = container.querySelector('button[aria-expanded]')
  assert.ok(heading)
  await act(async () =>
    heading.dispatchEvent(new MouseEvent('click', { bubbles: true }))
  )
  const minimum = container.querySelector<HTMLInputElement>(
    '[aria-label="Minimum factor"]'
  )
  assert.ok(minimum)
  const maximum = container.querySelector<HTMLInputElement>(
    '[aria-label="Maximum factor"]'
  )
  assert.ok(maximum)
  assert.equal(minimum.value, '0.0300')
  assert.equal(maximum.value, '0.200')
  await act(async () => {
    Object.getOwnPropertyDescriptor(
      HTMLInputElement.prototype,
      'value'
    )?.set?.call(minimum, '0.1')
    minimum.dispatchEvent(new Event('input', { bubbles: true }))
    minimum.dispatchEvent(new Event('change', { bubbles: true }))
  })
  const openConfirmation = [...container.querySelectorAll('button')].find(
    (button) => button.textContent?.includes('Apply once')
  )
  assert.ok(openConfirmation)
  await act(async () => openConfirmation.click())
  assert.match(document.body.textContent ?? '', /channel-101/)
  assert.match(document.body.textContent ?? '', /0\.030×/)
  assert.match(document.body.textContent ?? '', /Lower cost/)
  assert.match(
    document.body.textContent ?? '',
    /Execution Profile ID: line-low/
  )
  const confirm = [
    ...(document
      .querySelector('[data-slot="dialog-content"]')
      ?.querySelectorAll('button') ?? []),
  ].find((button) => button.textContent?.includes('Apply once'))
  assert.ok(confirm)
  await act(async () => confirm.click())
  assert.deepEqual(applied, [{ 'line-low': false, 'line-high': true }])
  await act(async () => root.unmount())
  container.remove()
})

test('toggles only the selected API key profile from the profile row', async () => {
  const container = document.createElement('div')
  document.body.append(container)
  const root = createRoot(container)
  const toggles: Array<{ profileId: string; enabled: boolean }> = []
  const editedNotes: string[] = []
  Object.defineProperty(window, 'confirm', {
    configurable: true,
    value: () => true,
  })
  await act(async () => {
    root.render(
      <I18nextProvider i18n={i18n}>
        <ACUModelHealthCard
          showDiagnostics={false}
          tokenProfileActions={{
            tokenName: 'primary',
            maskedKey: 'sk-a**********1234',
            scope: {
              tokenId: 12,
              custom: false,
              globalProfileIds: [
                'cx006:gpt-5.6-luna:responses',
                'cx007:gpt-5.6-luna:responses',
              ],
              configuredProfileIds: [],
              effectiveProfileIds: [
                'cx006:gpt-5.6-luna:responses',
                'cx007:gpt-5.6-luna:responses',
              ],
            },
            isPending: () => false,
            onToggle: (profile, enabled) => {
              toggles.push({
                profileId: profile.executionProfileId,
                enabled,
              })
            },
          }}
          profileNoteActions={{
            isPending: () => false,
            onEdit: (profile) => {
              editedNotes.push(profile.executionProfileId)
            },
          }}
          model={{
            modelId: 'gpt-5.6-luna',
            eligibleCount: 1,
            totalCount: 1,
            requestCount: 0,
            successCount: 0,
            availability: null,
            buckets: [],
            probeBuckets: [],
            profiles: [
              {
                executionProfileId: 'cx006:gpt-5.6-luna:responses',
                canonicalModel: 'gpt-5.6-luna',
                provider: 'lucen',
                channel: 'cx006',
                protocol: ['responses'],
                publicNote: 'Low-latency route',
                routingEligible: true,
                state: 'healthy',
                probeBuckets: [],
              } as never,
            ],
          }}
        />
      </I18nextProvider>
    )
  })
  const header = container.querySelector('button')
  assert.ok(header)
  await act(async () =>
    header.dispatchEvent(new MouseEvent('click', { bubbles: true }))
  )
  const profileButton = container.querySelector(
    '[role="switch"][aria-label="Enable for this API key"]'
  )
  assert.ok(profileButton)
  assert.equal(profileButton.getAttribute('aria-checked'), 'true')
  assert.match(container.textContent ?? '', /This API key: Enabled/)
  await act(async () =>
    profileButton.dispatchEvent(new MouseEvent('click', { bubbles: true }))
  )
  assert.deepEqual(toggles, [
    {
      profileId: 'cx006:gpt-5.6-luna:responses',
      enabled: false,
    },
  ])
  const noteButton = [...container.querySelectorAll('button')].find(
    (button) => button.getAttribute('aria-label') === 'Edit public note'
  )
  assert.ok(noteButton)
  await act(async () =>
    noteButton.dispatchEvent(new MouseEvent('click', { bubbles: true }))
  )
  assert.equal(
    container
      .querySelector('input[aria-label="Public note visible to users"]')
      ?.getAttribute('value'),
    'Low-latency route'
  )
  await act(async () =>
    container
      .querySelector('form')
      ?.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
  )
  assert.deepEqual(editedNotes, ['cx006:gpt-5.6-luna:responses'])
  await act(async () => root.unmount())
  container.remove()
})

test('focused anonymous route opens directly and Veridrop only checks the selected profile', async () => {
  const { publicChannelAlias } =
    await import('@/features/acu/lib/public-channel-alias')
  const container = document.createElement('div')
  document.body.append(container)
  const root = createRoot(container)
  const calls: string[] = []
  const profile = {
    executionProfileId: 'fixture:responses',
    canonicalModel: 'gpt-6-luna',
    provider: 'fixture',
    channel: 'selected',
    protocol: ['responses'],
    state: 'healthy',
    routingEligible: true,
    probeBuckets: [],
  } as never
  const model = {
    modelId: 'gpt-6-luna',
    eligibleCount: 2,
    totalCount: 2,
    requestCount: 0,
    successCount: 0,
    availability: null,
    buckets: [],
    probeBuckets: [],
    profiles: [
      profile,
      {
        ...(profile as object),
        executionProfileId: 'other',
        channel: 'other',
      } as never,
    ],
  }
  const render = async (pending: boolean) =>
    act(async () => {
      root.render(
        <I18nextProvider i18n={i18n}>
          <ACUModelHealthCard
            showDiagnostics={false}
            model={model}
            focusedLine={publicChannelAlias('fixture', 'selected')}
            veridropActions={{
              isPending: () => pending,
              onCheck: (target, protocol) =>
                calls.push(`${target.executionProfileId}/${protocol}`),
            }}
          />
        </I18nextProvider>
      )
    })
  await render(false)
  const diagnostics = [...container.querySelectorAll('button')].find(
    (button) => button.textContent === 'Diagnostics'
  )
  assert.ok(diagnostics)
  await act(async () => diagnostics.click())
  const buttons = [
    ...document.querySelectorAll<HTMLElement>('[role="menuitem"]'),
  ].filter((item) => item.textContent === 'Veridrop')
  assert.equal(buttons.length, 1)
  await act(async () => buttons[0].click())
  assert.deepEqual(calls, ['fixture:responses/responses'])
  assert.doesNotMatch(
    container.textContent ?? '',
    /Enable routing|Disable routing|Probe test/
  )
  await render(true)
  const pending = [...container.querySelectorAll('button')].find(
    (button) => button.textContent === 'Checking...'
  )
  assert.ok(pending)
  assert.equal(pending.disabled, true)
  await act(async () => pending.click())
  assert.equal(calls.length, 1)
  await act(async () => root.unmount())
  container.remove()
})

test('failed public note save retains the draft and permits retry without closing the editor', async () => {
  const container = document.createElement('div')
  document.body.append(container)
  const root = createRoot(container)
  let fail = true
  const saved: string[] = []
  try {
    await act(async () =>
      root.render(
        <I18nextProvider i18n={i18n}>
          <ACUMonitorProfile
            profile={
              {
                executionProfileId: 'test',
                provider: 'fixture',
                channel: 'fixture',
                canonicalModel: 'model',
                protocol: ['responses'],
                routingEnabled: true,
                state: 'healthy',
                publicNote: 'Original',
              } as never
            }
            profileNoteActions={{
              isPending: () => false,
              onEdit: async (_, note) => {
                if (fail) throw new Error('Save rejected')
                saved.push(note)
              },
            }}
          />
        </I18nextProvider>
      )
    )
    const edit = container.querySelector<HTMLButtonElement>(
      '[aria-label="Edit public note"]'
    )
    assert.ok(edit)
    await act(async () => edit.click())
    const input = container.querySelector<HTMLInputElement>(
      '[aria-label="Public note visible to users"]'
    )
    assert.ok(input)
    await act(async () => {
      Object.getOwnPropertyDescriptor(
        HTMLInputElement.prototype,
        'value'
      )?.set?.call(input, 'New note')
      input.dispatchEvent(new Event('input', { bubbles: true }))
      input.dispatchEvent(new Event('change', { bubbles: true }))
    })
    await act(async () =>
      container
        .querySelector('form')
        ?.dispatchEvent(
          new Event('submit', { bubbles: true, cancelable: true })
        )
    )
    assert.equal(
      container.querySelector('[role="alert"]')?.textContent,
      'Save rejected'
    )
    assert.equal(input.value, 'New note')
    assert.equal(saved.length, 0)
    fail = false
    await act(async () =>
      container
        .querySelector('form')
        ?.dispatchEvent(
          new Event('submit', { bubbles: true, cancelable: true })
        )
    )
    assert.deepEqual(saved, ['New note'])
    assert.equal(container.querySelector('input'), null)
    assert.equal(
      container.querySelector('[role="status"]')?.textContent,
      'Saved'
    )
  } finally {
    await act(async () => root.unmount())
    container.remove()
  }
})

test('missing profile preference multiplier is displayed as unavailable rather than zero', async () => {
  const container = document.createElement('div')
  document.body.append(container)
  const root = createRoot(container)
  try {
    await act(async () =>
      root.render(
        <I18nextProvider i18n={i18n}>
          <ACUMonitorProfile
            showDiagnostics
            profile={
              {
                executionProfileId: 'test',
                provider: 'fixture',
                channel: 'fixture',
                canonicalModel: 'model',
                protocol: ['responses'],
                routingEnabled: true,
                state: 'healthy',
                profilePreferenceScore: null,
                profilePreferenceMultiplier: null,
              } as never
            }
          />
        </I18nextProvider>
      )
    )
    const details = [...container.querySelectorAll('button')].find((button) =>
      button.textContent?.includes('Details')
    )
    assert.ok(details)
    await act(async () => details.click())
    assert.match(container.textContent ?? '', /Profile Preference: n\/a · n\/a/)
    assert.doesNotMatch(container.textContent ?? '', /0\.000x/)
  } finally {
    await act(async () => root.unmount())
    container.remove()
  }
})
