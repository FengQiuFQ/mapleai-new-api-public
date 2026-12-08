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
import { useCallback, useEffect, useState } from 'react'

function readTabFromHash(): string {
  return window.location.hash.replace(/^#/, '')
}

/**
 * The selected profile tab, mirrored in the URL fragment so a reload or a
 * shared link reopens it. A fragment naming a tab that is not offered falls
 * back to `fallback`, and to the first tab when that one is missing too.
 */
export function useProfileTab<T extends string>(
  tabs: readonly T[],
  fallback: T
): [T, (tab: T) => void] {
  const [requested, setRequested] = useState(readTabFromHash)

  useEffect(() => {
    const onHashChange = () => setRequested(readTabFromHash())
    window.addEventListener('hashchange', onHashChange)
    return () => window.removeEventListener('hashchange', onHashChange)
  }, [])

  const selectTab = useCallback((tab: T) => {
    setRequested(tab)
    window.history.replaceState(window.history.state, '', `#${tab}`)
  }, [])

  const active =
    tabs.find((tab) => tab === requested) ??
    tabs.find((tab) => tab === fallback) ??
    tabs[0]

  return [active, selectTab]
}
