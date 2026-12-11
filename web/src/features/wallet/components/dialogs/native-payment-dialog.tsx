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
import { QRCodeSVG } from 'qrcode.react'
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { useAuthStore } from '@/stores/auth-store'

import {
  getNativePaymentOrder,
  getNativePaymentView,
  isApiSuccess,
} from '../../api'
import { formatCurrency } from '../../lib/format'
import {
  isEpayCheckoutURL,
  isNativePaymentQR,
  isUSDTPaymentTransfer,
  nativePaymentIdentity,
} from '../../lib/native-payment'
import type { NativePaymentSession } from '../../types'
import { USDTPaymentDetails } from './usdt-payment-details'

interface Props {
  session: NativePaymentSession
  onClose: () => void
  onPaid?: () => void | Promise<void>
  viewTicket?: string
}

export function NativePaymentDialog(props: Props) {
  const { t } = useTranslation()
  const identity = useAuthStore((state) => nativePaymentIdentity(state.auth))
  const [status, setStatus] = useState(props.session.order.status)
  const [refreshFailed, setRefreshFailed] = useState(false)
  const [actionExpired, setActionExpired] = useState(
    () => (props.session.order.action_expires_at || 0) * 1000 <= Date.now()
  )
  const paidReported = useRef(false)
  const onPaid = useRef(props.onPaid)
  onPaid.current = props.onPaid
  const order = props.session.order
  const active = identity === props.session.identity
  const ticket = props.viewTicket || order.ticket
  const redirect =
    ['wxpay', 'alipay'].includes(order.payment_method) &&
    (order.action === 'redirect' || order.action === 'browser_submit')
  const browserSubmit = redirect && order.action === 'browser_submit'
  const checkoutURL =
    redirect && isEpayCheckoutURL(order.checkout_url || '')
      ? order.checkout_url
      : undefined
  const crypto = order.payment_method === 'usdt'
  const transfer =
    crypto && isUSDTPaymentTransfer(order.usdt) ? order.usdt : undefined
  useEffect(() => {
    if (!redirect || !active) return
    const remaining = (order.action_expires_at || 0) * 1000 - Date.now()
    if (remaining <= 0) {
      setActionExpired(true)
      return
    }
    const timer = setTimeout(() => setActionExpired(true), remaining)
    return () => clearTimeout(timer)
  }, [active, redirect, order.action_expires_at])

  useEffect(() => {
    if (!active) return
    const controller = new AbortController()
    let timer: ReturnType<typeof setTimeout> | undefined
    let current = true
    const deadline = setTimeout(
      () => {
        current = false
        controller.abort()
        if (timer) clearTimeout(timer)
        setRefreshFailed(true)
      },
      15 * 60 * 1000
    )
    async function poll() {
      try {
        const response = props.viewTicket
          ? await getNativePaymentView(props.viewTicket, controller.signal)
          : await getNativePaymentOrder(
              order.order_id,
              order.kind,
              controller.signal
            )
        if (!current || !isApiSuccess(response) || !response.data) {
          if (current) setRefreshFailed(true)
          return
        }
        const receipt = response.data
        if (
          receipt.order_id !== order.order_id ||
          receipt.kind !== order.kind
        ) {
          setRefreshFailed(true)
          return
        }
        setRefreshFailed(false)
        setStatus(receipt.status)
        if (receipt.status === 'success' && !paidReported.current) {
          paidReported.current = true
          void onPaid.current?.()
        }
        if (receipt.status !== 'pending') {
          current = false
          clearTimeout(deadline)
        }
      } catch {
        if (current) setRefreshFailed(true)
      } finally {
        if (current) timer = setTimeout(() => void poll(), 3000)
      }
    }
    void poll()
    return () => {
      current = false
      controller.abort()
      if (timer) clearTimeout(timer)
      clearTimeout(deadline)
    }
  }, [active, identity, order.order_id, order.kind, props.viewTicket])

  if (!active) return null
  const showQR =
    status === 'pending' &&
    isNativePaymentQR(order.payment_method, order.qr_code || '')
  let statusText = t('Waiting for payment')
  if (status === 'success') {
    statusText = t('Payment confirmed')
  } else if (status !== 'pending') {
    statusText = t('Payment is no longer active')
  } else if (crypto && !transfer) {
    statusText = t('Failed to start payment')
  }

  let title = t('Scan to pay')
  if (crypto) title = t('Crypto payment')
  if (redirect) title = t('Continue payment')
  let instructions = t('Scan or continue on this device to open payment')
  if (!browserSubmit) {
    instructions = t(
      order.payment_method === 'alipay'
        ? 'Open this page in Alipay to continue payment'
        : 'Open this page in WeChat to continue payment'
    )
  }

  return (
    <Dialog
      open
      onOpenChange={(open) => !open && props.onClose()}
      title={title}
      description={statusText}
      contentClassName='sm:max-w-md'
      footer={
        <Button variant='outline' onClick={props.onClose}>
          {t('Close')}
        </Button>
      }
    >
      <div className='flex flex-col items-center gap-4'>
        <span className='text-2xl font-semibold tabular-nums'>
          {transfer
            ? `${transfer.amount} USDT`
            : `${formatCurrency(order.amount)} ${order.currency}`}
        </span>
        {transfer && (
          <span className='text-muted-foreground text-sm tabular-nums'>
            {formatCurrency(order.amount)} {order.currency}
          </span>
        )}
        {transfer && <USDTPaymentDetails transfer={transfer} status={status} />}
        {status === 'pending' && redirect && actionExpired && (
          <p
            role='status'
            className='text-muted-foreground text-center text-sm'
          >
            {t('Payment link has expired')}
          </p>
        )}
        {status === 'pending' &&
          browserSubmit &&
          !actionExpired &&
          checkoutURL &&
          !props.viewTicket && (
            <div className='rounded-lg border bg-white p-3'>
              <QRCodeSVG
                value={checkoutURL}
                size={224}
                marginSize={2}
                title={t('Scan to pay')}
              />
            </div>
          )}
        {status === 'pending' && redirect && !actionExpired && checkoutURL && (
          <div className='flex flex-col items-center gap-3'>
            <p className='text-muted-foreground text-center text-sm'>
              {instructions}
            </p>
            <Button
              role='link'
              render={
                <a
                  href={checkoutURL}
                  target='_blank'
                  rel='noopener noreferrer'
                  referrerPolicy='no-referrer'
                />
              }
              onClick={(event) => {
                if (
                  props.session.identity !== nativePaymentIdentity() ||
                  (order.action_expires_at || 0) * 1000 <= Date.now()
                ) {
                  event.preventDefault()
                  setActionExpired(true)
                }
              }}
            >
              {t(
                order.payment_method === 'alipay'
                  ? 'Continue payment in Alipay'
                  : 'Continue payment in WeChat'
              )}
            </Button>
          </div>
        )}
        {status === 'pending' &&
          redirect &&
          !actionExpired &&
          !checkoutURL &&
          ticket && (
            <form
              method='post'
              action='/app/payment/continue'
              target='_blank'
              rel='noopener'
              className='flex flex-col items-center gap-3'
              onSubmit={(event) => {
                if (
                  props.session.identity !== nativePaymentIdentity() ||
                  (order.action_expires_at || 0) * 1000 <= Date.now()
                ) {
                  event.preventDefault()
                  setActionExpired(true)
                }
              }}
            >
              <input type='hidden' name='ticket' value={ticket} />
              <p className='text-muted-foreground text-center text-sm'>
                {instructions}
              </p>
              <Button type='submit'>
                {t(
                  order.payment_method === 'alipay'
                    ? 'Continue payment in Alipay'
                    : 'Continue payment in WeChat'
                )}
              </Button>
            </form>
          )}
        {status === 'pending' &&
          redirect &&
          !actionExpired &&
          !checkoutURL &&
          !ticket && (
            <p
              role='status'
              className='text-muted-foreground text-center text-sm'
            >
              {t('Payment is no longer active')}
            </p>
          )}
        {!redirect && !crypto && showQR && (
          <div className='rounded-lg border bg-white p-3'>
            <QRCodeSVG
              value={order.qr_code || ''}
              size={224}
              marginSize={2}
              title={t('Scan to pay')}
            />
          </div>
        )}
        {!redirect && !crypto && !showQR && status === 'pending' && (
          <p className='text-muted-foreground text-center text-sm'>
            {t('QR code is not available for this order')}
          </p>
        )}
        <span className='text-muted-foreground max-w-full truncate text-xs'>
          {order.order_id}
        </span>
        {refreshFailed && (
          <p role='status' className='text-muted-foreground text-sm'>
            {t('Payment status could not be refreshed')}
          </p>
        )}
      </div>
    </Dialog>
  )
}
