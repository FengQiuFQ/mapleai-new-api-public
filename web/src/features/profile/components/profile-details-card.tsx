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
import { Loader2 } from 'lucide-react'
import { useEffect, useState, type FormEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Avatar, AvatarFallback } from '@/components/ui/avatar'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { getUserAvatarFallback } from '@/lib/avatar'
import { handleServerError } from '@/lib/handle-server-error'
import { createServerError } from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import { updateUserProfile } from '../api'
import { getDisplayName } from '../lib'
import type { UserProfile } from '../types'
import { LanguagePreferenceRow } from './language-preference-row'
import { ProfileCard } from './profile-card'

/** The backend refuses longer display names. */
const DISPLAY_NAME_MAX_LENGTH = 20

type ProfileDetailsCardProps = {
  profile: UserProfile
  onProfileUpdate: () => void
}

/** The name shown across the console and the interface language. */
export function ProfileDetailsCard(props: ProfileDetailsCardProps) {
  const { t } = useTranslation()
  const auth = useAuthStore((s) => s.auth)
  const savedName = getDisplayName(props.profile)
  const [name, setName] = useState(savedName)
  const [saving, setSaving] = useState(false)

  useEffect(() => {
    setName(savedName)
  }, [savedName])

  const trimmed = name.trim()
  const unchanged = trimmed === savedName

  const handleSubmit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (!trimmed || unchanged) return
    setSaving(true)
    try {
      const response = await updateUserProfile({ display_name: trimmed })
      if (!response.success) {
        throw createServerError(response, t('Failed to update profile'))
      }
      if (auth.user) {
        auth.setUser({ ...auth.user, display_name: trimmed })
      }
      toast.success(t('Profile updated successfully'))
      props.onProfileUpdate()
    } catch (error) {
      handleServerError(error, t('Failed to update profile'))
    } finally {
      setSaving(false)
    }
  }

  return (
    <ProfileCard
      title={t('Profile details')}
      description={t('The name shown across the console, and its language.')}
    >
      <div className='grid gap-6 sm:grid-cols-[9rem_minmax(0,1fr)]'>
        <div className='flex flex-col items-center gap-2 text-center'>
          <Avatar className='size-20 rounded-2xl after:rounded-2xl'>
            <AvatarFallback className='bg-muted text-foreground rounded-2xl text-2xl font-semibold'>
              {getUserAvatarFallback(props.profile.username || savedName)}
            </AvatarFallback>
          </Avatar>
          <p className='text-muted-foreground text-xs'>
            {t('Your initials stand in for an avatar.')}
          </p>
        </div>
        <div className='min-w-0 space-y-5'>
          <form onSubmit={handleSubmit} className='space-y-2'>
            <Label htmlFor='profile-display-name'>{t('Display name')}</Label>
            <div className='flex flex-wrap gap-2'>
              <Input
                id='profile-display-name'
                value={name}
                maxLength={DISPLAY_NAME_MAX_LENGTH}
                autoComplete='nickname'
                onChange={(event) => setName(event.target.value)}
                className='min-w-48 flex-1'
              />
              <Button type='submit' disabled={saving || !trimmed || unchanged}>
                {saving && <Loader2 className='animate-spin' />}
                {t('Update profile')}
              </Button>
            </div>
          </form>
          <div className='border-t pt-4'>
            <LanguagePreferenceRow
              profile={props.profile}
              onProfileUpdate={props.onProfileUpdate}
            />
          </div>
        </div>
      </div>
    </ProfileCard>
  )
}
