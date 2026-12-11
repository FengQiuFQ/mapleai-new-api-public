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
import {
  KEY_PROVIDERS,
  getKeyProvider,
  type KeyProvider,
} from '@/lib/group-provider'

import { CHANNEL_STATUS } from '../constants'
import type { Channel } from '../types'

export type ChannelGroupDisplay = {
  value: string
  label: string
  platform: string
  order: number
  hidden: boolean
  selectable: boolean
  ratio?: number
  free_fast_enabled?: boolean
  free_fast_start_time?: string
  free_fast_end_time?: string
  free_fast_channel_ids?: number[]
  cyber_policy?: {
    enabled: boolean
    ban_threshold: number
    window_minutes: number
    notify_every: number
    notify_on_ban: boolean
  } | null
  description?: string
  default_description?: string
  image_rate_independent?: boolean
  image_rate_multiplier?: number | null
  video_rate_independent?: boolean
  video_rate_multiplier?: number | null
}
export type ChannelGroupCatalog = {
  revision: string
  groups: ChannelGroupDisplay[]
  channels?: { id: number; name: string; group: string }[]
}
export type ChannelDisplayGroup = {
  provider: KeyProvider
  channelIds: number[]
  enabled: number
}

// Routing values stay stable when administrators change user-facing names.
// Preserve selected legacy groups even if they have left the current catalog.
export function getChannelGroupOptions(
  available: readonly string[],
  selected: readonly string[],
  catalog: readonly ChannelGroupDisplay[]
) {
  const displays = new Map(catalog.map((group) => [group.value, group]))
  return [...new Set([...available, ...selected])].map((value) => ({
    value,
    label: displays.get(value)?.label || value,
    hint:
      displays.get(value)?.description ??
      displays.get(value)?.default_description,
  }))
}

export function groupChannelsForDisplay(
  channels: readonly (Pick<Channel, 'id' | 'group'> &
    Partial<Pick<Channel, 'status'>>)[],
  catalog: readonly ChannelGroupDisplay[]
): ChannelDisplayGroup[] {
  const sorted = [...catalog].sort((a, b) => {
    const platform =
      KEY_PROVIDERS.indexOf(getKeyProvider(a.platform)) -
      KEY_PROVIDERS.indexOf(getKeyProvider(b.platform))
    return platform || a.order - b.order || a.value.localeCompare(b.value)
  })
  const known = new Map(
    sorted.map((group, index) => [group.value, { group, index }])
  )
  const groups = new Map<KeyProvider, ChannelDisplayGroup>()
  for (const channel of channels) {
    const candidate = channel.group
      .split(',')
      .map((value) => known.get(value.trim()))
      .filter((value) => value !== undefined)
      .sort((a, b) => a.index - b.index)[0]?.group
    const provider = getKeyProvider(candidate?.platform)
    let group = groups.get(provider)
    if (!group) {
      group = {
        provider,
        channelIds: [],
        enabled: 0,
      }
      groups.set(provider, group)
    }
    group.channelIds.push(channel.id)
    if (channel.status === CHANNEL_STATUS.ENABLED) group.enabled += 1
  }
  return [...groups.values()].sort(
    (a, b) =>
      KEY_PROVIDERS.indexOf(a.provider) - KEY_PROVIDERS.indexOf(b.provider)
  )
}
