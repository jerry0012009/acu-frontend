import assert from 'node:assert/strict'
import { test } from 'node:test'

import { paidCostTotals } from '../acu-retail-costs'

test('paid model and Judge are weighted by the same reference; probes are excluded', () => {
  const model = {
    modelId: 'test',
    calls: 2,
    revenueCny: '4',
    costCny: '2',
    comparableCostCny: '2',
    referenceCny: '10',
  }
  const actual = paidCostTotals([
    { ...model, kind: 'model' },
    {
      ...model,
      kind: 'judge',
      calls: 1,
      revenueCny: '1',
      costCny: '1',
      comparableCostCny: '1',
      referenceCny: '2',
    },
    {
      ...model,
      kind: 'probe',
      calls: 200,
      revenueCny: '0',
      costCny: '80',
      comparableCostCny: '0',
      referenceCny: '0',
    },
  ])
  assert.deepEqual(actual, {
    calls: 3,
    revenue: 5,
    cost: 3,
    matched: 3,
    reference: 12,
    multiplier: 0.25,
    suggested: 0.313,
  })
})

test('media with no matching official reference retains costs without suggesting a price', () => {
  const actual = paidCostTotals([
    {
      modelId: 'image',
      kind: 'image',
      calls: 1,
      revenueCny: '7',
      costCny: '5',
      comparableCostCny: '0',
      referenceCny: '0',
    },
  ])
  assert.equal(actual.cost, 5)
  assert.equal(actual.multiplier, null)
  assert.equal(actual.suggested, null)
})
