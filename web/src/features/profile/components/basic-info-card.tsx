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
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { Avatar, AvatarFallback } from '@/components/ui/avatar'
import { Badge } from '@/components/ui/badge'
import { Skeleton } from '@/components/ui/skeleton'
import { toIntlLocale } from '@/i18n/languages'
import { getUserAvatarFallback } from '@/lib/avatar'
import { formatNumber, formatQuota } from '@/lib/format'
import { getRoleLabel } from '@/lib/roles'

import { getDisplayName } from '../lib'
import type { UserProfile } from '../types'

interface BasicInfoCardProps {
  profile: UserProfile | null
  loading: boolean
}

const ACCOUNT_ENABLED = 1
const ACCOUNT_DISABLED = 2

function AccountSummarySkeleton() {
  const { t } = useTranslation()
  return (
    <div
      role='status'
      aria-label={t('Loading...')}
      className='bg-card rounded-xl border'
    >
      <div className='flex items-center gap-4 p-5'>
        <Skeleton className='size-14 rounded-xl' />
        <div className='space-y-2'>
          <Skeleton className='h-5 w-40' />
          <Skeleton className='h-4 w-56' />
        </div>
      </div>
      <Skeleton className='h-20 rounded-none rounded-b-xl' />
    </div>
  )
}

/** Who the account belongs to and its totals, at the top of the profile. */
export function BasicInfoCard(props: BasicInfoCardProps) {
  const { t, i18n } = useTranslation()
  const profile = props.profile

  if (props.loading) {
    return <AccountSummarySkeleton />
  }
  if (!profile) {
    return (
      <p className='bg-card text-muted-foreground rounded-xl border p-5 text-sm'>
        {t('Failed to load profile')}
      </p>
    )
  }

  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const displayName = getDisplayName(profile)
  const userId = String(profile.id)
  const memberSince =
    profile.created_time > 0
      ? new Intl.DateTimeFormat(locale, { dateStyle: 'medium' }).format(
          new Date(profile.created_time * 1000)
        )
      : '—'

  let statusLabel: string | null = null
  if (profile.status === ACCOUNT_ENABLED) {
    statusLabel = t('Enabled')
  } else if (profile.status === ACCOUNT_DISABLED) {
    statusLabel = t('Disabled')
  }

  const stats: { label: string; value: ReactNode }[] = [
    { label: t('Current Balance'), value: formatQuota(profile.quota) },
    { label: t('Total Usage'), value: formatQuota(profile.used_quota) },
    {
      label: t('API Requests'),
      value: formatNumber(profile.request_count, locale),
    },
    { label: t('Member since'), value: memberSince },
  ]

  return (
    <section
      aria-label={t('Basic Info')}
      className='bg-card overflow-hidden rounded-xl border'
    >
      <div className='flex flex-wrap items-center gap-4 p-5'>
        <Avatar className='size-14 rounded-xl after:rounded-xl'>
          <AvatarFallback className='bg-primary text-primary-foreground rounded-xl text-lg font-semibold'>
            {getUserAvatarFallback(profile.username || displayName)}
          </AvatarFallback>
        </Avatar>
        <div className='min-w-0 flex-1 space-y-1'>
          <div className='flex min-w-0 flex-wrap items-center gap-2'>
            <h2 className='min-w-0 truncate text-lg font-semibold tracking-tight'>
              {displayName}
            </h2>
            <Badge variant='secondary'>{getRoleLabel(profile.role)}</Badge>
            {statusLabel && <Badge variant='outline'>{statusLabel}</Badge>}
          </div>
          <p className='text-muted-foreground flex min-w-0 flex-wrap gap-x-3 text-sm'>
            <span>@{profile.username}</span>
            {profile.email && (
              <span className='min-w-0 truncate'>{profile.email}</span>
            )}
          </p>
        </div>
        <div className='text-muted-foreground flex items-center gap-1 text-xs'>
          <span>{t('User ID')}</span>
          <span className='text-foreground font-mono tabular-nums'>
            {userId}
          </span>
          <CopyButton
            value={userId}
            className='size-6'
            iconClassName='size-3'
            aria-label={t('Copy user ID')}
          />
        </div>
      </div>
      <dl className='bg-border grid grid-cols-2 gap-px border-t sm:grid-cols-4'>
        {stats.map((stat) => (
          <div key={stat.label} className='bg-card px-5 py-4'>
            <dt className='text-muted-foreground text-xs'>{stat.label}</dt>
            <dd className='mt-1 truncate text-base font-semibold tabular-nums'>
              {stat.value}
            </dd>
          </div>
        ))}
      </dl>
    </section>
  )
}
