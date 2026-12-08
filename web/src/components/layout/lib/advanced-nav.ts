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
import type { NavGroup } from '../types'

type AdvancedNavResult = {
  navGroups: NavGroup[]
  /** How many entries are classed as advanced, whether shown or not */
  advancedCount: number
}

/**
 * Hide the rarely needed entries of a nested sidebar view.
 *
 * An advanced entry stays visible while it is the current page, so a direct
 * link or the command menu never lands on a page missing from the sidebar. A
 * collapsible left without entries is dropped.
 */
export function hideAdvancedNavItems(
  navGroups: NavGroup[],
  advancedUrls: ReadonlySet<string>,
  activePath: string
): AdvancedNavResult {
  let advancedCount = 0
  const isHidden = (url: unknown): boolean => {
    if (typeof url !== 'string' || !advancedUrls.has(url)) return false
    advancedCount += 1
    return url !== activePath
  }

  const filtered = navGroups.map((group) => {
    const items: NavGroup['items'] = []
    for (const item of group.items) {
      if (item.items) {
        const subItems = item.items.filter((sub) => !isHidden(sub.url))
        if (subItems.length > 0) items.push({ ...item, items: subItems })
      } else if (!isHidden(item.url)) {
        items.push(item)
      }
    }
    return { ...group, items }
  })

  return {
    navGroups: filtered.filter((group) => group.items.length > 0),
    advancedCount,
  }
}
