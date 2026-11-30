import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Pencil } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { toIntlLocale } from '@/i18n/languages'
import { api } from '@/lib/api'

type EconomicsRow = {
  kind: 'model' | 'private' | 'probe' | 'judge' | 'image' | 'video'
  model: string
  calls: string
  revenue: string
  cost: string | null
  judge: string | null
  unknown: string
  statementDebit: string | null
  estimatedCost?: string
  mediaFactor?: string
}

export function ACUSupplierEconomics() {
  const { t, i18n } = useTranslation()
  const [days, setDays] = useState<7 | 30>()
  const [edit, setEdit] = useState<{ model: string; factor: string }>()
  const queryClient = useQueryClient()
  const mutation = useMutation({
    mutationFn: async (input: { model: string; factor: string }) => {
      const { data } = await api.put<{ success: boolean }>(
        '/api/log/acu-channel-monitor/supplier-balances',
        { action: 'media-cost-factor', ...input }
      )
      if (!data.success) throw new Error('Could not save media cost factor')
    },
    onSuccess: async () => {
      setEdit(undefined)
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ['acu-supplier-economics'] }),
        queryClient.invalidateQueries({
          queryKey: ['acu-supplier-period-costs'],
        }),
      ])
    },
  })
  const query = useQuery({
    queryKey: ['acu-supplier-economics', days],
    enabled: days !== undefined,
    staleTime: 120_000,
    retry: false,
    queryFn: async ({ signal }) => {
      const { data } = await api.get<{
        success: boolean
        data: EconomicsRow[]
      }>('/api/log/acu-channel-monitor/supplier-economics', {
        params: { days },
        signal,
      })
      if (!data.success) throw new Error('Supplier economics unavailable')
      return data.data
    },
  })
  const money = new Intl.NumberFormat(
    toIntlLocale(i18n.resolvedLanguage || i18n.language),
    {
      style: 'currency',
      currency: 'CNY',
      maximumFractionDigits: 4,
    }
  )
  const labels = {
    model: t('Model'),
    private: 'Private ACU',
    judge: 'Judge',
    probe: t('Probe'),
    image: t('Image'),
    video: t('Video'),
  }
  const hasCost = (row: EconomicsRow) =>
    row.cost !== null || row.estimatedCost !== undefined
  const periodCost = (row: EconomicsRow) =>
    Number(row.cost) + Number(row.estimatedCost ?? 0)
  const totals = query.data?.reduce(
    (out, row) => ({
      revenue: out.revenue + Number(row.revenue),
      cost: out.cost + periodCost(row),
      comparableRevenue:
        out.comparableRevenue + (hasCost(row) ? Number(row.revenue) : 0),
      comparableRows: out.comparableRows + Number(hasCost(row)),
      statementTotal: out.statementTotal + Number(row.statementDebit),
      statementRows: out.statementRows + Number(row.statementDebit !== null),
      partial: out.partial || !hasCost(row) || Number(row.unknown) > 0,
      estimated: out.estimated || row.estimatedCost !== undefined,
    }),
    {
      revenue: 0,
      cost: 0,
      comparableRevenue: 0,
      comparableRows: 0,
      statementTotal: 0,
      statementRows: 0,
      partial: false,
      estimated: false,
    }
  )

  return (
    <section className='space-y-2' aria-label={t('Historical model economics')}>
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <h3 className='text-sm font-semibold'>
          {t('Historical model economics')}
        </h3>
        <span className='text-muted-foreground text-xs'>
          {t('Completed UTC days')}
        </span>
        <div className='flex gap-1'>
          <Button
            size='sm'
            variant={days === 7 ? 'default' : 'outline'}
            aria-pressed={days === 7}
            onClick={() => setDays(7)}
          >
            {t('Last 7 days')}
          </Button>
          <Button
            size='sm'
            variant={days === 30 ? 'default' : 'outline'}
            aria-pressed={days === 30}
            onClick={() => setDays(30)}
          >
            {t('Last 30 days')}
          </Button>
        </div>
      </div>
      {days !== undefined && query.isPending && (
        <p role='status'>{t('Loading')}</p>
      )}
      {query.isError && (
        <p role='alert' className='text-destructive text-sm'>
          {t('Could not load model economics.')}
        </p>
      )}
      {query.data && totals && (
        <div className='overflow-x-auto rounded-md border'>
          <table className='w-full min-w-[740px] text-sm tabular-nums [&_td]:p-2 [&_th]:p-2 [&_th]:text-left'>
            <thead className='bg-muted/50'>
              <tr>
                <th scope='col'>{t('Category')}</th>
                <th scope='col'>{t('Model')}</th>
                <th scope='col'>{t('Calls')}</th>
                <th scope='col'>{t('Revenue')}</th>
                <th scope='col'>{t('Cost including estimates')}</th>
                <th scope='col'>{t('Entered supplier debits')}</th>
                <th scope='col'>{t('Included Judge cost')}</th>
                <th scope='col'>{t('Margin including estimates')}</th>
                <th scope='col'>{t('Unverified costs')}</th>
              </tr>
            </thead>
            <tbody className='divide-y'>
              {query.data.map((row) => (
                <tr key={`${row.kind}:${row.model}`}>
                  <td>{labels[row.kind]}</td>
                  <td className='max-w-56 break-all'>{row.model}</td>
                  <td>{row.calls}</td>
                  <td>{money.format(Number(row.revenue))}</td>
                  <td>
                    {hasCost(row) ? money.format(periodCost(row)) : '—'}
                    {row.estimatedCost !== undefined &&
                      row.mediaFactor !== undefined && (
                        <div className='text-muted-foreground flex items-center gap-1 text-xs'>
                          {t('Estimate')} · {row.mediaFactor}×
                          <Button
                            size='icon'
                            variant='ghost'
                            className='size-7'
                            aria-label={`${t('Media cost factor')}: ${row.model}`}
                            title={t('Media cost factor')}
                            onClick={() => {
                              mutation.reset()
                              setEdit({
                                model: row.model,
                                factor: row.mediaFactor ?? '1',
                              })
                            }}
                          >
                            <Pencil />
                          </Button>
                        </div>
                      )}
                  </td>
                  <td>
                    {row.statementDebit === null
                      ? '—'
                      : money.format(Number(row.statementDebit))}
                  </td>
                  <td>
                    {Number(row.judge) > 0
                      ? money.format(Number(row.judge))
                      : '—'}
                  </td>
                  <td>
                    {!hasCost(row)
                      ? '—'
                      : money.format(Number(row.revenue) - periodCost(row))}
                  </td>
                  <td>
                    {row.estimatedCost !== undefined
                      ? t('Estimate')
                      : row.unknown}
                  </td>
                </tr>
              ))}
            </tbody>
            <tfoot className='border-t font-semibold'>
              <tr>
                <th scope='row' colSpan={3}>
                  {t('Total')}
                </th>
                <td>{money.format(totals.revenue)}</td>
                <td>{money.format(totals.cost)}</td>
                <td>
                  {totals.statementRows > 0
                    ? money.format(totals.statementTotal)
                    : '—'}
                </td>
                <td>—</td>
                <td>
                  {totals.comparableRows > 0
                    ? money.format(totals.comparableRevenue - totals.cost)
                    : '—'}
                </td>
                <td>
                  {totals.partial && t('Partial coverage')}
                  {!totals.partial && totals.estimated && t('Estimate')}
                </td>
              </tr>
            </tfoot>
          </table>
        </div>
      )}
      <Dialog
        open={edit !== undefined}
        onOpenChange={(open) => {
          if (!open && !mutation.isPending) setEdit(undefined)
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('Media cost factor')}</DialogTitle>
          </DialogHeader>
          {edit && (
            <form
              className='space-y-3'
              onSubmit={(event) => {
                event.preventDefault()
                mutation.mutate(edit)
              }}
            >
              <p className='text-muted-foreground text-sm break-all'>
                {edit.model}
              </p>
              <Label htmlFor='media-cost-factor'>
                {t('Media cost factor')}
              </Label>
              <Input
                id='media-cost-factor'
                type='number'
                min='0.00000001'
                max='10000'
                step='0.00000001'
                required
                value={edit.factor}
                onChange={(event) =>
                  setEdit({ ...edit, factor: event.target.value })
                }
              />
              {mutation.isError && (
                <p role='alert' className='text-destructive text-sm'>
                  {t('Could not save media cost factor.')}
                </p>
              )}
              <DialogFooter>
                <Button type='submit' disabled={mutation.isPending}>
                  {t('Save')}
                </Button>
              </DialogFooter>
            </form>
          )}
        </DialogContent>
      </Dialog>
    </section>
  )
}
