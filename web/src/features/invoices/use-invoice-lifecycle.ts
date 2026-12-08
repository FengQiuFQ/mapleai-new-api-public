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

export function useInvoiceLifecycle() {
  const mounted = useRef(false)
  const generation = useRef(0)
  const requests = useRef(new Set<AbortController>())
  useEffect(() => {
    mounted.current = true
    function invalidate() {
      generation.current++
      requests.current.forEach((request) => request.abort())
      requests.current.clear()
    }
    const unsubscribe = useAuthStore.subscribe((state, previous) => {
      if (
        state.auth.user?.id !== previous.auth.user?.id ||
        state.auth.session?.sid !== previous.auth.session?.sid ||
        state.auth.user?.role !== previous.auth.user?.role ||
        state.auth.user?.subsite_id !== previous.auth.user?.subsite_id
      ) {
        invalidate()
      }
    })
    return () => {
      mounted.current = false
      unsubscribe()
      invalidate()
    }
  }, [])
  function begin() {
    const controller = new AbortController()
    const revision = generation.current
    requests.current.add(controller)
    return {
      signal: controller.signal,
      valid: () =>
        mounted.current &&
        !controller.signal.aborted &&
        revision === generation.current,
      finish: () => requests.current.delete(controller),
    }
  }
  return { begin }
}
