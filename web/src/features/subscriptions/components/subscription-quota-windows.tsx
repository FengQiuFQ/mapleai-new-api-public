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

import { formatQuota } from '@/lib/format'

import type { SubscriptionPlan, UserSubscription } from '../types'

// Purchased subscriptions supply their own frozen policy and counters.
export function SubscriptionQuotaWindows({
  value,
  usage = false,
}: {
  value: Partial<SubscriptionPlan & UserSubscription>
  usage?: boolean
}) {
  const { t } = useTranslation()
  const windows = [
    {
      label: 'Daily',
      limit: value.daily_limit,
      used: value.daily_used,
      next: value.next_daily_reset_at,
    },
    {
      label: '7 days',
      limit: value.weekly_limit,
      used: value.weekly_used,
      next: value.next_weekly_reset_at,
    },
    {
      label: '30 days',
      limit: value.monthly_limit,
      used: value.monthly_used,
      next: value.next_monthly_reset_at,
    },
  ].filter((window) => (window.limit ?? 0) > 0)
  if (!value.group_name && windows.length === 0) return null
  return (
    <div className='text-muted-foreground mt-2 space-y-1 text-xs'>
      {value.group_name && (
        <p>
          {t('Group')}: {value.group_name}
        </p>
      )}
      {windows.map((window) => (
        <div key={window.label}>
          <span>
            {t(window.label)}:{' '}
            {usage ? `${formatQuota(window.used ?? 0)} / ` : ''}
            {formatQuota(window.limit ?? 0)}
          </span>
          {usage && (window.next ?? 0) > 0 && (
            <span className='ml-2'>
              {t('Next reset')}:{' '}
              {new Date((window.next ?? 0) * 1000).toLocaleString()}
            </span>
          )}
        </div>
      ))}
      {(value.daily_limit ?? 0) > 0 && (
        <p>
          {value.daily_reset_mode === 'anchored_24h'
            ? t('Anchored 24 hours')
            : t('Calendar day')}{' '}
          · {value.window_timezone || 'UTC'}
        </p>
      )}
    </div>
  )
}
