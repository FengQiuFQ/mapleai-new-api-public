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
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'

import type { NativePaymentOrder } from '../../types'

export function USDTPaymentDetails(props: {
  transfer: NonNullable<NativePaymentOrder['usdt']>
  status: string
}) {
  const { t } = useTranslation()
  const transfer = props.transfer
  const [remaining, setRemaining] = useState(() =>
    Math.max(0, transfer.expires_at - Math.floor(Date.now() / 1000))
  )

  useEffect(() => {
    if (props.status !== 'pending') return
    const timer = setInterval(
      () =>
        setRemaining(
          Math.max(0, transfer.expires_at - Math.floor(Date.now() / 1000))
        ),
      1000
    )
    return () => clearInterval(timer)
  }, [transfer.expires_at, props.status])

  if (props.status !== 'pending') return null
  if (remaining <= 0) {
    return (
      <p role='status' className='text-muted-foreground text-center text-sm'>
        {t('Payment link has expired')}
      </p>
    )
  }

  return (
    <>
      <p className='text-muted-foreground text-center text-sm'>
        {t('Send the exact amount using USDT on {{network}}.', {
          network: transfer.network,
        })}
      </p>
      <div className='rounded-lg border bg-white p-3'>
        <QRCodeSVG
          value={transfer.address}
          size={224}
          marginSize={2}
          title={t('Deposit address QR code')}
        />
      </div>
      <dl className='w-full space-y-3 text-sm'>
        <div className='flex items-center justify-between gap-3'>
          <dt className='text-muted-foreground'>{t('Network')}</dt>
          <dd>{transfer.network}</dd>
        </div>
        <div className='flex items-center justify-between gap-3'>
          <dt className='text-muted-foreground'>{t('Payment amount')}</dt>
          <dd className='flex items-center gap-2 font-medium tabular-nums'>
            {transfer.amount} USDT
            <CopyButton
              value={transfer.amount}
              aria-label={t('Copy payment amount')}
            />
          </dd>
        </div>
        <div className='space-y-1'>
          <dt className='text-muted-foreground'>{t('Deposit address')}</dt>
          <dd className='bg-muted/30 flex min-w-0 items-center gap-2 rounded-lg border p-2'>
            <code className='min-w-0 flex-1 text-xs break-all'>
              {transfer.address}
            </code>
            <CopyButton
              value={transfer.address}
              aria-label={t('Copy address')}
            />
          </dd>
        </div>
        <div className='flex items-center justify-between gap-3'>
          <dt className='text-muted-foreground'>{t('Time remaining')}</dt>
          <dd className='font-medium tabular-nums'>{`${Math.floor(
            remaining / 60
          )
            .toString()
            .padStart(
              2,
              '0'
            )}:${(remaining % 60).toString().padStart(2, '0')}`}</dd>
        </div>
      </dl>
    </>
  )
}
