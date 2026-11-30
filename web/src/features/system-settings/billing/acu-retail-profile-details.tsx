import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogTitle } from '@/components/ui/dialog'

import {
  costMultiplier,
  paidCostTotals,
  type CostRow,
  type RankedProfile,
} from './acu-retail-costs'

const kindLabels = {
  model: 'Model call',
  judge: 'Charged Judge',
  private: 'Private ACU',
  probe: 'Probe',
  image: 'Image',
  video: 'Video',
}

function RetailCostBreakdown(props: { rows: CostRow[] }) {
  const { t } = useTranslation()
  const kinds = groupByKind(props.rows)
  return (
    <div className='overflow-x-auto'>
      <table className='w-full min-w-[480px] text-left text-sm'>
        <thead className='border-b'>
          <tr>
            {[
              t('Request type'),
              t('Requests'),
              t('Revenue'),
              t('Recorded cost'),
              t('Paid-call cost multiplier'),
            ].map((label) => (
              <th className='px-2 py-2 font-medium' key={label}>
                {label}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {[...kinds].map(([kind, rows]) => (
            <tr className='border-b' key={kind}>
              <th className='px-2 py-2 font-normal'>{t(kindLabels[kind])}</th>
              <td className='px-2 py-2'>
                {rows.reduce((sum, row) => sum + row.calls, 0)}
              </td>
              <td className='px-2 py-2'>
                ¥
                {rows
                  .reduce((sum, row) => sum + Number(row.revenueCny), 0)
                  .toFixed(2)}
              </td>
              <td className='px-2 py-2'>
                ¥
                {rows
                  .reduce((sum, row) => sum + Number(row.costCny), 0)
                  .toFixed(2)}
              </td>
              <td className='px-2 py-2'>
                {costMultiplier(paidCostTotals(rows).multiplier)}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

function groupByKind(rows: CostRow[]) {
  const result = new Map<CostRow['kind'], CostRow[]>()
  for (const row of rows) {
    const group = result.get(row.kind)
    if (group) group.push(row)
    else result.set(row.kind, [row])
  }
  return result
}

function profileStatus(profile: RankedProfile) {
  if (profile.eligibility === 'cooldown') return 'Cooling down'
  if (profile.eligibility === 'profile_disabled') return 'Disabled'
  if (profile.state === 'degraded') return 'Degraded'
  return 'Healthy'
}

export function RetailProfileDetails(props: {
  modelId: string | undefined
  profiles: RankedProfile[]
  rows: CostRow[]
  loading: boolean
  failed: boolean
  close: () => void
}) {
  const { t } = useTranslation()
  return (
    <Dialog
      open={Boolean(props.modelId)}
      onOpenChange={(open) => {
        if (!open) props.close()
      }}
    >
      <DialogContent className='max-h-[85vh] overflow-y-auto sm:max-w-4xl'>
        <DialogTitle className='pr-8 wrap-anywhere'>
          {props.modelId}
        </DialogTitle>
        {props.rows.length > 0 && <RetailCostBreakdown rows={props.rows} />}
        {props.loading && <p role='status'>{t('Loading...')}</p>}
        {props.failed && (
          <p role='alert'>{t('Some cost or ranking data is unavailable')}</p>
        )}
        {!props.loading && !props.failed && props.profiles.length === 0 && (
          <p>{t('No model profiles')}</p>
        )}
        {props.profiles.length > 0 && (
          <div className='overflow-x-auto'>
            <table className='w-full min-w-[725px] text-left text-sm'>
              <thead className='border-b'>
                <tr>
                  {[
                    t('Rank'),
                    'Profile',
                    t('Protocol'),
                    t('Status'),
                    t('Current profile cost multiplier'),
                    t('Routing weight'),
                    t('Cooldown until'),
                  ].map((label) => (
                    <th key={label} className='px-2 py-2 font-medium'>
                      {label}
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {[...props.profiles]
                  .sort(
                    (a, b) =>
                      (a.rank ?? Infinity) - (b.rank ?? Infinity) ||
                      a.channel.localeCompare(b.channel)
                  )
                  .map((profile) => (
                    <tr className='border-b' key={profile.executionProfileId}>
                      <td className='px-2 py-2'>{profile.rank ?? '—'}</td>
                      <th className='max-w-64 px-2 py-2 text-left font-normal'>
                        <div>{profile.channel}</div>
                        <div className='text-muted-foreground text-xs wrap-anywhere'>
                          {profile.executionProfileId}
                        </div>
                      </th>
                      <td className='px-2 py-2'>
                        {profile.protocols?.[0] ?? '—'}
                      </td>
                      <td className='px-2 py-2' title={profile.state}>
                        {t(profileStatus(profile))}
                      </td>
                      <td className='px-2 py-2 tabular-nums'>
                        {costMultiplier(profile.costMultiplier)}
                      </td>
                      <td className='px-2 py-2'>{profile.weight}</td>
                      <td className='px-2 py-2'>
                        {profile.cooldownUntil
                          ? new Date(profile.cooldownUntil).toLocaleString()
                          : '—'}
                      </td>
                    </tr>
                  ))}
              </tbody>
            </table>
          </div>
        )}
        <Button
          variant='outline'
          className='justify-self-end'
          onClick={props.close}
        >
          {t('Close')}
        </Button>
      </DialogContent>
    </Dialog>
  )
}
