import { useQueryClient } from '@tanstack/react-query'
import { type FormEvent, useId, useState } from 'react'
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
import { Field, FieldGroup, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import {
  consoleMigrationRequest,
  downloadMigrationPackage,
  getMigrationHistoryTarget,
  importMigrationAccounts,
  migrationUsersSchema,
  parseMigrationHistoryRange,
  parseMigrationUserIds,
  type MigrationHistoryTarget,
  type MigrationUsers,
} from './api'
import { UserMappingFields } from './UserMappingFields'

type Kind = 'user' | 'log'
type Action = 'export' | 'import'

export function MigrationActions(props: { kind: Kind }) {
  const { t } = useTranslation()
  const [action, setAction] = useState<Action>()
  const root = useAuthStore(
    (state) => state.auth.user?.role === ROLE.SUPER_ADMIN
  )
  if (!root) return null
  return (
    <div className='flex flex-wrap gap-2'>
      <Button size='sm' variant='outline' onClick={() => setAction('export')}>
        {t('Bulk Export')}
      </Button>
      <Button size='sm' variant='outline' onClick={() => setAction('import')}>
        {t('Bulk Import')}
      </Button>
      {action && (
        <MigrationDialog
          kind={props.kind}
          action={action}
          onClose={() => setAction(undefined)}
        />
      )}
    </div>
  )
}

function MigrationDialog(props: {
  kind: Kind
  action: Action
  onClose: () => void
}) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const prefix = useId()
  const [accounts, setAccounts] = useState<{
    preview: MigrationUsers
    raw: string
  }>()
  const [file, setFile] = useState<File>()
  const [explicitTarget, setExplicitTarget] = useState(false)
  const [targetId, setTargetId] = useState('')
  const [target, setTarget] = useState<MigrationHistoryTarget>()
  const [pending, setPending] = useState(false)
  const [error, setError] = useState('')
  const [result, setResult] = useState<string>()
  const exporting = props.action === 'export'
  const history = props.kind === 'log'
  const users = accounts?.preview

  async function checkTarget() {
    setError('')
    setTarget(undefined)
    const ids = parseMigrationUserIds(targetId)
    if (ids.length !== 1 || ids[0] <= 1) {
      setError('migration_invalid')
      return
    }
    setPending(true)
    try {
      setTarget(await getMigrationHistoryTarget(ids[0]))
    } catch (caught) {
      setError(caught instanceof Error ? caught.message : 'migration_failed')
    } finally {
      setPending(false)
    }
  }

  async function loadFile(selected?: File) {
    setError('')
    setAccounts(undefined)
    setFile(undefined)
    if (!selected) return
    if (selected.size > 8 * 1024 * 1024) {
      setError('migration_invalid')
      return
    }
    if (history) {
      setFile(selected)
      return
    }
    setPending(true)
    try {
      const raw = await selected.text()
      const preview = migrationUsersSchema.parse(JSON.parse(raw))
      setAccounts({ preview, raw })
    } catch {
      setError('migration_invalid')
    } finally {
      setPending(false)
    }
  }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setError('')
    const form = new FormData(event.currentTarget)
    setPending(true)
    try {
      if (exporting) {
        const userIDs = parseMigrationUserIds(String(form.get('ids') ?? ''))
        const range = history
          ? parseMigrationHistoryRange(
              String(form.get('start')),
              String(form.get('end'))
            )
          : undefined
        if (!userIDs.length || (history && !range)) {
          throw new Error('migration_invalid')
        }
        const data = await consoleMigrationRequest(
          props.kind,
          'export',
          history ? { user_ids: userIDs, ...range } : { user_ids: userIDs }
        )
        downloadMigrationPackage(props.kind, data)
        props.onClose()
      } else if (history && file) {
        if (explicitTarget && !target) throw new Error('migration_invalid')
        const imported = await consoleMigrationRequest<{
          imported: number
          skipped: number
        }>('log', 'import', file, explicitTarget ? target : undefined)
        setResult(
          `${t('Imported records: {{count}}', { count: imported.imported })} · ${t('Skipped records: {{count}}', { count: imported.skipped })}`
        )
        void queryClient.invalidateQueries({ queryKey: ['logs'] })
        void queryClient.invalidateQueries({ queryKey: ['usage-logs-stats'] })
        void queryClient.invalidateQueries({ queryKey: ['users'] })
      } else if (accounts) {
        const targets = accounts.preview.users.map((user) => {
          const mode = String(form.get(`mode-${user.id}`))
          const create = mode === 'create'
          return {
            source_user_id: user.id,
            target_user_id: Number(form.get(`id-${user.id}`)),
            username: create ? String(form.get(`username-${user.id}`)) : '',
            password: create ? String(form.get(`password-${user.id}`)) : '',
            mode,
            balance: create ? 'copy' : String(form.get(`balance-${user.id}`)),
          }
        })
        const mappings = await importMigrationAccounts(accounts.raw, targets)
        setAccounts(undefined)
        setResult(
          mappings
            .map(
              (mapping) =>
                `#${mapping.source_user_id} → #${mapping.target_user_id}`
            )
            .join(' · ')
        )
        void queryClient.invalidateQueries({ queryKey: ['users'] })
      }
    } catch (caught) {
      setError(caught instanceof Error ? caught.message : 'migration_failed')
    } finally {
      setPending(false)
    }
  }

  let errorText = t('Migration failed. Retry with the same selection.')
  if (error === 'migration_invalid') {
    errorText = t('Invalid migration file or selection.')
  } else if (error === 'migration_conflict') {
    errorText = t(
      'The target account or an imported record conflicts with this selection.'
    )
  } else if (error === 'migration_log_database') {
    errorText = t('History migration requires a relational log database.')
  } else if (error === 'migration_explicit_id_unsupported') {
    errorText = t(
      'This PostgreSQL version cannot reserve IDs. Leave the ID blank when creating users.'
    )
  }

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !pending) props.onClose()
      }}
    >
      <DialogContent
        className='max-h-[90dvh] overflow-y-auto sm:max-w-xl'
        showCloseButton={!pending}
      >
        <DialogHeader>
          <DialogTitle>
            {exporting ? t('Bulk Export') : t('Bulk Import')}
          </DialogTitle>
          <DialogDescription>
            {history ? t('Call Records') : t('Users')}
          </DialogDescription>
        </DialogHeader>
        {result !== undefined ? (
          <>
            <p role='status'>{result}</p>
            <DialogFooter>
              <Button onClick={props.onClose}>{t('Close')}</Button>
            </DialogFooter>
          </>
        ) : (
          <form className='grid gap-4' onSubmit={(event) => void submit(event)}>
            <FieldGroup>
              {exporting ? (
                <>
                  <Field>
                    <FieldLabel htmlFor={`${prefix}-ids`}>
                      {t('User IDs (comma separated)')}
                    </FieldLabel>
                    <Input id={`${prefix}-ids`} name='ids' required />
                  </Field>
                  {history && (
                    <>
                      <Field>
                        <FieldLabel htmlFor={`${prefix}-start`}>
                          {t('Start Time')}
                        </FieldLabel>
                        <Input
                          id={`${prefix}-start`}
                          name='start'
                          type='datetime-local'
                          required
                        />
                      </Field>
                      <Field>
                        <FieldLabel htmlFor={`${prefix}-end`}>
                          {t('End Time')}
                        </FieldLabel>
                        <Input
                          id={`${prefix}-end`}
                          name='end'
                          type='datetime-local'
                          required
                        />
                      </Field>
                    </>
                  )}
                </>
              ) : (
                <>
                  {history && (
                    <Field>
                      <FieldLabel htmlFor={`${prefix}-history-mode`}>
                        {t('History import mode')}
                      </FieldLabel>
                      <NativeSelect
                        id={`${prefix}-history-mode`}
                        value={explicitTarget ? 'target' : 'mapped'}
                        disabled={pending}
                        onChange={(event) => {
                          setExplicitTarget(event.target.value === 'target')
                          setTarget(undefined)
                          setError('')
                        }}
                      >
                        <NativeSelectOption value='mapped'>
                          {t('Use existing account mappings')}
                        </NativeSelectOption>
                        <NativeSelectOption value='target'>
                          {t('Import call history into an existing user')}
                        </NativeSelectOption>
                      </NativeSelect>
                    </Field>
                  )}
                  {history && explicitTarget && (
                    <Field>
                      <FieldLabel htmlFor={`${prefix}-target-id`}>
                        {t('Target user ID')}
                      </FieldLabel>
                      <div className='flex gap-2'>
                        <Input
                          id={`${prefix}-target-id`}
                          type='number'
                          min={2}
                          max={2147483647}
                          value={targetId}
                          disabled={pending}
                          onChange={(event) => {
                            setTargetId(event.target.value)
                            setTarget(undefined)
                            setError('')
                          }}
                        />
                        <Button
                          type='button'
                          variant='outline'
                          disabled={!targetId || pending}
                          onClick={() => void checkTarget()}
                        >
                          {t('Check target user')}
                        </Button>
                      </div>
                      {target && (
                        <p role='status'>
                          #{target.id} · {target.username}
                        </p>
                      )}
                    </Field>
                  )}
                  <Field>
                    <FieldLabel htmlFor={`${prefix}-file`}>
                      {t('Migration file')}
                    </FieldLabel>
                    <Input
                      id={`${prefix}-file`}
                      type='file'
                      accept='.json,application/json'
                      disabled={pending}
                      onChange={(event) =>
                        void loadFile(event.target.files?.[0])
                      }
                    />
                  </Field>
                  {users && (
                    <p className='text-muted-foreground'>
                      {t(
                        'Source names and IDs are hints. Confirm each target before importing.'
                      )}
                    </p>
                  )}
                  {users?.users.map((user) => (
                    <UserMappingFields
                      key={`${users.source}:${user.id}`}
                      user={user}
                    />
                  ))}
                </>
              )}
            </FieldGroup>
            {error && (
              <p role='alert' className='text-destructive'>
                {errorText}
              </p>
            )}
            <DialogFooter>
              <Button
                type='button'
                variant='outline'
                disabled={pending}
                onClick={props.onClose}
              >
                {t('Cancel')}
              </Button>
              <Button
                type='submit'
                disabled={
                  pending ||
                  (!exporting && !file && !users) ||
                  (!exporting && explicitTarget && !target)
                }
              >
                {exporting ? t('Export') : t('Import')}
              </Button>
            </DialogFooter>
          </form>
        )}
      </DialogContent>
    </Dialog>
  )
}
