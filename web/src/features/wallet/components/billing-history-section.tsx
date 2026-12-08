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
import {
  ChevronLeft,
  ChevronRight,
  Receipt,
  RefreshCw,
  Search,
} from 'lucide-react'
import { useState, type Ref } from 'react'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { CopyButton } from '@/components/copy-button'
import {
  StaticDataTable,
  type StaticDataTableColumn,
} from '@/components/data-table'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { StatusBadge } from '@/components/status-badge'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  InputGroup,
  InputGroupAddon,
  InputGroupInput,
} from '@/components/ui/input-group'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Skeleton } from '@/components/ui/skeleton'
import { formatCurrencyFromUSD } from '@/lib/currency'
import { formatNumber } from '@/lib/format'
import { cn } from '@/lib/utils'

import { useBillingHistory } from '../hooks/use-billing-history'
import {
  getStatusConfig,
  getPaymentMethodName,
  formatTimestamp,
} from '../lib/billing'
import type { TopupRecord } from '../types'
import { WalletSection } from './wallet-section'

interface BillingHistorySectionProps {
  /** The section element, so the page can bring the history into view */
  sectionRef?: Ref<HTMLElement>
}

const PAGE_SIZES = [10, 20, 50, 100] as const
const SKELETON_ROWS = ['first', 'second', 'third', 'fourth', 'fifth'] as const
const NUMERIC_HEADER_CLASS_NAME = 'text-right'
const NUMERIC_CELL_CLASS_NAME = 'text-right tabular-nums'

/**
 * Top-up orders, newest first: order number and time, method, amounts and
 * status. Administrators see every user's orders and can complete a pending one.
 */
export function BillingHistorySection(props: BillingHistorySectionProps) {
  const { t } = useTranslation()
  const history = useBillingHistory()
  const [confirmTradeNo, setConfirmTradeNo] = useState<string | null>(null)

  const completeOrder = history.handleCompleteOrder
  const totalPages = Math.ceil(history.total / history.pageSize)
  const hasRecords = history.records.length > 0
  // Nothing was ever ordered: one calm line instead of an empty table.
  const neverOrdered =
    !history.loading && !history.loadError && !hasRecords && !history.keyword

  const handleConfirmComplete = async () => {
    if (!confirmTradeNo) return
    const success = await completeOrder(confirmTradeNo)
    if (success) {
      setConfirmTradeNo(null)
    }
  }

  const columns: StaticDataTableColumn<TopupRecord>[] = [
    {
      id: 'order',
      header: t('Order number'),
      cell: (record) => (
        <div className='flex min-w-0 flex-col gap-0.5'>
          <div className='flex min-w-0 items-center gap-1'>
            <code className='truncate font-mono' title={record.trade_no}>
              {record.trade_no}
            </code>
            <CopyButton
              value={record.trade_no}
              className='size-6'
              iconClassName='size-3'
            />
            {history.isAdmin && record.user_id != null && (
              <StatusBadge
                label={`${t('User ID')}: ${record.user_id}`}
                variant='neutral'
                size='sm'
                copyText={String(record.user_id)}
              />
            )}
          </div>
          <span data-table-text='secondary' className='text-muted-foreground'>
            {formatTimestamp(record.create_time)}
          </span>
        </div>
      ),
    },
    {
      id: 'method',
      header: t('Payment Method'),
      cell: (record) => getPaymentMethodName(record.payment_method, t),
    },
    {
      id: 'amount',
      header: t('Amount'),
      className: NUMERIC_HEADER_CLASS_NAME,
      cellClassName: NUMERIC_CELL_CLASS_NAME,
      cell: (record) =>
        formatCurrencyFromUSD(record.amount, {
          digitsLarge: 2,
          digitsSmall: 2,
          abbreviate: false,
        }),
    },
    {
      id: 'payment',
      header: t('Payment'),
      className: NUMERIC_HEADER_CLASS_NAME,
      cellClassName: NUMERIC_CELL_CLASS_NAME,
      cell: (record) => formatNumber(record.money),
    },
    {
      id: 'status',
      header: t('Status'),
      cell: (record) => (
        <Badge
          variant={record.status === 'pending' ? 'warning' : 'outline'}
          className={cn(record.status === 'expired' && 'text-muted-foreground')}
        >
          {t(getStatusConfig(record.status).label)}
        </Badge>
      ),
    },
  ]
  if (history.isAdmin) {
    columns.push({
      id: 'actions',
      header: <span className='sr-only'>{t('Actions')}</span>,
      cellClassName: 'text-right',
      cell: (record) =>
        record.status === 'pending' ? (
          <Button
            size='sm'
            variant='outline'
            onClick={() => setConfirmTradeNo(record.trade_no)}
            disabled={history.completing}
          >
            {t('Complete Order')}
          </Button>
        ) : null,
    })
  }

  return (
    <WalletSection
      ref={props.sectionRef}
      headingId='wallet-history-heading'
      title={t('Top-up history')}
      description={t('Orders, amounts and payment status.')}
    >
      {neverOrdered ? (
        <EmptyState
          icon={Receipt}
          title={t('No billing records found')}
          description={t('Your transaction history will appear here')}
          bordered
          className='min-h-0 rounded-xl py-8'
        />
      ) : (
        <>
          <div className='flex items-center gap-2'>
            <InputGroup className='h-9 flex-1'>
              <InputGroupAddon>
                <Search aria-hidden='true' />
              </InputGroupAddon>
              <InputGroupInput
                aria-label={t('Search by order number...')}
                placeholder={t('Search by order number...')}
                value={history.keyword}
                onChange={(e) => history.handleSearch(e.target.value)}
              />
            </InputGroup>
            <Select
              items={PAGE_SIZES.map((size) => ({
                value: String(size),
                label: t(`${size} / page`),
              }))}
              value={history.pageSize.toString()}
              onValueChange={(value) =>
                value !== null &&
                history.handlePageSizeChange(Number.parseInt(value))
              }
            >
              <SelectTrigger className='h-9 w-[92px] sm:w-32'>
                <SelectValue />
              </SelectTrigger>
              <SelectContent alignItemWithTrigger={false}>
                <SelectGroup>
                  {PAGE_SIZES.map((size) => (
                    <SelectItem key={size} value={String(size)}>
                      {t(`${size} / page`)}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
            <Button
              variant='outline'
              size='icon-lg'
              aria-label={t('Refresh')}
              onClick={() => void history.refresh()}
              disabled={history.loading}
            >
              <RefreshCw className={cn(history.loading && 'animate-spin')} />
            </Button>
          </div>

          {history.loadError && (
            <div role='alert'>
              <ErrorState
                title={t('Failed to load billing history')}
                onRetry={() => void history.refresh()}
                className='min-h-0 rounded-xl border py-6'
              />
            </div>
          )}

          {history.loading && !hasRecords && (
            <div className='space-y-2 rounded-xl border p-3'>
              {SKELETON_ROWS.map((row) => (
                <Skeleton key={row} className='h-10 w-full' />
              ))}
            </div>
          )}
          {(!history.loading || hasRecords) &&
            (hasRecords || !history.loadError) && (
              <StaticDataTable
                className='bg-card rounded-xl'
                columns={columns}
                data={history.records}
                getRowKey={(record) => record.id}
                emptyContent={
                  <div className='text-muted-foreground'>
                    <p className='font-medium'>
                      {t('No billing records found')}
                    </p>
                    <p data-table-text='secondary' className='mt-1'>
                      {t('Try adjusting your search')}
                    </p>
                  </div>
                }
              />
            )}

          {!history.loading && !history.loadError && hasRecords && (
            <nav
              aria-label={t('Page')}
              className='flex flex-wrap items-center justify-between gap-2'
            >
              <p className='text-muted-foreground text-xs tabular-nums sm:text-sm'>
                {t('Showing')} {(history.page - 1) * history.pageSize + 1}-
                {Math.min(history.page * history.pageSize, history.total)}{' '}
                {t('of')} {history.total}
              </p>
              <div className='flex items-center gap-2'>
                <Button
                  variant='outline'
                  size='icon'
                  aria-label={t('Go to previous page')}
                  onClick={() => history.handlePageChange(history.page - 1)}
                  disabled={history.page <= 1}
                >
                  <ChevronLeft />
                </Button>
                <span
                  className='text-muted-foreground text-sm tabular-nums'
                  aria-live='polite'
                >
                  <span className='text-foreground font-medium'>
                    {history.page}
                  </span>{' '}
                  / {totalPages}
                </span>
                <Button
                  variant='outline'
                  size='icon'
                  aria-label={t('Go to next page')}
                  onClick={() => history.handlePageChange(history.page + 1)}
                  disabled={history.page >= totalPages}
                >
                  <ChevronRight />
                </Button>
              </div>
            </nav>
          )}
        </>
      )}

      <ConfirmDialog
        open={!!confirmTradeNo}
        onOpenChange={(open) => !open && setConfirmTradeNo(null)}
        title={t('Complete Order')}
        desc={t(
          'Are you sure you want to manually complete this order? The user will be credited with the corresponding quota.'
        )}
        confirmText={history.completing ? t('Processing...') : t('Confirm')}
        isLoading={history.completing}
        handleConfirm={handleConfirmComplete}
      />
    </WalletSection>
  )
}
