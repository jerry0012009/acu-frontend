import assert from 'node:assert/strict'
import { test } from 'node:test'

import {
  previewChannelOfficialCost,
  type SupplierProfile,
} from '../../lib/acu-supplier-profiles'

const profile: SupplierProfile = {
  id: 'test-profile',
  model: 'test-model',
  upstreamModel: 'test-model',
  protocols: ['messages'],
  health: 'eligible',
  cooldownUntil: null,
  lastError: null,
  recentSuccessRate: null,
  weight: 100,
  costStatus: 'estimated',
  revision: 'test',
  multiplier: 0.5,
  creditsPerCny: 1,
  inheritedMultiplier: 0.5,
  baseMultiplier: 0.25,
  inheritedCreditsPerCny: 1,
  multiplierOverride: null,
  creditsOverride: null,
  officialMultiplier: 0.125,
  multiplierPerCashRate: 0.25,
}

test('applies draft channel rates relative to the official reference', () => {
  assert.equal(previewChannelOfficialCost(profile, '0.5', '2'), 0.0625)
})

test('preserves each independent Profile override', () => {
  assert.equal(
    previewChannelOfficialCost(
      { ...profile, multiplierOverride: 1 },
      '0.5',
      '2'
    ),
    0.125
  )
  assert.equal(
    previewChannelOfficialCost({ ...profile, creditsOverride: 4 }, '0.5', '2'),
    0.03125
  )
})

test('restores the base multiplier when the channel override is cleared', () => {
  assert.equal(previewChannelOfficialCost(profile, null, '2'), 0.03125)
})

test('does not show a ratio for invalid drafts or missing references', () => {
  assert.equal(previewChannelOfficialCost(profile, '0.5', '0'), null)
  assert.equal(
    previewChannelOfficialCost(
      { ...profile, multiplierPerCashRate: null },
      '0.5',
      '2'
    ),
    null
  )
})
