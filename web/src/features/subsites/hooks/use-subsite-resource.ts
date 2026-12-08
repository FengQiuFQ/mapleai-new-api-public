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

import { useAuthStore } from '@/stores/auth-store'

import { subsiteRead } from '../api'

export function useSubsiteQueryScope() {
  const userID = useAuthStore((state) => state.auth.user?.id)
  const sessionID = useAuthStore((state) => state.auth.session?.sid)
  const role = useAuthStore((state) => state.auth.user?.role)
  const subsiteID = useAuthStore((state) => state.auth.user?.subsite_id)
  return [userID, sessionID, role, subsiteID] as const
}

export function useSubsiteResource<T>(path: string) {
  const scope = useSubsiteQueryScope()
  return useQuery({
    queryKey: ['subsites', ...scope, path],
    queryFn: ({ signal }) => subsiteRead<T>(path, signal),
    retry: false,
  })
}
