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
import { useEffect, useRef, useState } from 'react'

import { useSecureVerification } from '@/features/auth/secure-verification/hooks/use-secure-verification'
import { useAuthStore } from '@/stores/auth-store'

import { performInvoiceOperation, prepareInvoiceOperation } from './api'
import type { InvoiceAdminAction } from './types'

export function useInvoiceOperation() {
  const verification = useSecureVerification()
  const active = useRef<AbortController | null>(null)
  const mounted = useRef(false)
  const [busy, setBusy] = useState(false)
  const { cancel } = verification
  useEffect(() => {
    mounted.current = true
    const invalidate = () => {
      const previous = active.current
      active.current = null
      previous?.abort()
      cancel()
      if (mounted.current) setBusy(false)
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
  }, [cancel])

  async function run<T>(
    action: InvoiceAdminAction,
    id: number,
    request: unknown
  ): Promise<T | null> {
    if (!mounted.current || active.current) return null
    const attempt = new AbortController()
    active.current = attempt
    setBusy(true)
    let body = JSON.stringify(request)
    try {
      const operation = await prepareInvoiceOperation(
        action,
        id,
        body,
        attempt.signal
      )
      if (!mounted.current || active.current !== attempt) return null
      const proof = await verification.requestVerification(operation)
      if (!proof || !mounted.current || active.current !== attempt) return null
      const result = await performInvoiceOperation<T>(
        action,
        id,
        body,
        proof.proof_token,
        attempt.signal
      )
      if (!mounted.current || active.current !== attempt) return null
      return result
    } finally {
      body = ''
      if (active.current === attempt) {
        active.current = null
        if (mounted.current) setBusy(false)
      }
    }
  }
  return { run, busy, dialogProps: verification.dialogProps }
}
