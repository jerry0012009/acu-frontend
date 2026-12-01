import { useTranslation } from 'react-i18next'

import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'

import type {
  SupplierPeriodCost,
  SupplierUserCharge,
} from '../lib/acu-supplier-attribution'

type Props = {
  days: 7 | 30
  costs?: SupplierPeriodCost[]
  charges?: SupplierUserCharge[]
  money: Intl.NumberFormat
  onClose: () => void
}

export function ACUSupplierUnassigned(props: Props) {
  const { t } = useTranslation()
  const costs = (props.costs ?? []).filter(
    (row) =>
      Number(row.costCny) ||
      Number(row.mediaChargeCny) ||
      Number(row.incomplete)
  )
  const charges = props.charges ?? []
  const kindLabels = {
    model: t('Model'),
    private: 'Private ACU',
    judge: 'Judge',
    probe: t('Probe'),
    image: t('Image'),
    video: t('Video'),
  }
  const reason = (row: SupplierPeriodCost) => {
    if (row.channelId) return t('Channel has no supplier binding')
    if (row.endpoint) return t('Endpoint has no unique supplier binding')
    if (row.source === 'failed_attempt') {
      return t('Billed attempts lack a unique supplier')
    }
    return t('No recorded channel or unique supplier')
  }
  const money = (value?: string) =>
    value === undefined ? '—' : props.money.format(Number(value))
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) props.onClose()
      }}
    >
      <DialogContent className='max-h-[85dvh] min-w-0 overflow-y-auto sm:max-w-5xl'>
        <DialogHeader>
          <DialogTitle>{t('Without a supplier binding')}</DialogTitle>
          <DialogDescription>
            {props.days === 7 ? t('Last 7 days') : t('Last 30 days')} ·{' '}
            {t('Completed UTC days')}
          </DialogDescription>
        </DialogHeader>
        {(!props.costs || !props.charges) && (
          <p role='status'>{t('Some totals are not available yet.')}</p>
        )}
        {props.costs && props.charges && !costs.length && !charges.length && (
          <p>{t('No records')}</p>
        )}
        {(costs.length > 0 || charges.length > 0) && (
          <div className='overflow-x-auto'>
            <table className='w-full min-w-[640px] text-left text-sm [&_td]:p-2 [&_th]:p-2'>
              <thead className='bg-muted/50'>
                <tr>
                  <th scope='col'>{t('Source')}</th>
                  <th scope='col'>{t('Execution Profile')}</th>
                  <th scope='col'>{t('Reason')}</th>
                  <th scope='col'>{t('ACU user charges')}</th>
                  <th scope='col'>
                    {t('Period supplier cost incl. estimates')}
                  </th>
                </tr>
              </thead>
              <tbody className='divide-y'>
                {costs.map((row) => (
                  <tr
                    key={JSON.stringify([
                      row.kind,
                      row.channelId,
                      row.endpoint,
                      row.model,
                      row.profileId,
                      row.provider,
                      row.source,
                    ])}
                  >
                    <td>
                      {row.source === 'failed_attempt'
                        ? t('Billed failed attempt')
                        : kindLabels[row.kind]}
                      {row.model && (
                        <div className='break-all'>{row.model}</div>
                      )}
                    </td>
                    <td className='max-w-56 break-all'>
                      {row.profileId || t('Profile not recorded')}
                      {(row.channelId || row.provider || row.endpoint) && (
                        <div className='text-muted-foreground text-xs'>
                          {row.channelId || row.provider || row.endpoint}
                        </div>
                      )}
                    </td>
                    <td>{reason(row)}</td>
                    <td className='tabular-nums'>
                      {props.charges ? money(row.mediaChargeCny) : '—'}
                    </td>
                    <td className='tabular-nums'>
                      {money(row.costCny)}
                      {Number(row.incomplete) > 0 && (
                        <div className='text-muted-foreground text-xs'>
                          {t('Incomplete cost records: {{count}}', {
                            count: Number(row.incomplete),
                          })}
                        </div>
                      )}
                    </td>
                  </tr>
                ))}
                {charges.map((row) => (
                  <tr key={`charge:${row.channelId}`}>
                    <td>{t('ACU user charges')}</td>
                    <td className='break-all'>{row.channelId || '—'}</td>
                    <td>
                      {row.channelId
                        ? t('Channel has no supplier binding')
                        : t('No recorded channel or unique supplier')}
                    </td>
                    <td className='tabular-nums'>{money(row.chargeCny)}</td>
                    <td>—</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </DialogContent>
    </Dialog>
  )
}
