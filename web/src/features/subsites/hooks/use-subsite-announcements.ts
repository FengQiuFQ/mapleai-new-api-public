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
import { useCallback, useRef, useState } from 'react'

import { api } from '@/lib/api'
import {
  getServerErrorMessage,
  requireServerSuccess,
} from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import type { ContentPage, UserAnnouncement } from '../content/types'
import { useOperationLifetime } from './use-operation-lifetime'
import { useSubsiteQueryScope } from './use-subsite-resource'

export const SUBSITE_ANNOUNCEMENTS_PATH = '/api/user/subsite-announcements'

export function useUserSubsiteAnnouncements(page = 1) {
  const scope = useSubsiteQueryScope()
  const enabled = useAuthStore(
    (state) => (state.auth.user?.subsite_id ?? 0) > 0
  )
  const query = useQuery({
    queryKey: ['user-subsite-announcements', ...scope, 'list', page],
    queryFn: async ({ signal }) =>
      requireServerSuccess(
        (
          await api.get<{
            success: boolean
            data: ContentPage<UserAnnouncement>
          }>(SUBSITE_ANNOUNCEMENTS_PATH, {
            params: { p: page, page_size: 20 },
            signal,
          })
        ).data
      ).data,
    enabled,
    retry: false,
    meta: { errorToast: false },
  })
  return { ...query, enabled }
}

export function useSubsiteAnnouncementRead() {
  const client = useQueryClient()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [errorID, setErrorID] = useState(0)
  const request = useRef<AbortController | null>(null)
  const cancel = useCallback(() => request.current?.abort(), [])
  const lifetime = useOperationLifetime(cancel)
  const markRead = async (id: number) => {
    if (request.current) return null
    const controller = new AbortController()
    request.current = controller
    const current = lifetime.capture()
    setBusy(true)
    setError('')
    setErrorID(id)
    try {
      const response = await api.post<{
        success: boolean
        data: { id: number; read_at: string }
      }>(`${SUBSITE_ANNOUNCEMENTS_PATH}/${id}/read`, undefined, {
        signal: controller.signal,
      })
      const receipt = requireServerSuccess(response.data).data
      if (!current()) return null
      void client.invalidateQueries({
        queryKey: ['user-subsite-announcements'],
      })
      return receipt
    } catch (failure) {
      if (current()) setError(getServerErrorMessage(failure))
      return null
    } finally {
      request.current = null
      if (lifetime.mounted.current) setBusy(false)
    }
  }
  return { markRead, busy, error, errorID }
}
