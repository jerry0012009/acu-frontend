import assert from 'node:assert/strict'
import { test } from 'node:test'

import {
  supplierCostOwner,
  type SupplierPeriodCost,
} from '../acu-supplier-attribution'

const cost: SupplierPeriodCost = {
  channelId: '',
  kind: 'private',
  costCny: '0.1',
  incomplete: '0',
  walletId: 'legacy-wallet',
}

test('a provider-only historical cost is assigned without inventing a Profile', () => {
  assert.equal(supplierCostOwner(cost, new Map(), new Map()), 'legacy-wallet')
})

test('an explicit unbound channel is not reassigned to a guessed wallet', () => {
  assert.equal(
    supplierCostOwner(
      { ...cost, channelId: 'unbound' },
      new Map([['unbound', null]]),
      new Map()
    ),
    null
  )
})

test('a shared endpoint does not imply a supplier', () => {
  assert.equal(
    supplierCostOwner(
      { ...cost, endpoint: 'shared' },
      new Map(),
      new Map([['shared', new Set(['a', 'b'])]])
    ),
    undefined
  )
})
