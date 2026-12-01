import { useTranslation } from 'react-i18next'

import type { ACUProbeTimelineRange } from '../api'
import { StatusTimeline } from './acu-health-timeline'
import type { ProbeBarCell } from './acu-probe-bar-model'

const bucketTimeFormat = new Intl.DateTimeFormat(undefined, {
  dateStyle: 'short',
  timeStyle: 'medium',
})

export function ACUProbeBar(props: {
  cells?: ProbeBarCell[]
  range: ACUProbeTimelineRange
  anySuccess?: boolean
}) {
  const { t } = useTranslation()
  const label = `${t('Probe')} · ${props.range}`
  if (!props.cells) return null
  const statuses = [
    t('No samples'),
    t('Success'),
    t('Failed'),
    t('Success and failure'),
  ]
  const tones = ['empty', 'success', 'failed', 'mixed'] as const
  return (
    <StatusTimeline
      label={label}
      buckets={props.cells.map(({ at, result }) => {
        const displayResult = props.anySuccess && (result & 1) ? 1 : result
        return {
          key: String(at),
          tone: tones[displayResult],
          title: `${bucketTimeFormat.format(at)} · ${statuses[displayResult]}`,
        }
      })}
    />
  )
}
