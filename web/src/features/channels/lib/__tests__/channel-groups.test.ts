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
import { expect, test } from 'vitest'

import {
  groupChannelsForDisplay,
  getChannelGroupOptions,
  type ChannelGroupDisplay,
} from '../channel-groups'

test('channel group choices use current public labels while preserving stable routing and legacy selections', () => {
  const publicGroups = [
    {
      value: 'route-a',
      label: 'GPT Standard',
      description: 'Shared public details',
      platform: 'openai',
      order: 0,
      hidden: false,
      selectable: true,
    },
  ] as const
  expect(
    getChannelGroupOptions(['route-a'], ['retired-route'], publicGroups)
  ).toEqual([
    { value: 'route-a', label: 'GPT Standard', hint: 'Shared public details' },
    { value: 'retired-route', label: 'retired-route', hint: undefined },
  ])
  expect(
    getChannelGroupOptions(
      ['route-a'],
      ['route-a'],
      [{ ...publicGroups[0], label: 'GPT Renamed' }]
    )
  ).toEqual([
    { value: 'route-a', label: 'GPT Renamed', hint: 'Shared public details' },
  ])
})

const catalog: ChannelGroupDisplay[] = [
  {
    value: 'gpt-second',
    label: 'GPT Standard',
    platform: 'openai',
    order: 2,
    hidden: false,
    selectable: true,
  },
  {
    value: 'claude',
    label: 'Claude',
    platform: 'anthropic',
    order: 1,
    hidden: false,
    selectable: true,
  },
  {
    value: 'gpt-first',
    label: 'GPT Premium',
    platform: 'openai',
    order: 1,
    hidden: true,
    selectable: false,
  },
]

test('groups use the display catalog, keep hidden groups manageable, and assign multi-group channels once', () => {
  const channels = [
    { id: 1, group: 'gpt-second,gpt-first', status: 1 },
    { id: 2, group: 'claude', status: 0 },
    { id: 3, group: ' gpt-first ', status: 1 },
    { id: 4, group: 'unrecognized-upstream.example', status: 2 },
    { id: 5, group: '', status: 1 },
  ]
  const snapshot = JSON.stringify({ channels, catalog })
  const groups = groupChannelsForDisplay(channels, catalog)
  expect(groups).toEqual([
    {
      provider: 'anthropic',
      channelIds: [2],
      enabled: 0,
    },
    {
      provider: 'openai',
      channelIds: [1, 3],
      enabled: 2,
    },
    {
      provider: 'other',
      channelIds: [4, 5],
      enabled: 1,
    },
  ])
  expect(groups.flatMap((group) => group.channelIds)).toHaveLength(
    channels.length
  )
  expect(JSON.stringify(groups)).not.toContain('unrecognized-upstream.example')
  expect(JSON.stringify({ channels, catalog })).toBe(snapshot)
})

test('an empty catalog never promotes an internal route to the display name', () => {
  expect(
    groupChannelsForDisplay([{ id: 1, group: 'internal-host', status: 1 }], [])
  ).toEqual([
    {
      provider: 'other',
      channelIds: [1],
      enabled: 1,
    },
  ])
})

test('different routing groups in the same provider share one category without changing channel order', () => {
  expect(
    groupChannelsForDisplay(
      [
        { id: 1, group: 'gpt-second', status: 1 },
        { id: 2, group: 'gpt-first', status: 1 },
      ],
      catalog
    )
  ).toEqual([{ provider: 'openai', channelIds: [1, 2], enabled: 2 }])
})

test('catalog metadata counts hidden and multi-group channels without assuming enabled status', () => {
  expect(
    groupChannelsForDisplay(
      [
        { id: 1, group: 'gpt-first' },
        { id: 2, group: 'gpt-second,claude' },
        { id: 3, group: 'unknown' },
      ],
      catalog
    )
  ).toEqual([
    { provider: 'anthropic', channelIds: [2], enabled: 0 },
    { provider: 'openai', channelIds: [1], enabled: 0 },
    { provider: 'other', channelIds: [3], enabled: 0 },
  ])
})
