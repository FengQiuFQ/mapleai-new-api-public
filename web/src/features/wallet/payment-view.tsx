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
import { useTranslation } from 'react-i18next'

import { useAuthStore } from '@/stores/auth-store'

import { getNativePaymentView, isApiSuccess } from './api'
import { NativePaymentDialog } from './components/dialogs/native-payment-dialog'
import { nativePaymentIdentity } from './lib/native-payment'
import type { NativePaymentSession } from './types'

export function PaymentView() {
  const { t } = useTranslation()
  const [ticket] = useState(
    () => new URLSearchParams(window.location.hash.slice(1)).get('ticket') || ''
  )
  const [launch] = useState(
    () =>
      new URLSearchParams(window.location.hash.slice(1)).get('launch') === '1'
  )
  const launchForm = useRef<HTMLFormElement>(null)
  const launched = useRef(false)
  const [session, setSession] = useState<NativePaymentSession | null>(null)
  const [failed, setFailed] = useState(false)
  const [confirmed, setConfirmed] = useState(false)
  const identity = useAuthStore((state) => nativePaymentIdentity(state.auth))
  const [owner] = useState(identity)

  useEffect(() => {
    history.replaceState(
      history.state,
      '',
      window.location.pathname + window.location.search
    )
    if (!ticket || identity !== owner) {
      setSession(null)
      return
    }
    const controller = new AbortController()
    let current = true
    void getNativePaymentView(ticket, controller.signal)
      .then((response) => {
        if (!current) return
        if (isApiSuccess(response) && response.data) {
          if (response.data.status === 'success') {
            setConfirmed(true)
          } else {
            setSession({ identity, order: response.data })
          }
        } else {
          setFailed(true)
        }
      })
      .catch(() => {
        if (current) setFailed(true)
      })
    return () => {
      current = false
      controller.abort()
    }
  }, [ticket, identity, owner])

  useEffect(() => {
    if (
      launch &&
      !launched.current &&
      identity === owner &&
      session?.order.action === 'browser_submit' &&
      session.order.status === 'pending' &&
      (session.order.action_expires_at || 0) * 1000 > Date.now() &&
      launchForm.current
    ) {
      launched.current = true
      launchForm.current.submit()
    }
  }, [launch, session, identity, owner])

  const done = () => {
    window.location.assign('/wallet')
  }
  const paid = confirmed && identity === owner
  let title = t('Scan to pay')
  if (paid) {
    title = t('Payment confirmed')
  } else if (session?.order.payment_method === 'usdt') {
    title = t('Crypto payment')
  } else if (
    session?.order.action === 'redirect' ||
    session?.order.action === 'browser_submit'
  ) {
    title = t('Continue payment')
  }
  return (
    <main className='mx-auto flex min-h-screen max-w-md flex-col items-center justify-center gap-4 p-6 text-center'>
      <h1 className='text-xl font-semibold'>{title}</h1>
      {!paid && (
        <p>
          {t(
            failed
              ? 'Payment status could not be refreshed'
              : 'Check payment status in your account'
          )}
        </p>
      )}
      <a href='/wallet' className='text-primary underline'>
        {t('Wallet')}
      </a>
      {launch && session?.order.action === 'browser_submit' && (
        <form
          ref={launchForm}
          method='post'
          action='/app/payment/continue'
          hidden
        >
          <input type='hidden' name='ticket' value={ticket} />
        </form>
      )}
      {!paid && session && session.identity === identity && (
        <NativePaymentDialog
          session={session}
          viewTicket={ticket}
          onClose={done}
          onPaid={() => {
            setConfirmed(true)
            setSession(null)
          }}
        />
      )}
    </main>
  )
}
