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
import { queryOptions } from '@tanstack/react-query'

import { requireServerSuccess } from '@/lib/server-error-message'

import { getUserQuotaDates } from '../api'
import { DASHBOARD_RANGES, type DashboardRangeId } from '../lib/usage'

export const DASHBOARD_DEFAULT_RANGE: DashboardRangeId = '24h'

/**
 * The signed-in user's own usage rows for a dashboard range, plus the window
 * they cover. Shared by the dashboard and the sidebar balance card.
 */
export function dashboardUsageQueryOptions(rangeId: DashboardRangeId) {
  return queryOptions({
    queryKey: ['dashboard', 'usage', rangeId],
    queryFn: async () => {
      const range =
        DASHBOARD_RANGES.find((item) => item.id === rangeId) ??
        DASHBOARD_RANGES[0]
      const windowEnd = Math.floor(Date.now() / 1000)
      const windowStart = windowEnd - range.seconds
      const midnight = new Date()
      midnight.setHours(0, 0, 0, 0)

      const response = requireServerSuccess(
        await getUserQuotaDates({
          start_timestamp: windowStart,
          end_timestamp: windowEnd,
          default_time: range.stepSeconds >= 86_400 ? 'day' : 'hour',
        })
      )
      return {
        items: response.data ?? [],
        windowStart,
        windowEnd,
        todayStart: Math.floor(midnight.getTime() / 1000),
        stepSeconds: range.stepSeconds,
      }
    },
    staleTime: 60 * 1000,
  })
}
