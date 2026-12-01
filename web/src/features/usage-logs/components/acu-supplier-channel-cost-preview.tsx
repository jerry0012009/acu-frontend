import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'

import {
  previewChannelOfficialCost,
  supplierCostRatio,
  useSupplierProfiles,
} from '../lib/acu-supplier-profiles'

export function ACUSupplierChannelCostPreview(props: {
  channel: string
  multiplier: string | null
  creditsPerCny: string
}) {
  const { t } = useTranslation()
  const query = useSupplierProfiles(props.channel)
  if (query.isPending) return <p role='status'>{t('Loading...')}</p>
  if (query.isError) {
    return (
      <div role='alert' className='flex flex-wrap items-center gap-2 text-sm'>
        {t('Could not load channel profiles')}
        <Button
          type='button'
          size='sm'
          variant='outline'
          onClick={() => void query.refetch()}
        >
          {t('Retry')}
        </Button>
      </div>
    )
  }
  const rows = query.data.map((profile) => ({
    profile,
    next: previewChannelOfficialCost(
      profile,
      props.multiplier,
      props.creditsPerCny
    ),
  }))
  let min = Infinity
  let max = -Infinity
  for (const row of rows) {
    if (row.next === null || row.profile.routingEnabled === false) continue
    min = Math.min(min, row.next)
    max = Math.max(max, row.next)
  }
  let range = '—'
  if (Number.isFinite(min)) {
    range = supplierCostRatio(min)
    if (min !== max) range += ` – ${supplierCostRatio(max)}`
  }
  return (
    <div className='space-y-1 border-t pt-2 text-sm'>
      <output aria-live='polite' className='font-medium tabular-nums'>
        {t('Official API cost multiplier after changes')}: {range}
      </output>
      {rows.length > 0 && (
        <details>
          <summary className='text-muted-foreground cursor-pointer'>
            {t('Profile cost comparison')}
          </summary>
          <ul className='max-h-40 divide-y overflow-y-auto'>
            {rows.map(({ profile, next }) => (
              <li key={profile.id} className='py-1 wrap-anywhere'>
                {profile.model} · {profile.protocols.join(', ')}
                {profile.routingEnabled === false && ` · ${t('Disabled')}`}
                <div className='text-muted-foreground tabular-nums'>
                  {supplierCostRatio(profile.officialMultiplier)} →{' '}
                  {supplierCostRatio(next)}
                </div>
              </li>
            ))}
          </ul>
        </details>
      )}
    </div>
  )
}
