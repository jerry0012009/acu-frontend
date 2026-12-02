import { Plus, X } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'

import type { ACURoutingUtilityConfig } from '../api'

type Bands = NonNullable<ACURoutingUtilityConfig['difficultyWeightBands']>

export function DifficultyWeightEditor(props: {
  bands: Bands
  candidates: Array<{ candidateId: string; displayName: string }>
  onChange: (bands: Bands) => void
}) {
  const { t } = useTranslation()
  const update = (index: number, band: Bands[number]) =>
    props.onChange(props.bands.map((row, i) => (i === index ? band : row)))
  const label = (id: string) =>
    props.candidates.find((item) => item.candidateId === id)?.displayName ?? id
  const inputClass = 'bg-background h-8 min-w-0 rounded-md border px-2 text-xs'
  return (
    <fieldset className='space-y-2 border-t pt-2'>
      <legend className='text-xs font-medium'>{t('Difficulty weights')}</legend>
      {props.bands.map((band, index) => {
        const remaining = props.candidates.filter(
          ({ candidateId }) =>
            !Object.hasOwn(band.candidateBonuses, candidateId)
        )
        return (
          // Bands are ordered, controlled slots. Editing the threshold must not remount its input.
          // oxlint-disable-next-line react/no-array-index-key
          <div className='space-y-2 border-b pb-2' key={index}>
            <div className='flex items-end gap-2'>
              <label className='grid gap-1 text-xs'>
                {t('Minimum difficulty')}
                <input
                  className={inputClass}
                  type='number'
                  min={0}
                  max={100}
                  value={band.minDifficulty}
                  onChange={(e) =>
                    update(index, {
                      ...band,
                      minDifficulty: Number(e.target.value),
                    })
                  }
                />
              </label>
              <Button
                type='button'
                variant='ghost'
                size='icon-sm'
                aria-label={t('Remove difficulty band')}
                onClick={() =>
                  props.onChange(props.bands.filter((_, i) => i !== index))
                }
              >
                <X />
              </Button>
            </div>
            {Object.entries(band.candidateBonuses).map(([id, bonus]) => (
              <div key={id} className='flex flex-wrap items-center gap-2'>
                <span className='min-w-0 text-xs break-all'>{label(id)}</span>
                <input
                  aria-label={`${label(id)} ${t('Utility bonus (per thousand)')}`}
                  title={t('Utility bonus (per thousand)')}
                  className={`${inputClass} w-24`}
                  type='number'
                  min={-200}
                  max={200}
                  value={bonus}
                  onChange={(e) =>
                    update(index, {
                      ...band,
                      candidateBonuses: {
                        ...band.candidateBonuses,
                        [id]: Number(e.target.value),
                      },
                    })
                  }
                />
                <Button
                  type='button'
                  variant='ghost'
                  size='icon-sm'
                  aria-label={`${t('Remove')} ${label(id)}`}
                  onClick={() => {
                    const candidateBonuses = { ...band.candidateBonuses }
                    delete candidateBonuses[id]
                    update(index, { ...band, candidateBonuses })
                  }}
                >
                  <X />
                </Button>
              </div>
            ))}
            {remaining.length > 0 &&
              Object.keys(band.candidateBonuses).length < 8 && (
                <select
                  aria-label={t('Add difficulty candidate')}
                  className={`${inputClass} max-w-full`}
                  value=''
                  onChange={(e) =>
                    update(index, {
                      ...band,
                      candidateBonuses: {
                        ...band.candidateBonuses,
                        [e.target.value]: 0,
                      },
                    })
                  }
                >
                  <option disabled value=''>
                    {t('Add difficulty candidate')}
                  </option>
                  {remaining.map(({ candidateId, displayName }) => (
                    <option key={candidateId} value={candidateId}>
                      {displayName}
                    </option>
                  ))}
                </select>
              )}
          </div>
        )
      })}
      <Button
        type='button'
        variant='outline'
        size='sm'
        disabled={
          props.bands.length >= 8 ||
          props.bands.some((band) => band.minDifficulty === 100)
        }
        onClick={() =>
          props.onChange([
            ...props.bands,
            {
              minDifficulty: props.bands.length
                ? Math.max(...props.bands.map((band) => band.minDifficulty)) + 1
                : 0,
              candidateBonuses: {},
            },
          ])
        }
      >
        <Plus /> {t('Add difficulty band')}
      </Button>
    </fieldset>
  )
}
