import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Pencil, Save } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { toIntlLocale } from '@/i18n/languages'
import { api } from '@/lib/api'

type Profile = {
  id: string
  model: string
  upstreamModel: string
  protocols: string[]
  health: 'eligible' | 'degraded' | 'temporarily_unavailable' | 'disabled'
  cooldownUntil: string | null
  lastError: string | null
  recentSuccessRate: number | null
  weight: number
  costStatus: string | null
  revision: string
  multiplier: number | null
  creditsPerCny: number | null
  inheritedMultiplier: number | null
  inheritedCreditsPerCny: number | null
  multiplierOverride: number | null
  creditsOverride: number | null
  officialMultiplier: number | null
  multiplierPerCashRate: number | null
}

const endpoint = '/api/log/acu-channel-monitor/supplier-profiles'
const statusLabels = {
  eligible: 'Healthy',
  degraded: 'Degraded',
  temporarily_unavailable: 'Cooling down',
  disabled: 'Disabled',
}
const amount = (value: number | null) =>
  value == null ? '—' : Number(value.toPrecision(8)).toString()
const ratio = (value: number | null) =>
  value == null ? '—' : `×${amount(value)}`
const valid = (text: string) =>
  text === '' || (Number(text) >= 1e-6 && Number(text) <= 10000)

export function ACUSupplierProfileCosts(props: {
  channel: { id: string; name: string }
  onClose: () => void
}) {
  const { t, i18n } = useTranslation()
  const client = useQueryClient()
  const [filter, setFilter] = useState('')
  const [draft, setDraft] = useState<{
    profile: Profile
    multiplier: string
    credits: string
  }>()
  const params = { channel: props.channel.id }
  const key = ['acu-supplier-profiles', props.channel.id]
  const query = useQuery({
    queryKey: key,
    queryFn: async ({ signal }) => {
      const { data } = await api.get<{ success: boolean; data: Profile[] }>(
        endpoint,
        { params, signal, disableDuplicate: true, timeout: 10_000 }
      )
      if (!data.success) throw new Error('Could not load channel profiles')
      return data.data
    },
    staleTime: 15_000,
    retry: false,
  })
  const save = useMutation({
    mutationFn: async (change: NonNullable<typeof draft>) => {
      const { data } = await api.put<{
        success: boolean
        data: Profile[]
        message?: string
      }>(
        endpoint,
        {
          id: change.profile.id,
          revision: change.profile.revision,
          multiplier: change.multiplier.trim()
            ? Number(change.multiplier)
            : null,
          creditsPerCny: change.credits.trim() ? Number(change.credits) : null,
        },
        { params, timeout: 10_000 }
      )
      if (!data.success) {
        throw new Error(data.message || t('Could not save Profile costs'))
      }
      return data.data
    },
    onSuccess: (rows) => {
      client.setQueryData(key, rows)
      setDraft(undefined)
      for (const name of [
        'acu-supplier-balances',
        'acu-channel-monitor',
        'acu-retail-profile-ranks',
        'acu-execution-profiles',
      ]) {
        void client.invalidateQueries({ queryKey: [name] })
      }
    },
  })
  const rows = (query.data ?? []).filter((profile) =>
    `${profile.model} ${profile.id} ${profile.upstreamModel}`
      .toLowerCase()
      .includes(filter.trim().toLowerCase())
  )
  const effectiveMultiplier = draft?.multiplier
    ? Number(draft.multiplier)
    : draft?.profile.inheritedMultiplier
  const effectiveCredits = draft?.credits
    ? Number(draft.credits)
    : draft?.profile.inheritedCreditsPerCny
  const preview =
    draft?.profile.multiplierPerCashRate != null &&
    effectiveMultiplier &&
    effectiveCredits &&
    valid(draft.multiplier) &&
    valid(draft.credits)
      ? (draft.profile.multiplierPerCashRate * effectiveMultiplier) /
        effectiveCredits
      : null

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !save.isPending) props.onClose()
      }}
    >
      <DialogContent className='max-h-[85vh] min-w-0 overflow-y-auto sm:max-w-5xl'>
        <DialogTitle className='pr-8 wrap-anywhere'>
          {props.channel.name}
        </DialogTitle>
        <DialogDescription className='wrap-anywhere'>
          {props.channel.id}
        </DialogDescription>
        <Input
          aria-label={t('Filter models')}
          placeholder={t('Filter models')}
          value={filter}
          onChange={(event) => setFilter(event.target.value)}
        />
        {query.isPending && <p role='status'>{t('Loading...')}</p>}
        {query.isError && (
          <div role='alert' className='flex items-center gap-2'>
            <span>{t('Could not load channel profiles')}</span>
            <Button
              size='sm'
              variant='outline'
              onClick={() => void query.refetch()}
            >
              {t('Retry')}
            </Button>
          </div>
        )}
        {query.isSuccess && (
          <div className='order-last min-w-0 overflow-x-auto rounded-md border'>
            <table className='w-full min-w-[650px] text-left text-sm [&_td]:p-2 [&_th]:p-2'>
              <thead className='bg-muted/50'>
                <tr>
                  {[
                    'Model',
                    'Status',
                    'Upstream multiplier',
                    'USD credits per CNY',
                    'Official API cost multiplier',
                    'Actions',
                  ].map((label) => (
                    <th key={label} scope='col'>
                      {t(label)}
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody className='divide-y'>
                {rows.length === 0 && (
                  <tr>
                    <td colSpan={6}>{t('No model profiles')}</td>
                  </tr>
                )}
                {rows.map((profile) => (
                  <tr key={profile.id}>
                    <th
                      scope='row'
                      className='max-w-72 font-medium wrap-anywhere'
                    >
                      {profile.model}
                      <div className='text-muted-foreground text-xs font-normal'>
                        {profile.upstreamModel !== profile.model
                          ? `${profile.upstreamModel} · `
                          : ''}
                        {profile.protocols.join(', ')} · {t('Routing weight')}{' '}
                        {profile.weight}
                      </div>
                      <div className='text-muted-foreground text-xs font-normal'>
                        {profile.id}
                      </div>
                    </th>
                    <td className='max-w-40 wrap-anywhere'>
                      <span
                        className={
                          profile.health === 'temporarily_unavailable'
                            ? 'text-destructive'
                            : undefined
                        }
                      >
                        {t(statusLabels[profile.health])}
                      </span>
                      {profile.recentSuccessRate != null && (
                        <div className='text-muted-foreground text-xs'>
                          {t('Success rate')}{' '}
                          {Math.round(profile.recentSuccessRate * 100)}%
                        </div>
                      )}
                      {profile.cooldownUntil && (
                        <div className='text-muted-foreground text-xs'>
                          {new Date(profile.cooldownUntil).toLocaleString(
                            toIntlLocale(i18n.language)
                          )}
                        </div>
                      )}
                      {profile.lastError && (
                        <div className='text-muted-foreground text-xs'>
                          {profile.lastError}
                        </div>
                      )}
                    </td>
                    <td className='tabular-nums'>
                      {ratio(profile.multiplier)}
                      <div className='text-muted-foreground text-xs'>
                        {t(
                          profile.multiplierOverride == null
                            ? 'Inherited cost setting'
                            : 'Profile override'
                        )}
                      </div>
                    </td>
                    <td className='tabular-nums'>
                      {amount(profile.creditsPerCny)}
                      <div className='text-muted-foreground text-xs'>
                        {t(
                          profile.creditsOverride == null
                            ? 'Inherited cost setting'
                            : 'Profile override'
                        )}
                      </div>
                    </td>
                    <td className='tabular-nums'>
                      {ratio(profile.officialMultiplier)}
                      {profile.costStatus === 'estimated' && (
                        <div className='text-muted-foreground text-xs'>
                          {t('Estimated')}
                        </div>
                      )}
                    </td>
                    <td>
                      <Button
                        size='icon-sm'
                        variant='ghost'
                        disabled={save.isPending}
                        title={t('Edit Profile costs')}
                        aria-label={`${t('Edit Profile costs')}: ${profile.model}`}
                        onClick={() => {
                          save.reset()
                          setDraft({
                            profile,
                            multiplier:
                              profile.multiplierOverride?.toString() ?? '',
                            credits: profile.creditsOverride?.toString() ?? '',
                          })
                        }}
                      >
                        <Pencil />
                      </Button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
        {draft && (
          <form
            className='space-y-3 rounded-md border p-3'
            onSubmit={(event) => {
              event.preventDefault()
              if (
                valid(draft.multiplier) &&
                valid(draft.credits) &&
                !save.isPending
              ) {
                save.mutate(draft)
              }
            }}
          >
            <h4 className='text-sm font-medium wrap-anywhere'>
              {draft.profile.model}{' '}
              <span className='text-muted-foreground'>
                {draft.profile.protocols.join(', ')}
              </span>
            </h4>
            <div className='grid gap-3 sm:grid-cols-2'>
              <label className='space-y-1 text-sm'>
                {t('Profile upstream multiplier')}
                <Input
                  autoFocus
                  aria-label={t('Profile upstream multiplier')}
                  title={t('Inherited cost setting')}
                  type='number'
                  min={1e-6}
                  max={10000}
                  step='any'
                  aria-invalid={!valid(draft.multiplier)}
                  value={draft.multiplier}
                  placeholder={amount(draft.profile.inheritedMultiplier)}
                  onChange={(event) =>
                    setDraft({ ...draft, multiplier: event.target.value })
                  }
                />
              </label>
              <label className='space-y-1 text-sm'>
                {t('Profile USD credits per CNY')}
                <Input
                  aria-label={t('Profile USD credits per CNY')}
                  title={t('Inherited cost setting')}
                  type='number'
                  min={1e-6}
                  max={10000}
                  step='any'
                  aria-invalid={!valid(draft.credits)}
                  value={draft.credits}
                  placeholder={amount(draft.profile.inheritedCreditsPerCny)}
                  onChange={(event) =>
                    setDraft({ ...draft, credits: event.target.value })
                  }
                />
              </label>
            </div>
            <div className='flex flex-wrap items-center gap-x-4 gap-y-2 text-sm'>
              <output aria-live='polite' className='font-medium tabular-nums'>
                {t('Official API cost multiplier')}:{' '}
                {ratio(draft.profile.officialMultiplier)} → {ratio(preview)}
              </output>
            </div>
            {save.isError && (
              <p role='alert' className='text-destructive text-sm'>
                {save.error.message}
              </p>
            )}
            <div className='flex justify-end gap-2'>
              <Button
                type='button'
                variant='outline'
                disabled={save.isPending}
                onClick={() => setDraft(undefined)}
              >
                {t('Cancel')}
              </Button>
              <Button
                type='submit'
                disabled={
                  save.isPending ||
                  !valid(draft.multiplier) ||
                  !valid(draft.credits)
                }
              >
                <Save />
                {t('Save')}
              </Button>
            </div>
          </form>
        )}
      </DialogContent>
    </Dialog>
  )
}
