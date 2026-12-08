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

import { Card } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { formatQuota } from '@/lib/format'

import type { UserWalletData } from '../types'

interface BalanceCardProps {
  user: UserWalletData | null
  loading: boolean
  /** The top-up methods and the form of the chosen one */
  children: ReactNode
}

/** The balance, with the ways to top it up in the same card. */
export function BalanceCard(props: BalanceCardProps) {
  const { t } = useTranslation()

  return (
    <Card
      role='region'
      aria-labelledby='wallet-balance-heading'
      data-card-hover='false'
      className='gap-0 py-0'
    >
      <div className='flex flex-wrap items-end justify-between gap-x-6 gap-y-3 p-4 sm:p-5'>
        <div className='min-w-0'>
          <h3 id='wallet-balance-heading' className='text-base font-semibold'>
            {t('Balance')}
          </h3>
          <p className='text-muted-foreground mt-0.5 text-sm'>
            {t('API requests are charged against this balance.')}
          </p>
        </div>
        {props.loading ? (
          <div className='space-y-2'>
            <Skeleton className='h-9 w-32' />
            <Skeleton className='h-4 w-24 sm:ms-auto' />
          </div>
        ) : (
          <div className='min-w-0 sm:text-end'>
            <p className='truncate text-[28px] leading-9 font-semibold tracking-tight tabular-nums'>
              {formatQuota(props.user?.quota ?? 0)}
            </p>
            <p className='text-muted-foreground mt-1 truncate text-xs tabular-nums'>
              {t('Total Usage')} {formatQuota(props.user?.used_quota ?? 0)}
            </p>
          </div>
        )}
      </div>
      <div className='border-t p-4 sm:p-5'>{props.children}</div>
    </Card>
  )
}
