import { type FormEvent, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Field, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

interface MigrationStatus {
  operation_id?: string
  old_user_id?: number
  new_user_id?: number
  phase: string
  maintenance: boolean
  blockers?: string[]
  can_abort?: boolean
}

export function UserIDMigration(props: { onComplete: () => void }) {
  const { t } = useTranslation()
  const root = useAuthStore(
    (state) => state.auth.user?.role === ROLE.SUPER_ADMIN
  )
  const [open, setOpen] = useState(false)
  const [oldID, setOldID] = useState('')
  const [newID, setNewID] = useState('')
  const [status, setStatus] = useState<MigrationStatus>()
  const [failed, setFailed] = useState(false)
  const [pending, setPending] = useState(false)
  const canExecute =
    status?.maintenance &&
    status.operation_id &&
    !['released', 'aborted', 'abort_pending', 'planned'].includes(
      status.phase
    ) &&
    (status.phase !== 'blocked' || Boolean(status.can_abort))
  const abortOperationID = status?.can_abort ? status.operation_id : undefined

  const blockerLabels: Record<string, string> = {
    external_acontext: t(
      'This account has Acontext memories that require migration.'
    ),
    external_plugmem: t(
      'This account has PlugMem memories that require migration.'
    ),
    external_history_evidence_required: t(
      'Verify the external account history for this operation, then check again.'
    ),
    external_window_evidence_required: t(
      'Verify external ownership and pending work for this maintenance window, then check again.'
    ),
    source_unavailable: t('Select an existing regular user.'),
    target_in_use: t('The target ID is already in use or reserved.'),
    identity_reserved: t('The target ID is already in use or reserved.'),
    unsupported_storage: t(
      'This database configuration does not support user ID changes.'
    ),
    pending_console_work: t('Wait for the user’s tasks and bills to settle.'),
    pending_console_payments: t(
      'Wait for the user’s tasks and bills to settle.'
    ),
    active_passkey: t(
      'Verify another sign-in method, then remove this passkey before changing the ID.'
    ),
    writer_cutover_required: t(
      'Complete the writer cutover before changing the ID.'
    ),
  }

  async function openDialog() {
    setOpen(true)
    setPending(true)
    setFailed(false)
    try {
      const { data } = await api.post<{
        success: boolean
        data: MigrationStatus
      }>(
        '/api/user/id-migration',
        { find_active: true },
        { skipErrorHandler: true, skipBusinessError: true }
      )
      if (!data.success) throw new Error('id migration lookup failed')
      if (data.data.old_user_id && data.data.new_user_id) {
        setOldID(String(data.data.old_user_id))
        setNewID(String(data.data.new_user_id))
        setStatus(data.data)
      } else {
        setStatus(undefined)
      }
    } catch {
      setFailed(true)
    } finally {
      setPending(false)
    }
  }

  async function submit(
    event: FormEvent<HTMLFormElement>,
    action: string | null | undefined
  ) {
    event.preventDefault()
    const execute = action === 'execute'
    if (pending || (execute && !canExecute)) return
    if (action === 'abort' && !abortOperationID) return
    setPending(true)
    setFailed(false)
    try {
      const { data } = await api.post<{
        success: boolean
        data: MigrationStatus
      }>(
        '/api/user/id-migration',
        {
          old_user_id: Number(oldID),
          new_user_id: Number(newID),
          execute,
          operation_id: execute ? status?.operation_id : undefined,
          abort_operation_id: action === 'abort' ? abortOperationID : undefined,
        },
        { skipErrorHandler: true, skipBusinessError: true }
      )
      if (!data.success) throw new Error('id migration failed')
      setStatus(data.data)
      if (data.data.phase === 'released') props.onComplete()
    } catch {
      setFailed(true)
    } finally {
      setPending(false)
    }
  }

  if (!root) return null
  return (
    <>
      <Button size='sm' variant='outline' onClick={() => void openDialog()}>
        {t('Change User ID')}
      </Button>
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('Change User ID')}</DialogTitle>
            <DialogDescription>
              {t(
                'Check both IDs before entering maintenance. The user must sign in again after the change.'
              )}
            </DialogDescription>
          </DialogHeader>
          <form
            className='space-y-4'
            onSubmit={(event) => {
              const button = (event.nativeEvent as SubmitEvent).submitter
              void submit(event, button?.getAttribute('value'))
            }}
          >
            <Field>
              <FieldLabel htmlFor='console-move-old'>
                {t('Source user ID')}
              </FieldLabel>
              <Input
                id='console-move-old'
                type='number'
                min={2}
                max={2147483647}
                required
                readOnly={Boolean(
                  status?.old_user_id &&
                  !['released', 'aborted'].includes(status.phase)
                )}
                disabled={pending}
                value={oldID}
                onChange={(event) => {
                  setOldID(event.target.value)
                  setStatus(undefined)
                  setFailed(false)
                }}
              />
            </Field>
            <Field>
              <FieldLabel htmlFor='console-move-new'>
                {t('Target user ID')}
              </FieldLabel>
              <Input
                id='console-move-new'
                type='number'
                min={2}
                max={2147483646}
                required
                readOnly={Boolean(
                  status?.new_user_id &&
                  !['released', 'aborted'].includes(status.phase)
                )}
                disabled={pending}
                value={newID}
                onChange={(event) => {
                  setNewID(event.target.value)
                  setStatus(undefined)
                  setFailed(false)
                }}
              />
            </Field>
            {failed && (
              <p role='alert'>
                {t(
                  'Could not check or advance the ID change. Check the same IDs to retry.'
                )}
              </p>
            )}
            {status && (
              <div role='status'>
                {status.operation_id && (
                  <p className='break-all'>
                    {t('Operation ID')}: <code>{status.operation_id}</code>
                  </p>
                )}
                {status.phase === 'released' && <p>{t('User ID changed.')}</p>}
                {status.phase === 'eligible' && !status.maintenance && (
                  <p>{t('Checks passed. Enter maintenance to continue.')}</p>
                )}
                {status.phase === 'eligible' && status.maintenance && (
                  <p>
                    {t('Checks passed. Confirm the ID change to continue.')}
                  </p>
                )}
                {status.phase === 'aborted' && (
                  <p>{t('ID change canceled. The original ID is retained.')}</p>
                )}
                {status.phase === 'abort_pending' && (
                  <p>{t('Cancellation is pending. Retry to confirm it.')}</p>
                )}
                {status.phase === 'router_applied' && (
                  <p>
                    {t('Router applied the change. Continue to finish it.')}
                  </p>
                )}
                {![
                  'released',
                  'eligible',
                  'blocked',
                  'planned',
                  'aborted',
                  'abort_pending',
                  'router_applied',
                ].includes(status.phase) && (
                  <p>
                    {t('The ID change is pending. Retry with the same IDs.')}
                  </p>
                )}
                {status.blockers?.map((blocker) => (
                  <p key={blocker}>
                    {blockerLabels[blocker] ??
                      t('The Router must finish pending work ({{reason}}).', {
                        reason: blocker,
                      })}
                  </p>
                ))}
              </div>
            )}
            <DialogFooter>
              <Button type='submit' variant='outline' disabled={pending}>
                {t('Check IDs')}
              </Button>
              {abortOperationID && (
                <Button
                  type='submit'
                  value='abort'
                  variant='outline'
                  disabled={pending}
                >
                  {t('Cancel ID Change')}
                </Button>
              )}
              {canExecute && (
                <Button type='submit' value='execute' disabled={pending}>
                  {t('Change User ID')}
                </Button>
              )}
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </>
  )
}
