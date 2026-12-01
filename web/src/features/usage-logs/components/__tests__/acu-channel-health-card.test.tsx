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
const { ACUChannelHealthCard } = await import('../acu-channel-health-card')
const { groupACUChannels } = await import('../acu-channel-health-model')
const { buildProbeBars } = await import('../acu-probe-bar-model')

const i18n = createInstance()
await i18n
  .use(initReactI18next)
  .init({ lng: 'en', resources: { en: { translation: {} } } })
;(
  globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT?: boolean }
).IS_REACT_ACT_ENVIRONMENT = true
after(() => domWindow.close())

test('compact channel shows a failed probe and an unsampled Profile without opening details', async () => {
  const container = document.createElement('div')
  document.body.append(container)
  const root = createRoot(container)
  const channel = groupACUChannels(
    ['sampled', 'unsampled'].map(
      (id) =>
        ({
          executionProfileId: id,
          canonicalModel: id,
          channel: 'example',
          provider: 'example',
          protocol: ['responses'],
          state: 'healthy',
        }) as never
    ),
    []
  )[0]
  const endAt = Date.UTC(2026, 7, 5, 12)
  const probeBars = buildProbeBars(
    {
      endAt,
      observedAt: endAt,
      byProtocol: { responses: { sampled: `${'0'.repeat(83)}2` } },
    },
    'responses',
    '24h'
  )
  try {
    await act(async () =>
      root.render(
        <I18nextProvider i18n={i18n}>
          <ACUChannelHealthCard
            channel={channel}
            generatedAt=''
            monitorProtocol='responses'
            probeRange='24h'
            probeBars={probeBars}
          />
        </I18nextProvider>
      )
    )
    const selector = '[aria-label="Probe · 24h timeline"]'
    assert.match(
      container
        .querySelector(`${selector} span:last-child`)
        ?.getAttribute('title') ?? '',
      /Failed/
    )
    await act(async () => container.querySelector('button')?.click())
    const rows = [...container.querySelectorAll(`article ${selector}`)]
    assert.equal(rows.length, 2)
    assert.match(
      rows[0].lastElementChild?.getAttribute('title') ?? '',
      /Failed/
    )
    assert.match(
      rows[1].lastElementChild?.getAttribute('title') ?? '',
      /No samples/
    )
  } finally {
    await act(async () => root.unmount())
    container.remove()
  }
})

test('shows separate Production and Probe evidence and expands all Profile evidence', async () => {
  const container = document.createElement('div')
  document.body.append(container)
  const root = createRoot(container)
  const profileProbeBuckets = Array.from({ length: 60 }, (_, index) => ({
    bucket: new Date(Date.UTC(2026, 7, 5, 0, index)).toISOString(),
    fullPoolCount: index === 59 ? 1 : 0,
    targetedCount: index === 59 ? 1 : 0,
    historicalCount: 0,
    successCount: index === 59 ? 2 : 0,
    totalCount: index === 59 ? 2 : 0,
    latestProbe:
      index === 59
        ? ({
            status: 'success',
            http_status: 200,
            canonical_model_id: 'gpt-5.6-luna',
            actual_model: 'gpt-5.6-luna',
            usage_trusted: true,
          } as never)
        : undefined,
  }))
  await act(async () => {
    root.render(
      <I18nextProvider i18n={i18n}>
        <ACUChannelHealthCard
          showDiagnostics
          generatedAt='2026-08-05T12:00:00Z'
          channel={{
            channel: 'cx006',
            providers: ['lucen'],
            enabledProfileCount: 1,
            eligibleProfileCount: 1,
            modelCount: 1,
            state: 'healthy',
            requestCount: 12,
            successCount: 11,
            availability: 11 / 12,
            buckets: Array.from({ length: 60 }, (_, index) => ({
              bucket: new Date(Date.UTC(2026, 7, 5, 0, index)).toISOString(),
              request_count: index === 59 ? 12 : 0,
              success_count: index === 59 ? 11 : 0,
              error_count: index === 59 ? 1 : 0,
            })) as never,
            probeBuckets: Array.from({ length: 60 }, (_, index) => ({
              bucket: new Date(Date.UTC(2026, 7, 5, 0, index)).toISOString(),
              fullPoolCount: index === 59 ? 1 : 0,
              targetedCount: index === 59 ? 1 : 0,
              historicalCount: 0,
              successCount: index === 59 ? 2 : 0,
              totalCount: index === 59 ? 2 : 0,
              latestProbe:
                index === 59
                  ? ({
                      status: 'success',
                      http_status: 200,
                      canonical_model_id: 'gpt-5.6-luna',
                      actual_model: 'gpt-5.6-luna',
                      usage_trusted: true,
                    } as never)
                  : undefined,
            })),
            probeCount: 2,
            probedProfileCount: 1,
            latestFullPoolProbeAt: '2026-08-05T11:00:00Z',
            latestTargetedProbeAt: '2026-08-05T11:30:00Z',
            targetedProbeCount: 1,
            targetedProbeSuccessCount: 1,
            latestHealthEvent: {
              source: 'full_pool_probe',
              result: 'success',
              at: '2026-08-05T11:00:00Z',
            },
            primaryProfile: null,
            profiles: [
              {
                executionProfileId: 'cx006:gpt-5.6-luna:responses',
                canonicalModel: 'gpt-5.6-luna',
                provider: 'lucen',
                channel: 'cx006',
                protocol: ['responses'],
                state: 'healthy',
                routingEligible: true,
                routingEligibility: 'eligible',
                enabled: true,
                profileUtility: 0.812,
                profileRank: 1,
                profileCandidateCount: 3,
                multiplier: 0.03,
                successCount: 11,
                requestCount: 12,
                judgeSuccessCount: 4,
                judgeAttemptCount: 5,
                fullPoolProbeSuccessCount: 2,
                fullPoolProbeCount: 2,
                targetedProbeSuccessCount: 1,
                targetedProbeCount: 1,
                firstEventSampleCount: 9,
                costContribution: 0.3,
                speedContribution: 0.2,
                reliabilityContribution: 0.312,
                metricSource: 'first_event_p50',
                probeStatus: 'success',
                probeLatencyMs: 821,
                lastProbeAt: '2026-08-05T11:59:00Z',
                probeBuckets: profileProbeBuckets,
                latestProbe: {
                  status: 'success',
                  http_status: 200,
                  canonical_model_id: 'gpt-5.6-luna',
                  actual_model: 'gpt-5.6-luna',
                  usage_trusted: true,
                },
              } as never,
            ],
          }}
        />
      </I18nextProvider>
    )
  })
  assert.match(container.textContent ?? '', /11 \/ 12 successful attempts/)
  assert.match(container.textContent ?? '', /Targeted 1 \/ 1/)
  assert.equal(
    container.querySelectorAll('[aria-label="Production timeline"] span')
      .length,
    60
  )
  assert.equal(
    container.querySelectorAll('[aria-label="Probe timeline"] span').length,
    60
  )
  assert.match(
    container
      .querySelector('[aria-label="Probe timeline"] span:last-child')
      ?.getAttribute('title') ?? '',
    /Latest: success · HTTP 200 · gpt-5\.6-luna · usage verified/
  )
  const button = container.querySelector('button')
  assert.ok(button)
  await act(async () =>
    button.dispatchEvent(new MouseEvent('click', { bubbles: true }))
  )
  assert.equal(
    container.querySelectorAll('[aria-label="Probe · 48h timeline"] span')
      .length,
    60
  )
  const detailsButton = [...container.querySelectorAll('button')].find((item) =>
    item.textContent?.includes('Details')
  )
  assert.ok(detailsButton)
  await act(async () => detailsButton.click())
  assert.match(container.textContent ?? '', /0\.812/)
  assert.match(container.textContent ?? '', /0\.030x/)
  assert.match(container.textContent ?? '', /11\/12/)
  assert.match(container.textContent ?? '', /4\/5/)
  assert.match(container.textContent ?? '', /2\/2/)
  assert.match(container.textContent ?? '', /1\/1/)
  assert.match(container.textContent ?? '', /9 first-event/)
  assert.match(container.textContent ?? '', /first_event_p50/)
  assert.match(
    container.textContent ?? '',
    /success · HTTP 200 · gpt-5\.6-luna · usage verified/
  )
  assert.doesNotMatch(
    container.textContent ?? '',
    /success · 821 ms .*success · HTTP 200/
  )
  assert.equal(
    container.querySelectorAll('[aria-label="Probe · 48h timeline"] span')
      .length,
    60
  )
  assert.match(
    container
      .querySelector('[aria-label="Probe · 48h timeline"] span:last-child')
      ?.getAttribute('title') ?? '',
    /Latest: success · HTTP 200 · gpt-5\.6-luna · usage verified/
  )
  await act(async () => root.unmount())
  container.remove()
})

test('shows failed Probe coverage without presenting an empty Production success rate', async () => {
  const container = document.createElement('div')
  document.body.append(container)
  const root = createRoot(container)
  await act(async () => {
    root.render(
      <I18nextProvider i18n={i18n}>
        <ACUChannelHealthCard
          showDiagnostics
          generatedAt='2026-08-05T12:00:00Z'
          channel={{
            channel: 'cx008',
            providers: ['lucen'],
            profiles: [],
            enabledProfileCount: 1,
            eligibleProfileCount: 0,
            modelCount: 1,
            state: 'unavailable',
            primaryProfile: null,
            requestCount: 0,
            successCount: 0,
            availability: null,
            buckets: [],
            probeBuckets: [],
            probeCount: 1,
            probedProfileCount: 0,
            latestFullPoolProbeAt: '2026-08-05T11:00:00Z',
            latestTargetedProbeAt: null,
            targetedProbeCount: 0,
            targetedProbeSuccessCount: 0,
            latestHealthEvent: null,
          }}
        />
      </I18nextProvider>
    )
  })
  assert.match(container.textContent ?? '', /No production traffic/)
  assert.match(container.textContent ?? '', /0 \/ 1 Profiles passed/)
  assert.doesNotMatch(container.textContent ?? '', /Not actively verified/)
  assert.doesNotMatch(container.textContent ?? '', /0\.00%/)
  await act(async () => root.unmount())
  container.remove()
})

test('redacts credentials from Latest Probe text and timeline titles', async () => {
  const secret = 'probe-secret-key'
  const probe = {
    status: 'failed',
    http_status: 401,
    started_at: '2026-08-05T12:00:00Z',
    error_class: 'auth_failed',
    metadata_json: {
      errorMessage: `Authorization: Bearer ${secret}; x-api-key: ${secret}; Cookie: session=${secret}`,
    },
  } as never
  const container = document.createElement('div')
  document.body.append(container)
  const root = createRoot(container)
  await act(async () => {
    root.render(
      <I18nextProvider i18n={i18n}>
        <ACUChannelHealthCard
          showDiagnostics
          generatedAt='2026-08-05T12:00:00Z'
          channel={{
            channel: 'cx006',
            providers: ['lucen'],
            profiles: [
              {
                executionProfileId: 'cx006:gpt-5.6-luna:responses',
                canonicalModel: 'gpt-5.6-luna',
                provider: 'lucen',
                channel: 'cx006',
                protocol: ['responses'],
                state: 'healthy',
                routingEligible: true,
                enabled: true,
                profileUtility: null,
                latestProbe: probe,
              } as never,
            ],
            enabledProfileCount: 1,
            eligibleProfileCount: 1,
            modelCount: 1,
            state: 'healthy',
            primaryProfile: null,
            requestCount: 0,
            successCount: 0,
            availability: null,
            buckets: [],
            probeBuckets: [
              {
                bucket: '2026-08-05T12:00:00Z',
                fullPoolCount: 0,
                targetedCount: 1,
                historicalCount: 0,
                successCount: 0,
                totalCount: 1,
                latestProbe: probe,
              },
            ],
            probeCount: 1,
            probedProfileCount: 0,
            latestFullPoolProbeAt: null,
            latestTargetedProbeAt: '2026-08-05T12:00:00Z',
            targetedProbeCount: 1,
            targetedProbeSuccessCount: 0,
            latestHealthEvent: null,
          }}
        />
      </I18nextProvider>
    )
  })

  const title =
    container
      .querySelector('[aria-label="Probe timeline"] span')
      ?.getAttribute('title') ?? ''
  assert.doesNotMatch(title, new RegExp(secret))
  assert.match(title, /redacted/)
  assert.doesNotMatch(container.textContent ?? '', new RegExp(secret))

  const button = container.querySelector('button')
  assert.ok(button)
  await act(async () =>
    button.dispatchEvent(new MouseEvent('click', { bubbles: true }))
  )
  const detailsButton = [...container.querySelectorAll('button')].find((item) =>
    item.textContent?.includes('Details')
  )
  assert.ok(detailsButton)
  await act(async () => detailsButton.click())
  assert.doesNotMatch(container.textContent ?? '', new RegExp(secret))
  assert.match(container.textContent ?? '', /redacted/)

  await act(async () => root.unmount())
  container.remove()
})

test('renders administrator global routing details and keeps globally disabled Profiles probeable', async () => {
  const container = document.createElement('div')
  document.body.append(container)
  const root = createRoot(container)
  const routingChanges: Array<{ id: string; enabled: boolean }> = []
  const probes: Array<{ id: string; protocol: string }> = []
  const originalConfirm = window.confirm
  let confirmMessage = ''
  window.confirm = (message) => {
    confirmMessage = message ?? ''
    return true
  }
  await act(async () => {
    root.render(
      <I18nextProvider i18n={i18n}>
        <ACUChannelHealthCard
          showDiagnostics
          generatedAt='2026-08-05T12:00:00Z'
          channel={{
            channel: 'cx006',
            providers: ['lucen'],
            profiles: [
              {
                executionProfileId: 'cx006:gpt-5.6-luna:responses',
                canonicalModel: 'gpt-5.6-luna',
                provider: 'lucen',
                channel: 'cx006',
                protocol: ['responses', 'chat_completions'],
                state: 'healthy',
                effectivePriceMultiplier: 0.045,
                publicNote: 'Preferred line',
                routingEligible: true,
                enabled: true,
                administratorAllowed: true,
                autoRouteEnabled: true,
                profileUtility: null,
              } as never,
            ],
            enabledProfileCount: 1,
            eligibleProfileCount: 1,
            modelCount: 1,
            state: 'healthy',
            primaryProfile: null,
            requestCount: 0,
            successCount: 0,
            availability: null,
            buckets: [],
            probeBuckets: [],
            probeCount: 0,
            probedProfileCount: 0,
            latestFullPoolProbeAt: null,
            latestTargetedProbeAt: null,
            targetedProbeCount: 0,
            targetedProbeSuccessCount: 0,
            latestHealthEvent: null,
          }}
          globalProfileActions={{
            policy: {
              modelPolicy: 'all_routing_eligible',
              allowedModelIds: [],
            },
            isTogglePending: () => false,
            onToggleRouting: (profile, enabled) =>
              routingChanges.push({
                id: profile.executionProfileId,
                enabled,
              }),
            onSetWeight: async () => undefined,
          }}
          profileActions={{
            isProbePending: () => false,
            onProbe: (profile, protocol) =>
              probes.push({ id: profile.executionProfileId, protocol }),
          }}
        />
      </I18nextProvider>
    )
  })
  const channelToggle = container.querySelector('[aria-expanded]')
  assert.ok(channelToggle)
  await act(async () =>
    channelToggle.dispatchEvent(new MouseEvent('click', { bubbles: true }))
  )

  const enable = container.querySelector(
    '[role="switch"][aria-label="Global routing"]'
  )
  const profileActions = container.querySelector(
    '[role="group"][aria-label="Profile actions"]'
  )
  assert.ok(profileActions)
  assert.match(profileActions.textContent ?? '', /Diagnostics/)
  assert.match(profileActions.textContent ?? '', /Details/)
  const diagnostics = [...container.querySelectorAll('button')].find(
    (button) => button.textContent === 'Diagnostics'
  )
  assert.ok(diagnostics)
  await act(async () => diagnostics.click())
  const probe = [
    ...document.querySelectorAll<HTMLElement>('[role="menuitem"]'),
  ].find((item) => item.textContent === 'Probe test')
  assert.ok(enable)
  assert.ok(probe)
  assert.match(
    container.textContent ?? '',
    /ACU 线路 \d{4} · cx006:gpt-5\.6-luna:responses/
  )
  await act(async () =>
    enable.dispatchEvent(new MouseEvent('click', { bubbles: true }))
  )
  await act(async () =>
    probe.dispatchEvent(new MouseEvent('click', { bubbles: true }))
  )
  assert.deepEqual(routingChanges, [
    { id: 'cx006:gpt-5.6-luna:responses', enabled: true },
  ])
  assert.match(confirmMessage, /Line: cx006/)
  assert.match(confirmMessage, /0\.045×/)
  assert.match(confirmMessage, /Preferred line/)
  assert.match(
    confirmMessage,
    /Execution Profile ID: cx006:gpt-5\.6-luna:responses/
  )
  assert.deepEqual(probes, [
    { id: 'cx006:gpt-5.6-luna:responses', protocol: 'responses' },
  ])

  await act(async () => root.unmount())
  container.remove()
  window.confirm = originalConfirm
})

test('allows explicit-only Profile enablement independently of the Auto model allowlist', async () => {
  const container = document.createElement('div')
  document.body.append(container)
  const root = createRoot(container)
  await act(async () => {
    root.render(
      <I18nextProvider i18n={i18n}>
        <ACUChannelHealthCard
          showDiagnostics
          generatedAt='2026-08-05T12:00:00Z'
          channel={{
            channel: 'cx006',
            providers: ['lucen'],
            profiles: [
              {
                executionProfileId: 'cx006:gpt-5.6-sol:responses',
                canonicalModel: 'gpt-5.6-sol',
                provider: 'lucen',
                channel: 'cx006',
                protocol: ['responses'],
                state: 'healthy',
                routingEligible: true,
                enabled: true,
                administratorAllowed: true,
                autoRouteEnabled: true,
                profileUtility: null,
              } as never,
            ],
            enabledProfileCount: 1,
            eligibleProfileCount: 1,
            modelCount: 1,
            state: 'healthy',
            primaryProfile: null,
            requestCount: 0,
            successCount: 0,
            availability: null,
            buckets: [],
            probeBuckets: [],
            probeCount: 0,
            probedProfileCount: 0,
            latestFullPoolProbeAt: null,
            latestTargetedProbeAt: null,
            targetedProbeCount: 0,
            targetedProbeSuccessCount: 0,
            latestHealthEvent: null,
          }}
          globalProfileActions={{
            policy: {
              modelPolicy: 'custom_allowlist',
              allowedModelIds: ['gpt-5.6-luna'],
            },
            isTogglePending: () => false,
            onToggleRouting: () => undefined,
            onSetWeight: async () => undefined,
          }}
          profileActions={{
            isProbePending: () => true,
            onProbe: () => undefined,
          }}
        />
      </I18nextProvider>
    )
  })
  const channelToggle = container.querySelector('[aria-expanded]')
  assert.ok(channelToggle)
  await act(async () =>
    channelToggle.dispatchEvent(new MouseEvent('click', { bubbles: true }))
  )
  const enable = container.querySelector<HTMLButtonElement>(
    '[role="switch"][aria-label="Global routing"]'
  )
  const probe = [...container.querySelectorAll('button')].find(
    (button) => button.textContent === 'Checking...'
  ) as HTMLButtonElement | undefined
  assert.ok(enable)
  assert.ok(probe)
  assert.notEqual(enable.getAttribute('aria-disabled'), 'true')
  assert.equal(probe.disabled, true)
  await act(async () => root.unmount())
  container.remove()
})

test('does not render Profile controls without Root action props', async () => {
  const container = document.createElement('div')
  document.body.append(container)
  const root = createRoot(container)
  await act(async () => {
    root.render(
      <I18nextProvider i18n={i18n}>
        <ACUChannelHealthCard
          generatedAt='2026-08-05T12:00:00Z'
          channel={{
            channel: 'cx006',
            providers: ['lucen'],
            profiles: [],
            enabledProfileCount: 0,
            eligibleProfileCount: 0,
            modelCount: 0,
            state: 'disabled',
            primaryProfile: null,
            requestCount: 0,
            successCount: 0,
            availability: null,
            buckets: [],
            probeBuckets: [],
            probeCount: 0,
            probedProfileCount: 0,
            latestFullPoolProbeAt: null,
            latestTargetedProbeAt: null,
            targetedProbeCount: 0,
            targetedProbeSuccessCount: 0,
            latestHealthEvent: null,
          }}
        />
      </I18nextProvider>
    )
  })
  assert.doesNotMatch(container.textContent ?? '', /Probe test/)
  assert.doesNotMatch(container.textContent ?? '', /Enable routing/)
  assert.doesNotMatch(container.textContent ?? '', /Disable routing/)
  await act(async () => root.unmount())
  container.remove()
})
