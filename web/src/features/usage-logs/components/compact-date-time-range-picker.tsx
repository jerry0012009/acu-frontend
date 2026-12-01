import { CalendarDays } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover'
import dayjs from '@/lib/dayjs'
import { cn } from '@/lib/utils'

interface CompactDateTimeRangePickerProps {
  start?: Date
  end?: Date
  onChange: (range: { start?: Date; end?: Date }) => void
  className?: string
  dateOnly?: boolean
}

function fromInputValue(value: string): Date | undefined {
  if (!value) return undefined
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? undefined : date
}

export function CompactDateTimeRangePicker({
  start,
  end,
  onChange,
  className,
  dateOnly = false,
}: CompactDateTimeRangePickerProps) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const [draftStart, setDraftStart] = useState('')
  const [draftEnd, setDraftEnd] = useState('')
  const format = dateOnly ? 'YYYY-MM-DD' : 'YYYY-MM-DD HH:mm'

  const label = useMemo(() => {
    if (!start && !end) return t('Date Range')
    const startText = start ? dayjs(start).format(format) : '-'
    const endText = end ? dayjs(end).format(format) : '-'
    return `${startText} ~ ${endText}`
  }, [end, format, start, t])

  const handleOpenChange = (nextOpen: boolean) => {
    if (nextOpen) {
      const inputFormat = dateOnly ? format : 'YYYY-MM-DDTHH:mm'
      setDraftStart(start ? dayjs(start).format(inputFormat) : '')
      setDraftEnd(end ? dayjs(end).format(inputFormat) : '')
    }
    setOpen(nextOpen)
  }

  const applyDraft = () => {
    if (cannotApply) return
    onChange({
      start: draftStartDate,
      end: draftEndDate,
    })
    setOpen(false)
  }

  const draftStartDate = fromInputValue(
    dateOnly && draftStart ? `${draftStart}T00:00` : draftStart
  )
  const draftEndDate = fromInputValue(
    dateOnly && draftEnd ? `${draftEnd}T23:59:59` : draftEnd
  )
  const invalidDraftRange = Boolean(
    draftStartDate && draftEndDate && draftEndDate < draftStartDate
  )
  const cannotApply =
    invalidDraftRange || (dateOnly && (!draftStartDate || !draftEndDate))

  const applyPreset = (kind: 'today' | '7d' | 'week' | '30d' | 'month') => {
    const now = dayjs()
    const presets = {
      today: {
        start: now.startOf('day').toDate(),
        end: now.endOf('day').toDate(),
      },
      '7d': {
        start: now.subtract(6, 'day').startOf('day').toDate(),
        end: now.endOf('day').toDate(),
      },
      week: {
        start: now.startOf('week').toDate(),
        end: now.endOf('week').toDate(),
      },
      '30d': {
        start: now.subtract(29, 'day').startOf('day').toDate(),
        end: now.endOf('day').toDate(),
      },
      month: {
        start: now.startOf('month').toDate(),
        end: now.endOf('month').toDate(),
      },
    }
    const range = presets[kind]
    onChange(range)
    setOpen(false)
  }

  return (
    <Popover open={open} onOpenChange={handleOpenChange}>
      <PopoverTrigger
        render={
          <Button
            type='button'
            variant='outline'
            className={cn(
              'w-full justify-start gap-2 px-2.5 text-sm leading-5 font-normal tabular-nums',
              !start && !end && 'text-muted-foreground',
              className
            )}
          />
        }
      >
        <CalendarDays className='text-muted-foreground size-4 shrink-0' />
        <span className='truncate'>{label}</span>
      </PopoverTrigger>
      <PopoverContent
        align='start'
        className='w-[min(520px,calc(100vw-2rem))] p-3'
      >
        <div className='space-y-3'>
          <div className='grid gap-2 sm:grid-cols-[1fr_auto_1fr] sm:items-end'>
            <label className='text-muted-foreground block min-w-0 space-y-1.5 text-xs'>
              <span>{t(dateOnly ? 'Start date' : 'Start Time')}</span>
              <Input
                type={dateOnly ? 'date' : 'datetime-local'}
                value={draftStart}
                onChange={(e) => setDraftStart(e.target.value)}
                className='h-8 text-sm leading-5 tabular-nums'
              />
            </label>
            <span className='text-muted-foreground hidden pb-2 text-xs sm:block'>
              ~
            </span>
            <label className='text-muted-foreground block min-w-0 space-y-1.5 text-xs'>
              <span>{t(dateOnly ? 'End date' : 'End Time')}</span>
              <Input
                type={dateOnly ? 'date' : 'datetime-local'}
                value={draftEnd}
                onChange={(e) => setDraftEnd(e.target.value)}
                className='h-8 text-sm leading-5 tabular-nums'
              />
            </label>
          </div>

          <div className='flex flex-wrap gap-1.5'>
            <Button
              type='button'
              variant='secondary'
              size='sm'
              className='h-7 flex-1 px-2 text-xs'
              onClick={() => applyPreset('today')}
            >
              {t('Today')}
            </Button>
            <Button
              type='button'
              variant='secondary'
              size='sm'
              className='h-7 flex-1 px-2 text-xs'
              onClick={() => applyPreset('7d')}
            >
              {t('7 Days')}
            </Button>
            <Button
              type='button'
              variant='secondary'
              size='sm'
              className='h-7 flex-1 px-2 text-xs'
              onClick={() => applyPreset('week')}
            >
              {t('This week')}
            </Button>
            <Button
              type='button'
              variant='secondary'
              size='sm'
              className='h-7 flex-1 px-2 text-xs'
              onClick={() => applyPreset('30d')}
            >
              {t('30 Days')}
            </Button>
            <Button
              type='button'
              variant='secondary'
              size='sm'
              className='h-7 flex-1 px-2 text-xs'
              onClick={() => applyPreset('month')}
            >
              {t('This month')}
            </Button>
          </div>

          {invalidDraftRange && (
            <div role='alert' className='text-destructive text-xs'>
              {dateOnly
                ? t('End date cannot be before start date.')
                : t('End time must be after start time.')}
            </div>
          )}

          <div className='flex justify-end'>
            <Button
              size='sm'
              className='h-8'
              onClick={applyDraft}
              disabled={cannotApply}
            >
              {t('Confirm')}
            </Button>
          </div>
        </div>
      </PopoverContent>
    </Popover>
  )
}
