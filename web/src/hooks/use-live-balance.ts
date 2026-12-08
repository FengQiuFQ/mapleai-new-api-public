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
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useEffect } from 'react'

import { getSelf } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import type { BalanceSyncState } from './use-balance-sync-indicator'

/** Prefix for all account balance queries; invalidate it after a top-up. */
export const SELF_BALANCE_QUERY_KEY = ['user', 'self', 'balance'] as const

/** How often the balance is re-read while the console is open. */
const BALANCE_REFRESH_MS = 60 * 1000

type SelfBalance = { quota?: number; used_quota?: number }

type LiveBalance = { quota: number; syncState: BalanceSyncState }

/**
 * Keeps the balance shown in the console chrome current: re-reads the account
 * every minute in the foreground, and writes a changed balance into the session.
 * Failed refreshes keep the last confirmed figures and expose their real state.
 */
export function useLiveBalance(): LiveBalance {
  const queryClient = useQueryClient()
  const user = useAuthStore((s) => s.auth.user)
  const setUser = useAuthStore((s) => s.auth.setUser)
  const balance = useQuery({
    queryKey: [...SELF_BALANCE_QUERY_KEY, user?.id],
    enabled: user != null,
    queryFn: async (): Promise<SelfBalance> => {
      const response = requireServerSuccess(await getSelf())
      return response.data as SelfBalance
    },
    refetchInterval: BALANCE_REFRESH_MS,
    refetchIntervalInBackground: false,
    meta: { errorToast: false },
  })

  const quota = balance.data?.quota
  const usedQuota = balance.data?.used_quota
  useEffect(() => {
    if (!user || quota == null) return
    // Several chrome consumers share this query. Compare at dispatch so only
    // the first one applies a result or refreshes the matching usage cache.
    const currentUser = useAuthStore.getState().auth.user
    if (!currentUser || currentUser.id !== user.id) return
    const nextUsedQuota = usedQuota ?? currentUser.used_quota
    if (
      currentUser.quota === quota &&
      currentUser.used_quota === nextUsedQuota
    ) {
      return
    }
    const spendingChanged =
      currentUser.used_quota != null &&
      usedQuota != null &&
      currentUser.used_quota !== usedQuota
    setUser({ ...currentUser, quota, used_quota: nextUsedQuota })
    if (spendingChanged) {
      void queryClient.invalidateQueries({ queryKey: ['dashboard', 'usage'] })
    }
  }, [quota, usedQuota, user, setUser, queryClient])

  let syncState: BalanceSyncState = 'fresh'
  if (balance.isFetching) syncState = 'loading'
  else if (balance.isError) syncState = 'failed'

  return { quota: user?.quota ?? 0, syncState }
}
