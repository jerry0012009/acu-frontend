import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Pencil, Plus, Tags, Trash2 } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import {
  assignUserLabelGroup,
  getUserLabelGroups,
  saveUserLabelGroup,
} from '../api'
import { isUserDeleted } from '../constants'
import type { User } from '../types'

const labelGroupsKey = ['user-label-groups'] as const

export function UserLabelGroupsDialog() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [open, setOpen] = useState(false)
  const [previous, setPrevious] = useState('')
  const [name, setName] = useState('')
  const [deleting, setDeleting] = useState('')
  const groups = useQuery({
    queryKey: labelGroupsKey,
    queryFn: getUserLabelGroups,
    enabled: open,
  })
  const save = useMutation({
    mutationFn: (input: { previous: string; name: string }) =>
      saveUserLabelGroup(input.previous, input.name),
    onSuccess: async () => {
      setName('')
      setPrevious('')
      setDeleting('')
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: labelGroupsKey }),
        queryClient.invalidateQueries({ queryKey: ['users'] }),
      ])
    },
    onError: () => toast.error(t('Failed to save label group')),
  })
  const trimmed = name.trim()
  const duplicate = trimmed !== previous && groups.data?.includes(trimmed)

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        setOpen(next)
        if (!next) {
          setName('')
          setPrevious('')
          setDeleting('')
        }
      }}
    >
      <DialogTrigger render={<Button size='sm' variant='outline' />}>
        <Tags className='size-4' />
        {t('Label groups')}
      </DialogTrigger>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t('Label groups')}</DialogTitle>
          <DialogDescription className='sr-only'>
            {t('Label groups')}
          </DialogDescription>
        </DialogHeader>
        <div className='grid max-h-[45vh] gap-1 overflow-y-auto'>
          {groups.isError && (
            <Button variant='outline' onClick={() => void groups.refetch()}>
              {t('Retry')}
            </Button>
          )}
          {groups.isPending && <span>{t('Loading...')}</span>}
          {groups.data?.map((group) => (
            <div key={group} className='flex min-w-0 items-center gap-1'>
              <span className='min-w-0 flex-1 break-all'>{group}</span>
              <Button
                size='icon-sm'
                variant='ghost'
                title={t('Edit')}
                aria-label={`${t('Edit')}: ${group}`}
                disabled={save.isPending}
                onClick={() => {
                  setPrevious(group)
                  setName(group)
                  setDeleting('')
                }}
              >
                <Pencil className='size-4' />
              </Button>
              <Button
                size='icon-sm'
                variant='ghost'
                title={t('Delete')}
                aria-label={`${t('Delete')}: ${group}`}
                disabled={save.isPending}
                onClick={() => setDeleting(group)}
              >
                <Trash2 className='size-4' />
              </Button>
            </div>
          ))}
        </div>
        {deleting ? (
          <div className='grid gap-2'>
            <p className='break-words'>
              {t('Delete “{{name}}” and clear it from all users?', {
                name: deleting,
              })}
            </p>
            <div className='flex flex-wrap gap-2'>
              <Button variant='outline' onClick={() => setDeleting('')}>
                {t('Cancel')}
              </Button>
              <Button
                variant='destructive'
                disabled={save.isPending}
                onClick={() => save.mutate({ previous: deleting, name: '' })}
              >
                {t('Delete')}
              </Button>
            </div>
          </div>
        ) : (
          <form
            className='grid gap-2'
            onSubmit={(event) => {
              event.preventDefault()
              if (
                groups.isSuccess &&
                trimmed &&
                !duplicate &&
                trimmed !== previous
              ) {
                save.mutate({ previous, name: trimmed })
              }
            }}
          >
            <div className='flex flex-wrap gap-2'>
              <Input
                className='min-w-0 flex-1'
                aria-label={t('Label group name')}
                placeholder={t('Label group name')}
                value={name}
                maxLength={40}
                onChange={(event) => setName(event.target.value)}
              />
              <Button
                type='submit'
                disabled={
                  !groups.isSuccess ||
                  !trimmed ||
                  duplicate ||
                  trimmed === previous ||
                  save.isPending
                }
              >
                {!previous && <Plus className='size-4' />}
                {previous ? t('Save') : t('Add')}
              </Button>
            </div>
            {duplicate && (
              <p className='text-destructive'>
                {t('Label group already exists')}
              </p>
            )}
            {previous && (
              <Button
                type='button'
                variant='ghost'
                className='justify-self-start'
                onClick={() => {
                  setPrevious('')
                  setName('')
                }}
              >
                {t('Cancel')}
              </Button>
            )}
          </form>
        )}
      </DialogContent>
    </Dialog>
  )
}

export function UserLabelGroupCell(props: { user: User; groups?: string[] }) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const role = useAuthStore((s) => s.auth.user?.role ?? 0)
  const assign = useMutation({
    mutationFn: (name: string) => assignUserLabelGroup(props.user.id, name),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ['users'] }),
    onError: () => toast.error(t('Failed to update label group')),
  })
  const label = props.user.label_group ?? ''
  const canEdit =
    !isUserDeleted(props.user) &&
    (role === ROLE.SUPER_ADMIN || role > props.user.role)
  if (!canEdit || !props.groups?.length) {
    return <span className='break-all'>{label || t('No label group')}</span>
  }
  const value = assign.isPending ? assign.variables : label
  return (
    <NativeSelect
      className='max-w-[10rem]'
      aria-label={`${t('Label group')}: ${props.user.username}`}
      value={value}
      disabled={assign.isPending}
      onChange={(event) => assign.mutate(event.target.value)}
    >
      <NativeSelectOption value=''>{t('No label group')}</NativeSelectOption>
      {value && !props.groups.includes(value) && (
        <NativeSelectOption value={value}>{value}</NativeSelectOption>
      )}
      {props.groups.map((name) => (
        <NativeSelectOption key={name} value={name}>
          {name}
        </NativeSelectOption>
      ))}
    </NativeSelect>
  )
}
