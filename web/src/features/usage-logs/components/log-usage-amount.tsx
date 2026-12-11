import { useTranslation } from 'react-i18next'

import { formatLogQuota } from '@/lib/format'

import { formatListDecimal } from '../lib/decimal-format'
import type { LogStatistics } from '../types'

export function LogUsageAmount(props: { stats: LogStatistics | undefined }) {
  const { t } = useTranslation()
  const amount = formatListDecimal(props.stats?.user_charge_cny)
  if (amount != null && (props.stats?.migration_estimate_count ?? 0) > 0) {
    return <span title={t('Estimated')}>{`≈¥${amount}`}</span>
  }
  return (
    <span>
      {amount == null ? formatLogQuota(props.stats?.quota ?? 0) : `¥${amount}`}
    </span>
  )
}
