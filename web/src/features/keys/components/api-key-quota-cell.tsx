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

import { Progress } from '@/components/ui/progress'
import { Skeleton } from '@/components/ui/skeleton'
import { formatQuotaWithCurrency } from '@/lib/currency'
import { cn } from '@/lib/utils'
import { useSystemConfigStore } from '@/stores/system-config-store'

import { QUOTA_WARNING_RATIO } from '../constants'
import type { ApiKey } from '../types'

type ApiKeyQuotaCellProps = {
  apiKey: ApiKey
  /**
   * Quota observed in the last rolling 24 hours. `null` while it loads; `undefined` when
   * the site does not provide it, in which case the line is left out.
   */
  todayQuota?: number | null
}

/**
 * What a key has spent in the last 24 hours and in total, and, when it has a quota, how much
 * of it is gone as a thin bar.
 */
export function ApiKeyQuotaCell(props: ApiKeyQuotaCellProps) {
  const { t } = useTranslation()
  // Amounts follow the site currency; re-render when it changes.
  useSystemConfigStore((state) => state.config.currency)
  const used = props.apiKey.used_quota
  const limit = used + props.apiKey.remain_quota
  const hasLimit = !props.apiKey.unlimited_quota && limit > 0
  const usedShare = hasLimit ? Math.min(1, Math.max(0, used / limit)) : 0
  const isExhausted = hasLimit && props.apiKey.remain_quota <= 0
  const isNearLimit = !isExhausted && usedShare >= QUOTA_WARNING_RATIO

  let todayValue: ReactNode = null
  if (props.todayQuota === null) {
    todayValue = <Skeleton className='h-3.5 w-14' />
  } else if (typeof props.todayQuota === 'number') {
    todayValue = formatQuotaWithCurrency(props.todayQuota)
  }

  return (
    <div
      data-slot='api-key-usage'
      className='flex w-full min-w-0 flex-col gap-0.5 text-sm'
    >
      {props.todayQuota !== undefined && (
        <UsageLine label={t('Last 24 hours')}>{todayValue}</UsageLine>
      )}
      <UsageLine label={t('Total')}>{formatQuotaWithCurrency(used)}</UsageLine>
      {hasLimit && (
        <div className='mt-1 flex min-w-0 flex-col gap-1'>
          <span
            data-table-text='secondary'
            className={cn(
              'truncate text-xs tabular-nums',
              isExhausted && 'text-destructive',
              isNearLimit && 'text-warning',
              !isExhausted && !isNearLimit && 'text-muted-foreground'
            )}
          >
            {formatQuotaWithCurrency(used)} / {formatQuotaWithCurrency(limit)}
          </span>
          <Progress
            value={Math.round(usedShare * 100)}
            aria-label={t('Quota used')}
            className={cn(
              'gap-0',
              isExhausted &&
                '[&_[data-slot=progress-indicator]]:bg-destructive',
              isNearLimit && '[&_[data-slot=progress-indicator]]:bg-warning',
              !isExhausted &&
                !isNearLimit &&
                '[&_[data-slot=progress-indicator]]:bg-muted-foreground'
            )}
          />
        </div>
      )}
    </div>
  )
}

/** One labelled amount, e.g. "Last 24 hours $1.20". */
function UsageLine(props: { label: string; children: ReactNode }) {
  return (
    <div className='flex min-w-0 items-center gap-1.5'>
      <span
        data-table-text='secondary'
        className='text-muted-foreground shrink-0 text-xs font-normal'
      >
        {props.label}
      </span>
      <div className='min-w-0 truncate font-medium tabular-nums'>
        {props.children}
      </div>
    </div>
  )
}
