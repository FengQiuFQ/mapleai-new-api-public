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
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import {
  StaticDataTable,
  type StaticDataTableColumn,
} from '@/components/data-table'
import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { formatCurrencyFromUSD } from '@/lib/currency'
import { formatTimestampToDate } from '@/lib/format'

import type { CryptoPaymentOrder, CryptoPaymentStatus } from './types'

const STATUS_LABELS: Record<CryptoPaymentStatus, string> = {
  creating: 'Creating payment',
  pending: 'Awaiting payment',
  paid: 'Payment verified, credit pending',
  completed: 'Credited',
  expired: 'Expired',
  cancelled: 'Cancelled',
  manual_review: 'Provider reconciliation required',
}

export function CryptoOrderStatus(props: { status: CryptoPaymentStatus }) {
  const { t } = useTranslation()
  return (
    <StatusBadge
      variant={props.status === 'completed' ? 'success' : 'neutral'}
      label={t(STATUS_LABELS[props.status] ?? 'Unknown')}
    />
  )
}

export function CryptoOrderTable(props: {
  orders: CryptoPaymentOrder[]
  admin?: boolean
  busy?: boolean
  onSelect?: (order: CryptoPaymentOrder) => void
  onRetry?: (order: CryptoPaymentOrder) => void
  onCloseReview?: (order: CryptoPaymentOrder) => void
}) {
  const { t } = useTranslation()
  const columns: StaticDataTableColumn<CryptoPaymentOrder>[] = [
    {
      id: 'order',
      header: t('Order number'),
      cell: (order) => (
        <div className='min-w-0'>
          <div className='flex items-center gap-1'>
            <code className='max-w-36 truncate text-xs' title={order.id}>
              {order.id}
            </code>
            <CopyButton value={order.id} size='sm' />
          </div>
          <p className='text-muted-foreground text-xs'>
            {formatTimestampToDate(order.created_at)}
          </p>
          {props.admin && (
            <p className='text-muted-foreground text-xs'>
              {t('User ID')}: {order.user_id}
            </p>
          )}
        </div>
      ),
    },
    {
      id: 'amount',
      header: t('Payment amount'),
      cell: (order) => (
        <span className='tabular-nums'>
          {order.amount} {order.currency}
        </span>
      ),
    },
    {
      id: 'credit',
      header: t('Wallet credit'),
      cell: (order) => (
        <span className='tabular-nums'>
          {formatCurrencyFromUSD(Number(order.credit_usd), {
            digitsLarge: 6,
            digitsSmall: 8,
          })}
        </span>
      ),
    },
    {
      id: 'status',
      header: t('Status'),
      cell: (order) => (
        <div className='space-y-1'>
          <CryptoOrderStatus status={order.status} />
          {props.admin && order.last_error && (
            <p className='text-muted-foreground max-w-52 text-xs whitespace-normal'>
              {t(order.last_error)}
            </p>
          )}
        </div>
      ),
    },
    {
      id: 'actions',
      header: t('Actions'),
      cell: (order) => (
        <div className='flex gap-2'>
          {props.onSelect && (
            <Button
              variant='outline'
              size='sm'
              onClick={() => props.onSelect?.(order)}
            >
              {t('Details')}
            </Button>
          )}
          {props.onRetry && order.status === 'paid' && (
            <Button
              variant='outline'
              size='sm'
              disabled={props.busy}
              onClick={() => props.onRetry?.(order)}
            >
              {t('Retry credit')}
            </Button>
          )}
          {props.onCloseReview && order.status === 'manual_review' && (
            <Button
              variant='outline'
              size='sm'
              disabled={props.busy}
              onClick={() => props.onCloseReview?.(order)}
            >
              {t('Close after reconciliation')}
            </Button>
          )}
        </div>
      ),
    },
  ]
  return (
    <StaticDataTable
      columns={columns}
      data={props.orders}
      getRowKey={(order) => order.id}
      tableProps={{ 'aria-label': t('Crypto payment orders') }}
      emptyContent={t('No crypto payment orders yet')}
    />
  )
}
