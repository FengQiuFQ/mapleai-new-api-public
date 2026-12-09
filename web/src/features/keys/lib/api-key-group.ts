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
import type { TFunction } from 'i18next'

import { translateServerText } from '@/lib/server-error-message'

import type { ApiKeyGroupOption } from '../components/api-key-group-combobox'
import type { ApiKey, ApiKeyFormData } from '../types'

/** Group value that lets the gateway pick a group for each request. */
export const AUTO_GROUP = 'auto'

/**
 * Display name of a key's group. An empty group means the key follows the
 * owner's own group; `auto` is shown under its product name.
 */
export function getApiKeyGroupLabel(
  group: string,
  t: TFunction,
  configuredLabel?: string
): string {
  if (
    configuredLabel &&
    (group !== AUTO_GROUP || configuredLabel.toLowerCase() !== AUTO_GROUP)
  ) {
    return configuredLabel
  }
  if (!group) return t('User Group')
  if (group === AUTO_GROUP) return t('Auto')
  return group
}

/** Existing keys retain their current route's display without offering it for selection. */
export function getStoredApiKeyGroupOption(
  apiKey: ApiKey,
  t: TFunction
): ApiKeyGroupOption | undefined {
  const group = apiKey.group?.trim()
  if (!group) return undefined
  const display = apiKey.group_display
  return {
    value: group,
    label: getApiKeyGroupLabel(group, t, display?.label),
    desc: display?.desc ? translateServerText(t, display.desc) : undefined,
    platform: display?.platform,
    free_fast_enabled: display?.free_fast_enabled,
    free_fast_start_time: display?.free_fast_start_time,
    free_fast_end_time: display?.free_fast_end_time,
    hidden: true,
  }
}

/**
 * Update request that moves a key to another group and keeps everything else
 * as stored. The update endpoint replaces every editable field, so the rest
 * of the key is sent back unchanged. Moving to Auto turns on cross-group
 * retry and keeps the global Auto order, as the key form does.
 */
export function buildGroupChangePayload(
  apiKey: ApiKey,
  group: string
): ApiKeyFormData & { id: number } {
  const isAuto = group === AUTO_GROUP
  return {
    id: apiKey.id,
    name: apiKey.name,
    remain_quota: apiKey.remain_quota,
    expired_time: apiKey.expired_time,
    unlimited_quota: apiKey.unlimited_quota,
    model_limits_enabled: apiKey.model_limits_enabled,
    model_limits: apiKey.model_limits ?? '',
    allow_ips: apiKey.allow_ips ?? '',
    allow_user_quota_query: apiKey.allow_user_quota_query,
    group,
    auto_groups: isAuto ? (apiKey.auto_groups ?? []) : [],
    cross_group_retry: isAuto,
  }
}
