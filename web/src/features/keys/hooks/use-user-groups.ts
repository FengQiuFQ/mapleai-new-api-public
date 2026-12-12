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
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { getUserGroups } from '@/lib/api'
import {
  requireServerSuccess,
  translateServerText,
} from '@/lib/server-error-message'

import type { ApiKeyGroupOption } from '../components/api-key-group-combobox'
import { getApiKeyGroupLabel } from '../lib/api-key-group'
import { useKeyActorScope } from './use-key-actor-scope'

const NO_GROUPS: ApiKeyGroupOption[] = []

/**
 * Every group the signed-in user can assign to a key, with its description
 * and billing ratio. Shares its request with the key form.
 */
export function useUserGroupOptions(): ApiKeyGroupOption[] {
  const { t } = useTranslation()
  const actorScope = useKeyActorScope()
  const { data } = useQuery({
    queryKey: ['user-groups', actorScope],
    queryFn: async () => requireServerSuccess(await getUserGroups()),
    staleTime: 0,
  })

  return useMemo(() => {
    if (!data?.data) return NO_GROUPS
    return Object.entries(data.data).map(([group, info]) => ({
      value: group,
      label: getApiKeyGroupLabel(group, t, info.label),
      platform: info.platform,
      order: info.order,
      hidden: info.hidden,
      free_fast_enabled: info.free_fast_enabled,
      free_fast_start_time: info.free_fast_start_time,
      free_fast_end_time: info.free_fast_end_time,
      desc: info.desc ? translateServerText(t, info.desc) : undefined,
      originalRatio: info.original_ratio,
      inherited: info.inherited,
      ratio:
        typeof info.ratio === 'number' || typeof info.ratio === 'string'
          ? info.ratio
          : undefined,
    }))
  }, [data, t])
}
