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
import { useEffect, useRef } from 'react'

import { useAuthStore } from '@/stores/auth-store'

// A delayed digest or verification belongs to the browser session that started it.
// A session changing away and back still retires the original operation.
export function useOperationLifetime(
  cancel: () => void,
  onRetire?: () => void
) {
  const mounted = useRef(true)
  const generation = useRef(0)
  const retired = useRef(onRetire)
  retired.current = onRetire
  useEffect(() => {
    mounted.current = true
    const retire = () => {
      generation.current++
      cancel()
      if (mounted.current) retired.current?.()
    }
    const unsubscribe = useAuthStore.subscribe((state, previous) => {
      if (
        state.auth.user?.id !== previous.auth.user?.id ||
        state.auth.session?.sid !== previous.auth.session?.sid ||
        state.auth.user?.role !== previous.auth.user?.role ||
        state.auth.user?.subsite_id !== previous.auth.user?.subsite_id
      ) {
        retire()
      }
    })
    const hidden = () => {
      if (document.visibilityState === 'hidden') retire()
    }
    document.addEventListener('visibilitychange', hidden)
    return () => {
      mounted.current = false
      retire()
      unsubscribe()
      document.removeEventListener('visibilitychange', hidden)
    }
  }, [cancel])
  return {
    mounted,
    capture: () => {
      const current = generation.current
      return () => mounted.current && current === generation.current
    },
  }
}
