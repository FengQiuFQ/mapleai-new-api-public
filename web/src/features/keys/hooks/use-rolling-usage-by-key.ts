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

import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

import { useKeyActorScope } from './use-key-actor-scope'

interface Usage24hResponse {
  success: boolean
  data: {
    as_of: number
    window_start: number
    window_end: number
    source: 'stored_consumption_logs'
    items: Array<{ token_id: number; quota: number }>
  }
}

/** An exact rolling 24-hour event window from stored consumption logs.
 * Log ingestion delay is not presented as real-time settlement accounting. */
export function useRollingUsageByKey(
  now: number,
  refreshTrigger: number
): Map<number, number> | null | undefined {
  const actor = useKeyActorScope()
  const query = useQuery({
    queryKey: [
      'keys',
      actor,
      'rolling-24h-usage',
      Math.floor(now / 60000),
      refreshTrigger,
    ],
    queryFn: async ({ signal }) => {
      const response = requireServerSuccess(
        (await api.get<Usage24hResponse>('/api/token/usage-24h', { signal }))
          .data
      )
      return new Map(
        response.data.items.map((row) => [row.token_id, row.quota])
      )
    },
    staleTime: 60000,
    meta: { errorToast: false },
  })
  if (query.isError) return undefined
  return query.data ?? null
}
