import assert from 'node:assert/strict'
import { describe, test } from 'node:test'

import { migrationUsersSchema, parseMigrationUserIds } from '../api'

describe('migration selections', () => {
  test('accepts unique positive user IDs with either comma convention', () => {
    assert.deepEqual(parseMigrationUserIds('14, 27，42'), [14, 27, 42])
  })

  test('rejects duplicate, reserved zero and out-of-range user IDs', () => {
    for (const selection of ['14,14', '', '0', '1e5', '2147483648']) {
      assert.deepEqual(parseMigrationUserIds(selection), [])
    }
  })

  test('rejects account files containing passwords or requested roles', () => {
    const header = {
      version: 1,
      source: '00000000000000000000000000000001',
      quota_per_unit: 500000,
    }
    const user = { id: 4, username: 'synthetic', quota: 25, enabled: true }
    assert.equal(
      migrationUsersSchema.safeParse({ ...header, users: [user] }).success,
      true
    )
    for (const extra of [{ password: 'fixture-only' }, { role: 100 }]) {
      assert.equal(
        migrationUsersSchema.safeParse({
          ...header,
          users: [{ ...user, ...extra }],
        }).success,
        false
      )
    }
  })
})
