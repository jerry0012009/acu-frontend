import { useMutation, useQuery } from '@tanstack/react-query'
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
import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

type FinanceJob = {
  id: string
  status: 'generating' | 'ready' | 'failed'
  filename?: string
}

const path = '/api/log/acu-finance-report'

export function FinanceReportExport() {
  const { t } = useTranslation()
  const root = useAuthStore(
    (state) => state.auth.user?.role === ROLE.SUPER_ADMIN
  )
  const id = useId()
  const [open, setOpen] = useState(false)
  const [job, setJob] = useState<FinanceJob>()
  const [invalidRange, setInvalidRange] = useState(false)
  const create = useMutation({
    mutationFn: async (input: {
      scope: string
      start: string
      end: string
    }) => {
      const response = await api.post<{ data: FinanceJob }>(path, input, {
        skipErrorHandler: true,
      })
      return response.data.data
    },
    onSuccess: setJob,
  })
  const status = useQuery({
    queryKey: ['finance-report', job?.id],
    queryFn: async ({ signal }) => {
      const response = await api.get<{ data: FinanceJob }>(
        `${path}/${job?.id}`,
        { signal, skipErrorHandler: true }
      )
      return response.data.data
    },
    initialData: job,
    enabled: root && open && !!job,
    refetchInterval: ({ state }) =>
      state.data?.status === 'generating' && !state.error ? 2000 : false,
    retry: false,
    gcTime: 0,
  })
  const download = useMutation({
    mutationFn: async (report: FinanceJob) => {
      const response = await api.get<Blob>(`${path}/${report.id}`, {
        params: { download: 1 },
        responseType: 'blob',
        skipErrorHandler: true,
      })
      const url = URL.createObjectURL(response.data)
      const anchor = document.createElement('a')
      anchor.href = url
      anchor.download = report.filename ?? 'acu-user-finance.pdf'
      document.body.appendChild(anchor)
      anchor.click()
      anchor.remove()
      window.setTimeout(() => URL.revokeObjectURL(url), 1000)
    },
  })

  if (!root) return null

  const pending =
    create.isPending ||
    (job && !status.isError && status.data?.status === 'generating')
  const ready = !status.isError && status.data?.status === 'ready'
  const error =
    create.isError ||
    status.isError ||
    status.data?.status === 'failed' ||
    download.isError

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const form = new FormData(event.currentTarget)
    const start = String(form.get('start') ?? '')
    const end = String(form.get('end') ?? '')
    if (start && end && start > end) {
      setInvalidRange(true)
      return
    }
    setInvalidRange(false)
    setJob(undefined)
    download.reset()
    create.mutate({ scope: String(form.get('scope') ?? 'all'), start, end })
  }

  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <Button size='sm' variant='outline' onClick={() => setOpen(true)}>
        {t('Finance PDF')}
      </Button>
      <DialogContent className='sm:max-w-md'>
        <DialogHeader>
          <DialogTitle>{t('Finance PDF')}</DialogTitle>
          <DialogDescription>
            {t('Leave dates blank to use all history (UTC+8).')}
          </DialogDescription>
        </DialogHeader>
        <form onSubmit={submit}>
          <FieldGroup>
            <Field>
              <FieldLabel htmlFor={`${id}-scope`}>
                {t('Report scope')}
              </FieldLabel>
              <NativeSelect id={`${id}-scope`} name='scope' defaultValue='all'>
                <NativeSelectOption value='all'>
                  {t('All users')}
                </NativeSelectOption>
                <NativeSelectOption value='enabled'>
                  {t('Enabled users')}
                </NativeSelectOption>
                <NativeSelectOption value='consumed'>
                  {t('Users with consumption')}
                </NativeSelectOption>
              </NativeSelect>
            </Field>
            <div className='grid grid-cols-2 gap-3'>
              <Field>
                <FieldLabel htmlFor={`${id}-start`}>
                  {t('Start date')}
                </FieldLabel>
                <Input id={`${id}-start`} name='start' type='date' />
              </Field>
              <Field>
                <FieldLabel htmlFor={`${id}-end`}>{t('End date')}</FieldLabel>
                <Input id={`${id}-end`} name='end' type='date' />
              </Field>
            </div>
            {invalidRange && (
              <p role='alert' className='text-destructive text-sm'>
                {t('End date cannot be before start date.')}
              </p>
            )}
            {error && (
              <p role='alert' className='text-destructive text-sm'>
                {t(
                  'Finance PDF unavailable. Try again or choose a shorter date range.'
                )}
              </p>
            )}
            {pending && (
              <p role='status' className='text-muted-foreground text-sm'>
                {t('Generating finance PDF…')}
              </p>
            )}
            <DialogFooter>
              <Button type='submit' disabled={pending || download.isPending}>
                {t('Generate PDF')}
              </Button>
              {ready && (
                <Button
                  type='button'
                  variant='outline'
                  disabled={download.isPending}
                  onClick={() => {
                    if (status.data) download.mutate(status.data)
                  }}
                >
                  {t('Download PDF')}
                </Button>
              )}
            </DialogFooter>
          </FieldGroup>
        </form>
      </DialogContent>
    </Dialog>
  )
}
