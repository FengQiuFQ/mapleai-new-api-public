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
import { useInfiniteQuery } from '@tanstack/react-query'

import { useAuthStore } from '@/stores/auth-store'

import { getInvoices, INVOICE_QUERY_KEY } from './api'

export function useInvoiceHistory(admin: boolean, enabled = true) {
  const userId = useAuthStore((state) => state.auth.user?.id)
  const sessionId = useAuthStore((state) => state.auth.session?.sid)
  const actor = useAuthStore(
    (state) => `${state.auth.user?.role}:${state.auth.user?.subsite_id}`
  )
  const query = useInfiniteQuery({
    queryKey: [
      ...INVOICE_QUERY_KEY,
      userId,
      sessionId,
      actor,
      admin ? 'admin' : 'self',
    ],
    initialPageParam: 0,
    queryFn: ({ signal, pageParam }) => getInvoices(admin, signal, pageParam),
    getNextPageParam: (last) =>
      last.length === 100 ? last.at(-1)?.id : undefined,
    enabled,
  })
  return { ...query, invoices: query.data?.pages.flat() }
}
