import { useEffect, useRef, useState } from 'react'

import { useSecureVerification } from '@/features/auth/secure-verification/hooks/use-secure-verification'
import { useAuthStore } from '@/stores/auth-store'

import {
  performCryptoMerchantOperation,
  prepareCryptoMerchantOperation,
  type CryptoMerchantAction,
} from './api'

export function useMerchantOperation() {
  const verification = useSecureVerification()
  const current = useRef<AbortController | null>(null)
  const mounted = useRef(false)
  const [busy, setBusy] = useState(false)
  const { cancel } = verification

  useEffect(() => {
    mounted.current = true
    function invalidate() {
      const attempt = current.current
      current.current = null
      attempt?.abort()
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
    action: CryptoMerchantAction,
    orderId: string,
    request: unknown
  ): Promise<T | null> {
    if (!mounted.current || current.current) return null
    const attempt = new AbortController()
    current.current = attempt
    setBusy(true)
    let body = JSON.stringify(request)
    try {
      const operation = await prepareCryptoMerchantOperation(
        action,
        orderId,
        body,
        attempt.signal
      )
      if (!mounted.current || current.current !== attempt) return null
      const proof = await verification.requestVerification(operation)
      if (!proof || !mounted.current || current.current !== attempt) return null
      const result = await performCryptoMerchantOperation<T>(
        action,
        orderId,
        body,
        proof.proof_token,
        attempt.signal
      )
      return mounted.current && current.current === attempt ? result : null
    } finally {
      body = ''
      if (current.current === attempt) {
        current.current = null
        if (mounted.current) setBusy(false)
      }
    }
  }

  return { run, busy, dialogProps: verification.dialogProps }
}
