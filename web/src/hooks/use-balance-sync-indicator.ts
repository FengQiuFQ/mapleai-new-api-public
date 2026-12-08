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
import { useEffect, useRef, useState, type CSSProperties } from 'react'

export type BalanceSyncState = 'loading' | 'failed' | 'fresh'

export const BALANCE_FLASH_CYCLE_MS = 700

/** Keep the CSS cycle and the completion timer on the same clock. */
export const BALANCE_SYNC_STYLE: CSSProperties & {
  '--maple-balance-flash': string
} = { '--maple-balance-flash': `${BALANCE_FLASH_CYCLE_MS}ms` }

/** Complete the current flash before showing the latest refresh result. */
export function useBalanceSyncIndicator(
  source: BalanceSyncState
): BalanceSyncState {
  const [shown, setShown] = useState(source)
  const current = useRef(source)
  const loadingSince = useRef(source === 'loading' ? Date.now() : 0)

  useEffect(() => {
    if (source === 'loading') {
      // An overlapping refresh continues the flash already on screen.
      if (current.current !== 'loading') loadingSince.current = Date.now()
      current.current = 'loading'
      setShown('loading')
      return
    }

    if (current.current === 'loading') {
      const elapsed = Date.now() - loadingSince.current
      const remaining =
        Math.max(1, Math.ceil(elapsed / BALANCE_FLASH_CYCLE_MS)) *
          BALANCE_FLASH_CYCLE_MS -
        elapsed
      if (remaining > 0) {
        const timer = setTimeout(() => {
          current.current = source
          setShown(source)
        }, remaining)
        return () => clearTimeout(timer)
      }
    }

    current.current = source
    setShown(source)
  }, [source])

  return source === 'loading' ? 'loading' : shown
}
