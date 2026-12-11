import assert from 'node:assert/strict'
import { describe, test } from 'node:test'

import { api } from '@/lib/api'

import {
  importMigrationAccounts,
  migrationUsersSchema,
  parseMigrationHistoryRange,
  parseMigrationUserIds,
} from '../api'

describe('migration selections', () => {
  test('accepts unique positive user IDs with either comma convention', () => {
    assert.deepEqual(parseMigrationUserIds('14, 27，42'), [14, 27, 42])
  })

  test('clamps a future history export end to the current time', () => {
    const now = Date.parse('2026-12-11T12:00:00Z')

    assert.deepEqual(
      parseMigrationHistoryRange(
        '2026-12-10T00:00:00Z',
        '2026-12-13T00:00:00Z',
        now
      ),
      {
        start: Date.parse('2026-12-10T00:00:00Z') / 1000,
        end: Math.floor(now / 1000),
      }
    )
  })

  test('keeps a past history export end and rejects an empty effective range', () => {
    const now = Date.parse('2026-12-11T12:00:00Z')

    assert.deepEqual(
      parseMigrationHistoryRange(
        '2026-12-10T00:00:00Z',
        '2026-12-11T00:00:00Z',
        now
      ),
      {
        start: Date.parse('2026-12-10T00:00:00Z') / 1000,
        end: Date.parse('2026-12-11T00:00:00Z') / 1000,
      }
    )
    assert.equal(
      parseMigrationHistoryRange(
        '2026-12-11T12:00:00Z',
        '2026-12-13T00:00:00Z',
        now
      ),
      undefined
    )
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

  test('sends account file members unchanged for server validation', async () => {
    const priorAdapter = api.defaults.adapter
    const raw =
      '{"version":1,"source":"00000000000000000000000000000001","quota_per_unit":500000,"users":[{"id":4,"id":5,"quota":25,"quota":0,"enabled":false}]}'
    const target = {
      source_user_id: 5,
      target_user_id: 12,
      username: '',
      password: '',
      mode: 'merge',
      balance: 'add',
    }
    api.defaults.adapter = async (config) => {
      assert.equal(config.url, '/api/user/migration/import')
      assert.equal(
        config.data,
        `{"package":${raw},"targets":[{"source_user_id":5,"target_user_id":12,"username":"","password":"","mode":"merge","balance":"add"}]}`
      )
      return {
        config,
        status: 200,
        statusText: 'OK',
        headers: {},
        data: { success: false, code: 'migration_invalid' },
      }
    }
    try {
      await assert.rejects(importMigrationAccounts(raw, [target]), {
        message: 'migration_invalid',
      })
    } finally {
      api.defaults.adapter = priorAdapter
    }
  })
})
