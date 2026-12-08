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

import { getUserLogs } from '@/features/usage-logs/api'
import { LOG_TYPE_ENUM } from '@/features/usage-logs/constants'
import type { UsageLog } from '@/features/usage-logs/data/schema'

/** Query key of the list, for a caller that refreshes it after a top-up */
export const RECENT_TOPUPS_QUERY_KEY = ['wallet', 'recent-topups'] as const

const RECENT_TOPUP_COUNT = 5

/**
 * The account's latest top-up log lines, newest first. A failed load leaves
 * the list empty instead of raising an error: the list is a convenience.
 */
export function useRecentTopups(): UsageLog[] {
  const query = useQuery({
    queryKey: RECENT_TOPUPS_QUERY_KEY,
    queryFn: async () => {
      const response = await getUserLogs({
        type: LOG_TYPE_ENUM.TOPUP,
        p: 1,
        page_size: RECENT_TOPUP_COUNT,
      })
      return (response.data?.items ?? []) as UsageLog[]
    },
    meta: { errorToast: false },
    retry: false,
  })

  return (query.data ?? []).slice(0, RECENT_TOPUP_COUNT)
}
