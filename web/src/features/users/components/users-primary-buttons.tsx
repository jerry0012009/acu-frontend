import { Plus } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { MigrationActions } from '@/features/console-migration/MigrationActions'
import { UserIDMigration } from '@/features/console-migration/UserIDMigration'

import { UserLabelGroupsDialog } from './user-label-groups'
import { useUsers } from './users-provider'

export function UsersPrimaryButtons() {
  const { t } = useTranslation()
  const { setOpen, setCurrentRow, triggerRefresh } = useUsers()

  const handleCreate = () => {
    setCurrentRow(null)
    setOpen('create')
  }

  return (
    <div className='flex flex-wrap gap-2'>
      <UserLabelGroupsDialog />
      <MigrationActions kind='user' />
      <UserIDMigration onComplete={triggerRefresh} />
      <Button size='sm' onClick={handleCreate}>
        <Plus className='h-4 w-4' />
        {t('Add User')}
      </Button>
    </div>
  )
}
