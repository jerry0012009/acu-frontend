import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'

import {
  Field,
  FieldGroup,
  FieldLabel,
  FieldLegend,
  FieldSet,
} from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'

import type { MigrationUser } from './api'

export function UserMappingFields(props: { user: MigrationUser }) {
  const { t } = useTranslation()
  const prefix = useId()
  const [mode, setMode] = useState('create')
  const user = props.user
  return (
    <FieldSet className='rounded-lg border p-3'>
      <FieldLegend>
        #{user.id} {user.username} · {t('Quota')} {user.quota.toLocaleString()}
        {!user.enabled && ` · ${t('Disabled')}`}
      </FieldLegend>
      <FieldGroup className='grid gap-3 sm:grid-cols-2'>
        <Field>
          <FieldLabel htmlFor={`${prefix}-mode`}>
            {t('Account action')}
          </FieldLabel>
          <NativeSelect
            id={`${prefix}-mode`}
            name={`mode-${user.id}`}
            value={mode}
            onChange={(event) => setMode(event.target.value)}
          >
            <NativeSelectOption value='create'>
              {t('Create User')}
            </NativeSelectOption>
            <NativeSelectOption value='merge'>
              {t('Merge into existing user')}
            </NativeSelectOption>
          </NativeSelect>
        </Field>
        <Field>
          <FieldLabel htmlFor={`${prefix}-id`}>
            {t('Target user ID')}
          </FieldLabel>
          <Input
            key={mode}
            id={`${prefix}-id`}
            name={`id-${user.id}`}
            type='number'
            min={2}
            max={2147483647}
            required={mode === 'merge'}
            placeholder={mode === 'create' ? t('Auto') : undefined}
          />
        </Field>
        {mode === 'create' ? (
          <>
            <Field>
              <FieldLabel htmlFor={`${prefix}-name`}>
                {t('Username')}
              </FieldLabel>
              <Input
                id={`${prefix}-name`}
                name={`username-${user.id}`}
                defaultValue={user.username}
                maxLength={20}
                required
                autoComplete='off'
              />
            </Field>
            <Field>
              <FieldLabel htmlFor={`${prefix}-password`}>
                {t('New Password')}
              </FieldLabel>
              <Input
                id={`${prefix}-password`}
                name={`password-${user.id}`}
                type='password'
                autoComplete='new-password'
                required
              />
            </Field>
          </>
        ) : (
          <Field>
            <FieldLabel htmlFor={`${prefix}-balance`}>
              {t('Wallet balance')}
            </FieldLabel>
            <NativeSelect
              id={`${prefix}-balance`}
              name={`balance-${user.id}`}
              defaultValue=''
              required
            >
              <NativeSelectOption value='' disabled>
                {t('Select an option')}
              </NativeSelectOption>
              <NativeSelectOption value='keep'>
                {t('Keep target balance')}
              </NativeSelectOption>
              <NativeSelectOption value='add'>
                {t('Add source balance once')}
              </NativeSelectOption>
            </NativeSelect>
          </Field>
        )}
      </FieldGroup>
    </FieldSet>
  )
}
