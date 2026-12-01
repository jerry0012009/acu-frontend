import assert from 'node:assert/strict'
import { test } from 'node:test'

import { buildProbeBars, mergeProbeBars } from '../acu-probe-bar-model'

const endAt = Date.UTC(2026, 11, 1, 10)
const snapshot = {
  endAt,
  observedAt: endAt + 1_000,
  byProtocol: {
    messages: { alpha: `${'0'.repeat(81)}102`, beta: `${'0'.repeat(82)}20` },
    responses: { alpha: `${'0'.repeat(83)}1` },
  },
}

test('overview combines native probe protocols for the same Profile without leaking results to other Profiles', () => {
  const bars = buildProbeBars(snapshot, '24h')
  assert.deepEqual(
    bars
      .get('alpha')
      ?.map((cell) => cell.result)
      .slice(-3),
    [1, 0, 3]
  )
  assert.deepEqual(
    bars
      .get('beta')
      ?.map((cell) => cell.result)
      .slice(-3),
    [0, 2, 0]
  )
  assert.deepEqual(
    mergeProbeBars(['alpha', 'beta', 'missing'], bars)
      ?.slice(-3)
      .map((cell) => cell.result),
    [1, 2, 3]
  )
  assert.ok(bars.get('')?.every((cell) => cell.result === 0))
})

test('48 hours and seven days are aligned locally without labeling the missing future cells as failures', () => {
  assert.equal(buildProbeBars(snapshot, '48h').get('alpha')?.length, 24)
  const week = buildProbeBars(snapshot, '7d').get('alpha')
  assert.equal(week?.length, 28)
  assert.deepEqual(week?.at(-1), { at: Date.UTC(2026, 11, 1, 6), result: 3 })
})

test('explicit protocol selection excludes evidence collected over other protocols', () => {
  const bars = buildProbeBars(snapshot, '48h', 'responses')
  assert.equal(bars.get('alpha')?.at(-1)?.result, 1)
  assert.equal(bars.has('beta'), false)
  assert.equal(mergeProbeBars(['beta'], bars)?.at(-2)?.result, 0)
})
