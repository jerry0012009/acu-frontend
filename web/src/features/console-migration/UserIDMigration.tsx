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
  phase: string
  maintenance: boolean
  blockers?: string[]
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
    status.phase !== 'released' &&
    status.phase !== 'blocked'

  const blockerLabels: Record<string, string> = {
    external_acontext: t(
      'This account has Acontext memories that require migration.'
    ),
    external_plugmem: t(
      'This account has PlugMem memories that require migration.'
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
  }

  async function submit(event: FormEvent<HTMLFormElement>, execute: boolean) {
    event.preventDefault()
    if (pending || (execute && !canExecute)) return
    setPending(true)
    setFailed(false)
    try {
      const { data } = await api.post<{
        success: boolean
        data: MigrationStatus
      }>(
        '/api/user/id-migration',
        { old_user_id: Number(oldID), new_user_id: Number(newID), execute },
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
      <Button size='sm' variant='outline' onClick={() => setOpen(true)}>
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
              void submit(event, button?.getAttribute('value') === 'execute')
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
                {status.phase === 'released' && <p>{t('User ID changed.')}</p>}
                {status.phase === 'eligible' && !status.maintenance && (
                  <p>{t('Checks passed. Enter maintenance to continue.')}</p>
                )}
                {status.phase === 'eligible' && status.maintenance && (
                  <p>
                    {t('Checks passed. Confirm the ID change to continue.')}
                  </p>
                )}
                {!['released', 'eligible', 'blocked'].includes(
                  status.phase
                ) && (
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
