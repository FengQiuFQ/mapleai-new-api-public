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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { QRCodeSVG } from 'qrcode.react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { CopyButton } from '@/components/copy-button'
import { Dialog } from '@/components/dialog'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { SELF_BALANCE_QUERY_KEY } from '@/hooks/use-live-balance'
import { formatCurrencyFromUSD } from '@/lib/currency'
import { formatTimestampToDate } from '@/lib/format'
import { useAuthStore } from '@/stores/auth-store'

import {
  CRYPTO_PAYMENT_QUERY_KEY,
  cancelCryptoPayment,
  getCryptoPaymentOrder,
} from './api'
import { CryptoOrderStatus } from './crypto-order-table'

export function CryptoOrderDialog(props: {
  orderId: string | null
  onClose: () => void
}) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const actor = useAuthStore(
    (state) =>
      `${state.auth.user?.id}:${state.auth.session?.sid}:${state.auth.user?.role}:${state.auth.user?.subsite_id}`
  )
  const [confirmCancel, setConfirmCancel] = useState(false)
  const order = useQuery({
    queryKey: [...CRYPTO_PAYMENT_QUERY_KEY, actor, 'order', props.orderId],
    queryFn: ({ signal }) => getCryptoPaymentOrder(props.orderId ?? '', signal),
    enabled: Boolean(props.orderId),
    refetchInterval: (query) =>
      query.state.data?.status === 'completed' ? false : 5000,
  })
  const cancel = useMutation({
    mutationFn: cancelCryptoPayment,
    onSuccess: async () => {
      setConfirmCancel(false)
      await client.invalidateQueries({ queryKey: CRYPTO_PAYMENT_QUERY_KEY })
    },
  })
  const data = order.data
  const canPay =
    data?.status === 'pending' &&
    data.expires_at * 1000 > Date.now() &&
    Boolean(data.payment_url)
  let paymentURL: string | undefined
  if (canPay) {
    try {
      const parsed = new URL(data?.payment_url ?? '')
      if (
        parsed.protocol === 'https:' &&
        !parsed.username &&
        !parsed.password
      ) {
        paymentURL = parsed.href
      }
    } catch {
      /* Invalid server data never becomes a link. */
    }
  }
  return (
    <>
      <Dialog
        open={Boolean(props.orderId)}
        onOpenChange={(open) => {
          if (!open) {
            void client.invalidateQueries({ queryKey: SELF_BALANCE_QUERY_KEY })
            props.onClose()
          }
        }}
        title={t('Crypto payment')}
        description={t(
          'Wallet balance changes only after the server verifies payment. Returning from checkout is not a confirmation.'
        )}
        footer={
          <Button
            variant='outline'
            onClick={() => {
              void client.invalidateQueries({
                queryKey: SELF_BALANCE_QUERY_KEY,
              })
              props.onClose()
            }}
          >
            {t('Close')}
          </Button>
        }
      >
        {order.isLoading && <LoadingState />}
        {order.isError && <ErrorState onRetry={() => void order.refetch()} />}
        {data && (
          <div className='space-y-4'>
            <div className='flex min-w-0 items-center justify-between gap-2'>
              <code className='min-w-0 text-xs break-all'>{data.id}</code>
              <CopyButton value={data.id} />
            </div>
            <CryptoOrderStatus status={data.status} />
            <dl className='grid grid-cols-2 gap-3 text-sm'>
              <dt className='text-muted-foreground'>{t('Payment amount')}</dt>
              <dd className='text-right tabular-nums'>
                {data.amount} {data.currency}
              </dd>
              <dt className='text-muted-foreground'>{t('Wallet credit')}</dt>
              <dd className='text-right tabular-nums'>
                {formatCurrencyFromUSD(Number(data.credit_usd), {
                  digitsLarge: 6,
                  digitsSmall: 8,
                })}
              </dd>
              <dt className='text-muted-foreground'>
                {t('Token and network')}
              </dt>
              <dd className='text-right'>
                {data.token} · {data.network}
              </dd>
              <dt className='text-muted-foreground'>{t('Expires at')}</dt>
              <dd className='text-right tabular-nums'>
                {formatTimestampToDate(data.expires_at)}
              </dd>
            </dl>
            {paymentURL && (
              <div className='flex flex-col items-center gap-3 rounded-xl border p-4'>
                <QRCodeSVG
                  value={paymentURL}
                  size={160}
                  title={t('Open payment page')}
                  className='bg-background text-foreground'
                  fgColor='currentColor'
                  bgColor='transparent'
                />
                <div className='flex flex-wrap items-center gap-2'>
                  <Button
                    role='link'
                    render={
                      <a
                        href={paymentURL}
                        target='_blank'
                        rel='noopener noreferrer'
                      />
                    }
                  >
                    {t('Open payment page')}
                  </Button>
                  <CopyButton
                    value={paymentURL}
                    variant='outline'
                    size='default'
                  >
                    {t('Copy payment link')}
                  </CopyButton>
                </div>
              </div>
            )}
            {data.status === 'manual_review' && (
              <p role='status' className='text-muted-foreground text-sm'>
                {t(
                  'The provider may have received this order. Contact support with its order number; do not repeat the same payment.'
                )}
              </p>
            )}
            {data.status === 'paid' && (
              <p role='status' className='text-muted-foreground text-sm'>
                {t(
                  'Payment is verified. Wallet credit is pending. Contact support with the order number if it remains pending.'
                )}
              </p>
            )}
            {data.status === 'pending' && (
              <Button variant='outline' onClick={() => setConfirmCancel(true)}>
                {t('Cancel order')}
              </Button>
            )}
          </div>
        )}
      </Dialog>
      <ConfirmDialog
        open={confirmCancel}
        onOpenChange={setConfirmCancel}
        title={t('Cancel order')}
        desc={t(
          'Cancel only unpaid orders. A verified payment received later will still be credited.'
        )}
        isLoading={cancel.isPending}
        handleConfirm={() => {
          if (props.orderId) cancel.mutate(props.orderId)
        }}
      />
    </>
  )
}
