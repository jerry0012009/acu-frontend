import { useTranslation } from 'react-i18next'

import { SectionPageLayout } from '@/components/layout'
import { TableId } from '@/components/table-id'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'

import { UsersDeleteDialog } from './components/users-delete-dialog'
import { UsersMutateDrawer } from './components/users-mutate-drawer'
import { UsersPrimaryButtons } from './components/users-primary-buttons'
import { UsersProvider, useUsers } from './components/users-provider'
import { UsersTable } from './components/users-table'

function UsersContent() {
  const { t } = useTranslation()
  const { open, setOpen, currentRow } = useUsers()

  return (
    <>
      <SectionPageLayout fixedContent>
        <SectionPageLayout.Title>{t('Users')}</SectionPageLayout.Title>
        <SectionPageLayout.Actions>
          <UsersPrimaryButtons />
        </SectionPageLayout.Actions>
        <SectionPageLayout.Content>
          <UsersTable />
        </SectionPageLayout.Content>
      </SectionPageLayout>

      <UsersMutateDrawer
        open={open === 'create' || open === 'update'}
        onOpenChange={(isOpen) => !isOpen && setOpen(null)}
        currentRow={open === 'update' ? currentRow || undefined : undefined}
      />
      <UsersDeleteDialog />
      <Dialog
        open={open === 'view-id'}
        onOpenChange={(isOpen) => !isOpen && setOpen(null)}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('User ID')}</DialogTitle>
            <DialogDescription>{currentRow?.username}</DialogDescription>
          </DialogHeader>
          {open === 'view-id' && currentRow && (
            <TableId value={currentRow.id} />
          )}
        </DialogContent>
      </Dialog>
    </>
  )
}

export function Users() {
  return (
    <UsersProvider>
      <UsersContent />
    </UsersProvider>
  )
}
