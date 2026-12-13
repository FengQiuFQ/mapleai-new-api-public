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
import type { LucideIcon } from 'lucide-react'
import type { ReactNode } from 'react'

import { Skeleton } from '@/components/ui/skeleton'

export type DashboardStat = {
  id: string
  icon: LucideIcon
  /** Already translated */
  label: string
  value: ReactNode
  /** Secondary line under the value */
  hint?: ReactNode
  loading?: boolean
}

type DashboardStatGridProps = {
  stats: DashboardStat[]
}

/** Figures of the dashboard in one hairline grid, four to a row on desktop. */
export function DashboardStatGrid(props: DashboardStatGridProps) {
  return (
    <dl className='maple-hairline-grid grid-cols-2 lg:grid-cols-4'>
      {props.stats.map((stat) => (
        <div key={stat.id} className='flex min-w-0 flex-col gap-1.5 p-4 sm:p-5'>
          <span className='text-muted-foreground bg-muted/60 flex size-7 items-center justify-center rounded-md border'>
            <stat.icon className='size-3.5' aria-hidden='true' />
          </span>
          <dt className='text-muted-foreground mt-1 truncate text-xs font-medium tracking-wide uppercase'>
            {stat.label}
          </dt>
          <dd className='min-w-0'>
            {stat.loading ? (
              <Skeleton className='h-8 w-24' />
            ) : (
              <span className='block truncate text-2xl leading-8 font-semibold tracking-tight tabular-nums'>
                {stat.value}
              </span>
            )}
            <span className='text-muted-foreground mt-1 flex min-h-4 flex-wrap gap-x-3 gap-y-1 text-xs wrap-anywhere tabular-nums'>
              {stat.loading ? null : stat.hint}
            </span>
          </dd>
        </div>
      ))}
    </dl>
  )
}
