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
import { describe, expect, it } from 'vitest'

import type { NavGroup } from '../../types'
import { hideAdvancedNavItems } from '../advanced-nav'

const GROUPS: NavGroup[] = [
  {
    id: 'admin',
    title: 'Administration',
    items: [
      {
        title: 'Authentication',
        items: [
          { title: 'Basic', url: '/settings/auth/basic' },
          { title: 'Passkey', url: '/settings/auth/passkey' },
        ],
      },
      {
        title: 'Deployment',
        items: [{ title: 'Workers', url: '/settings/ops/worker' }],
      },
      { title: 'Plugins', url: '/settings/plugins' },
    ],
  },
]

const ADVANCED = new Set([
  '/settings/auth/passkey',
  '/settings/ops/worker',
  '/settings/plugins',
])

function titles(groups: NavGroup[]): string[] {
  return groups.flatMap((group) =>
    group.items.flatMap((item) => [
      item.title,
      ...(item.items ?? []).map((sub) => sub.title),
    ])
  )
}

describe('hideAdvancedNavItems', () => {
  it('removes advanced entries and the collapsibles they leave empty', () => {
    const result = hideAdvancedNavItems(
      GROUPS,
      ADVANCED,
      '/settings/auth/basic'
    )

    expect(titles(result.navGroups)).toEqual(['Authentication', 'Basic'])
    expect(result.advancedCount).toBe(3)
  })

  it('keeps an advanced entry that is the current page', () => {
    const result = hideAdvancedNavItems(
      GROUPS,
      ADVANCED,
      '/settings/ops/worker'
    )

    expect(titles(result.navGroups)).toEqual([
      'Authentication',
      'Basic',
      'Deployment',
      'Workers',
    ])
  })

  it('drops a group whose entries are all advanced', () => {
    const onlyAdvanced: NavGroup[] = [
      {
        title: 'Extras',
        items: [{ title: 'Plugins', url: '/settings/plugins' }],
      },
    ]

    const result = hideAdvancedNavItems(onlyAdvanced, ADVANCED, '/elsewhere')

    expect(result.navGroups).toEqual([])
    expect(result.advancedCount).toBe(1)
  })

  it('returns every entry when nothing is classed as advanced', () => {
    const result = hideAdvancedNavItems(
      GROUPS,
      new Set(),
      '/settings/auth/basic'
    )

    expect(titles(result.navGroups)).toEqual(titles(GROUPS))
    expect(result.advancedCount).toBe(0)
  })
})
