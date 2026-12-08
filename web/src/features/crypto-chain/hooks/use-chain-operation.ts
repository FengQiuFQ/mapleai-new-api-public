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
import { useQueryClient } from '@tanstack/react-query'
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { useSecureVerification } from '@/features/auth/secure-verification'
import { handleServerError } from '@/lib/handle-server-error'
import { AuthOperationError } from '@/lib/secure-verification'
import { useAuthStore } from '@/stores/auth-store'

import {
  CRYPTO_CHAIN_QUERY_KEY,
  getCryptoChainSnapshot,
  getCryptoChainSweeps,
  getCryptoSharedOrder,
  performCryptoChainOperation,
  prepareCryptoChainOperation,
} from '../api'
import type { CryptoChainOperation, CryptoChainOperationResult } from '../types'

export type CryptoChainOperationOutcome =
  | { status: 'complete'; value: CryptoChainOperationResult }
  | { status: 'cancelled' }
  | { status: 'failed'; submitted: boolean }

function currentActivation() {
  const { user, session } = useAuthStore.getState().auth
  return `${user?.id ?? ''}:${session?.sid ?? ''}:${user?.role ?? ''}:${user?.subsite_id ?? ''}`
}

/** Sensitive requests and one-time results stay outside React Query caches. */
export function useCryptoChainOperation() {
  const { t } = useTranslation()
  const client = useQueryClient()
  const verification = useSecureVerification()
  const inFlight = useRef<AbortController | null>(null)
  const mounted = useRef(true)
  const [pending, setPending] = useState(false)
  const cancelVerification = verification.cancel

  useEffect(() => {
    mounted.current = true
    const unsubscribe = useAuthStore.subscribe((state, previous) => {
      if (
        state.auth.user?.id !== previous.auth.user?.id ||
        state.auth.session?.sid !== previous.auth.session?.sid ||
        state.auth.user?.role !== previous.auth.user?.role ||
        state.auth.user?.subsite_id !== previous.auth.user?.subsite_id
      ) {
        inFlight.current?.abort()
        cancelVerification()
      }
    })
    return () => {
      mounted.current = false
      inFlight.current?.abort()
      cancelVerification()
      unsubscribe()
    }
  }, [cancelVerification])

  async function run(
    request: CryptoChainOperation
  ): Promise<CryptoChainOperationOutcome> {
    if (!mounted.current || inFlight.current) return { status: 'cancelled' }
    const controller = new AbortController()
    const activation = currentActivation()
    inFlight.current = controller
    const isCurrent = () =>
      mounted.current &&
      !controller.signal.aborted &&
      inFlight.current === controller &&
      currentActivation() === activation
    setPending(true)
    let submitted = false
    try {
      const snapshot = await getCryptoChainSnapshot(true, controller.signal)
      if (!isCurrent()) return { status: 'cancelled' }
      let revision = snapshot.config.revision
      if (request.action.startsWith('wallet_')) {
        revision = snapshot.vault.revision
      }
      if ('job_id' in request) {
        const job = (await getCryptoChainSweeps(controller.signal)).find(
          (item) => item.id === request.job_id
        )
        if (!isCurrent()) return { status: 'cancelled' }
        revision = job?.version ?? -1
      }
      if ('order_id' in request) {
        const { order } = await getCryptoSharedOrder(
          request.order_id,
          controller.signal,
          true
        )
        if (!isCurrent()) return { status: 'cancelled' }
        revision = order?.version ?? -1
      }
      if (revision !== request.revision) {
        throw new AuthOperationError(
          'Wallet state changed. Refresh before retrying.'
        )
      }
      const prepared = await prepareCryptoChainOperation(
        request,
        controller.signal
      )
      if (!isCurrent()) return { status: 'cancelled' }
      const proof = await verification.requestVerification({
        ...prepared,
        title: t('Verify wallet operation'),
      })
      if (!proof || !isCurrent()) return { status: 'cancelled' }
      submitted = true
      const value = await performCryptoChainOperation(
        request,
        proof.proof_token
      )
      if (!isCurrent()) return { status: 'cancelled' }
      return { status: 'complete', value }
    } catch (error) {
      if (!isCurrent()) return { status: 'cancelled' }
      handleServerError(
        AuthOperationError.from(error, 'Wallet operation failed')
      )
      return { status: 'failed', submitted }
    } finally {
      if (isCurrent()) {
        void client.invalidateQueries({ queryKey: CRYPTO_CHAIN_QUERY_KEY })
      }
      if (inFlight.current === controller) {
        inFlight.current = null
        if (mounted.current) setPending(false)
      }
    }
  }

  return { run, pending, verification }
}
