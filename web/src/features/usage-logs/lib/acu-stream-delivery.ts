import type { TFunction } from 'i18next'

import type { LogOtherData } from '../types'

export function streamDeliveryMessage(
  other: LogOtherData | null,
  t: TFunction
) {
  const delivery =
    other?.acu_log_delivery?.stream_delivery ??
    other?.acu_cost_breakdown?.stream_delivery
  switch (delivery?.status) {
    case 'client_cancelled_after_output':
      return [
        t('Disconnected after output'),
        t(
          'The answer started streaming, but the connection was interrupted before it finished. Please try again.'
        ),
      ]
    case 'client_cancelled_before_output':
      return [
        t('Disconnected before output'),
        t('The connection closed before the answer started. Please try again.'),
      ]
    case 'upstream_failed_before_output':
      return [
        t('Failed before output'),
        t('The model service could not start the answer. Please try again.'),
      ]
    case 'upstream_incomplete_after_output':
      return [
        t('Upstream stream interrupted'),
        t(
          'The model service stopped sending the answer before it finished. Please try again.'
        ),
      ]
    case 'explicit_user_stop':
      return [
        t('Stopped by user'),
        t(
          'You stopped this request. Send it again if you still need an answer.'
        ),
      ]
    case 'completed':
      return undefined
    default:
      if (String(other?.status_code) === '499') {
        return [
          t('Connection closed'),
          t(
            'The connection closed. This record does not show whether the answer had started. Please try again if you still need an answer.'
          ),
        ]
      }
  }
}
