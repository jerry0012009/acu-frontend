import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { PreferenceWiki, type WikiAccountLookup } from './preference-wiki'

export function AdminMemoryBrowser() {
  const { t } = useTranslation()
  const actor = useAuthStore((state) => state.auth.user)
  const [lookupById, setLookupById] = useState(false)
  const [input, setInput] = useState('')
  const [account, setAccount] = useState<WikiAccountLookup>()
  const [invalid, setInvalid] = useState(false)

  if (actor?.role !== ROLE.SUPER_ADMIN) return null

  return (
    <section className='min-w-0 space-y-6'>
      <form
        className='flex flex-wrap items-end gap-3'
        onSubmit={(event) => {
          event.preventDefault()
          const value = input.trim()
          if (!value || (lookupById && !/^[1-9][0-9]{0,17}$/.test(value))) {
            setInvalid(true)
            return
          }
          setInvalid(false)
          setAccount(lookupById ? { user_id: value } : { username: value })
        }}
      >
        <label className='space-y-1 text-sm font-medium'>
          <span className='block'>{t('Find user by')}</span>
          <select
            className='bg-background border-input h-8 rounded-lg border px-2'
            value={lookupById ? 'id' : 'username'}
            onChange={(event) => {
              setLookupById(event.target.value === 'id')
              setInput('')
              setAccount(undefined)
              setInvalid(false)
            }}
          >
            <option value='username'>{t('Username')}</option>
            <option value='id'>{t('User ID')}</option>
          </select>
        </label>
        <label className='min-w-0 flex-1 space-y-1 text-sm font-medium sm:max-w-xs'>
          <span className='block'>
            {lookupById ? t('User ID') : t('Exact username')}
          </span>
          <Input
            value={input}
            inputMode={lookupById ? 'numeric' : undefined}
            maxLength={lookupById ? 18 : 20}
            autoComplete='off'
            aria-invalid={invalid}
            onChange={(event) => {
              setInput(event.target.value)
              setAccount(undefined)
              setInvalid(false)
            }}
          />
        </label>
        <Button type='submit'>{t('View memory')}</Button>
      </form>
      {invalid && (
        <p role='alert' className='text-destructive text-sm'>
          {lookupById
            ? t('Enter a valid user ID.')
            : t('Enter an exact username.')}
        </p>
      )}
      {account && (
        <PreferenceWiki
          key={`${actor.id}:${JSON.stringify(account)}`}
          userId={actor.id}
          account={account}
        />
      )}
    </section>
  )
}
