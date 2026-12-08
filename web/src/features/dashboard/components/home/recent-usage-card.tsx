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
import { useQuery } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { ArrowRight } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Skeleton } from '@/components/ui/skeleton'
import { getUserLogs } from '@/features/usage-logs/api'
import { LOG_TYPE_ENUM } from '@/features/usage-logs/constants'
import type { UsageLog } from '@/features/usage-logs/data/schema'
import { toIntlLocale } from '@/i18n/languages'
import { formatQuotaWithCurrency } from '@/lib/currency'
import { formatNumber, formatTimestampToDate } from '@/lib/format'

const RECENT_REQUESTS = 6
const SKELETON_ROWS = ['first', 'second', 'third'] as const

/** The account's latest billed requests, newest first. */
export function RecentUsageCard() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)

  const logsQuery = useQuery({
    queryKey: ['dashboard', 'recent-usage'],
    queryFn: async () => {
      const response = await getUserLogs({
        p: 1,
        page_size: RECENT_REQUESTS,
        type: LOG_TYPE_ENUM.CONSUME,
      })
      return (response.data?.items ?? []) as UsageLog[]
    },
    staleTime: 60_000,
  })
  const logs = logsQuery.data ?? []

  return (
    <section className='bg-card overflow-hidden rounded-xl border'>
      <header className='flex items-center justify-between gap-3 border-b px-4 py-3.5 sm:px-5'>
        <h3 className='text-muted-foreground text-xs font-medium tracking-wide uppercase'>
          {t('Recent usage')}
        </h3>
        <Link
          to='/usage-logs'
          className='text-muted-foreground hover:text-foreground inline-flex items-center gap-1 text-xs transition-colors'
        >
          {t('View usage logs')}
          <ArrowRight className='size-3.5' aria-hidden='true' />
        </Link>
      </header>

      {logsQuery.isLoading && (
        <div className='grid gap-3 px-4 py-4 sm:px-5'>
          {SKELETON_ROWS.map((row) => (
            <Skeleton key={row} className='h-9 w-full' />
          ))}
        </div>
      )}

      {!logsQuery.isLoading && logs.length === 0 && (
        <p className='text-muted-foreground px-4 py-10 text-center text-sm sm:px-5'>
          {t('No usage in this period yet.')}
        </p>
      )}

      {logs.length > 0 && (
        <ul className='divide-y'>
          {logs.map((log) => (
            <li
              key={log.id}
              className='flex items-center justify-between gap-4 px-4 py-2.5 sm:px-5'
            >
              <div className='min-w-0'>
                <p
                  className='truncate font-mono text-[13px] font-medium'
                  title={log.model_name}
                >
                  {log.model_name || t('Unknown')}
                </p>
                <p className='text-muted-foreground text-xs tabular-nums'>
                  {formatTimestampToDate(log.created_at)}
                </p>
              </div>
              <div className='shrink-0 text-end'>
                <p className='text-sm font-semibold tabular-nums'>
                  {formatQuotaWithCurrency(log.quota)}
                </p>
                <p className='text-muted-foreground text-xs tabular-nums'>
                  {t('{{count}} tokens', {
                    count: formatNumber(
                      log.prompt_tokens + log.completion_tokens,
                      locale
                    ),
                  })}
                </p>
              </div>
            </li>
          ))}
        </ul>
      )}
    </section>
  )
}
