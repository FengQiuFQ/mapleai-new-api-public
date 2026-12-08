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
import type { VerificationOperation } from '@/features/auth/secure-verification/types'
import { handleServerError } from '@/lib/handle-server-error'
import { useAuthStore } from '@/stores/auth-store'

export function useRefundOperation() {
  const verification = useSecureVerification()
  const { cancel } = verification
  const active = useRef<AbortController | null>(null)
  const mounted = useRef(false)
  const [busy, setBusy] = useState(false)
  useEffect(() => {
    mounted.current = true
    function invalidate() {
      const previous = active.current
      active.current = null
      previous?.abort()
      cancel()
      if (mounted.current) setBusy(false)
    }
    const unsubscribe = useAuthStore.subscribe((next, previous) => {
      if (
        next.auth.user?.id !== previous.auth.user?.id ||
        next.auth.session?.sid !== previous.auth.session?.sid ||
        next.auth.user?.role !== previous.auth.user?.role ||
        next.auth.user?.subsite_id !== previous.auth.user?.subsite_id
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
    action: (signal: AbortSignal, proof?: string) => Promise<T>,
    operation?: VerificationOperation
  ): Promise<T | undefined> {
    if (!mounted.current || active.current) return undefined
    const attempt = new AbortController()
    active.current = attempt
    setBusy(true)
    try {
      let proof: string | undefined
      if (operation) {
        const result = await verification.requestVerification(operation)
        if (!result || active.current !== attempt) return undefined
        proof = result.proof_token
      }
      const result = await action(attempt.signal, proof)
      if (mounted.current && active.current === attempt) return result
    } catch (error) {
      if (mounted.current && active.current === attempt) {
        handleServerError(error)
      }
    } finally {
      if (active.current === attempt) {
        active.current = null
        if (mounted.current) setBusy(false)
      }
    }
    return undefined
  }
  return { run, busy, dialogProps: verification.dialogProps }
}
