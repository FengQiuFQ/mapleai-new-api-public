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
import { useTranslation } from 'react-i18next'

import { Skeleton } from '@/components/ui/skeleton'

import type { UserProfile } from '../types'
import { ProfileCard } from './profile-card'
import { NotificationTab } from './tabs/notification-tab'

// ============================================================================
// Profile Settings Card Component
// ============================================================================

interface ProfileSettingsCardProps {
  profile: UserProfile | null
  loading: boolean
  onProfileUpdate: () => void
  quotaRemindEnabled: boolean
  quotaRemindThreshold: number
}

const SKELETON_ROWS = ['method', 'address', 'reminders'] as const

/** How the account is notified, with the form that saves it. */
export function ProfileSettingsCard(props: ProfileSettingsCardProps) {
  const { t } = useTranslation()

  return (
    <ProfileCard
      title={t('Notifications')}
      description={t('Where reminders are sent and which ones you receive.')}
    >
      {props.loading ? (
        <div role='status' aria-label={t('Loading...')} className='space-y-4'>
          {SKELETON_ROWS.map((row) => (
            <Skeleton key={row} className='h-16 w-full' />
          ))}
        </div>
      ) : (
        <NotificationTab
          profile={props.profile}
          onUpdate={props.onProfileUpdate}
          quotaRemindEnabled={props.quotaRemindEnabled}
          quotaRemindThreshold={props.quotaRemindThreshold}
        />
      )}
    </ProfileCard>
  )
}
