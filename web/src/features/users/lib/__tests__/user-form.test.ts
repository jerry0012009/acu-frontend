import assert from 'node:assert/strict'
import { test } from 'node:test'

import {
  transformFormDataToPayload,
  transformUserToFormDefaults,
  userFormSchema,
} from '../user-form'

test('round-trips a local creation date to Unix seconds without rounding', () => {
  const timestamp = new Date(2024, 1, 29, 13, 34, 56).getTime() / 1000
  const defaults = transformUserToFormDefaults({
    id: 9,
    username: 'synthetic-user',
    display_name: 'Synthetic User',
    role: 1,
    status: 1,
    group: 'default',
    quota: 0,
    used_quota: 0,
    request_count: 0,
    created_at: timestamp,
  })

  assert.equal(defaults.created_at, '2024-02-29T13:34:56')
  assert.equal(
    transformFormDataToPayload(userFormSchema.parse(defaults), 9).created_at,
    timestamp
  )
})

test('rejects an invalid calendar date instead of rolling it forward', () => {
  const result = userFormSchema.safeParse({
    username: 'synthetic-user',
    created_at: '2023-02-29T13:34',
  })

  assert.equal(result.success, false)
})

test('omits the creation date when cleared or creating a new user', () => {
  const form = { username: 'synthetic-user', created_at: '' }
  assert.equal(transformFormDataToPayload(form, 9).created_at, undefined)
  assert.equal(
    transformFormDataToPayload({ ...form, created_at: '2024-02-29T13:34' })
      .created_at,
    undefined
  )
})
