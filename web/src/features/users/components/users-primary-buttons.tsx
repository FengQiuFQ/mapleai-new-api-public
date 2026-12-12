/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { Plus, Users } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { UserPricingGroupsDrawer } from './user-pricing-groups-drawer'
import { useUsers } from './users-provider'

export function UsersPrimaryButtons() {
  const { t } = useTranslation()
  const { setOpen, setCurrentRow } = useUsers()
  const [pricingOpen, setPricingOpen] = useState(false)
  const pricingAdmin = useAuthStore(
    (state) =>
      (state.auth.user?.role ?? 0) >= ROLE.ADMIN &&
      (state.auth.user?.subsite_id ?? 0) === 0
  )

  const handleCreate = () => {
    setCurrentRow(null)
    setOpen('create')
  }

  return (
    <div className='flex gap-2'>
      {pricingAdmin && (
        <Button
          size='sm'
          variant='outline'
          onClick={() => setPricingOpen(true)}
        >
          <Users />
          {t('User Group')}
        </Button>
      )}
      {pricingAdmin && pricingOpen && (
        <UserPricingGroupsDrawer onClose={() => setPricingOpen(false)} />
      )}
      <Button size='sm' onClick={handleCreate}>
        <Plus className='h-4 w-4' />
        {t('Add User')}
      </Button>
    </div>
  )
}
