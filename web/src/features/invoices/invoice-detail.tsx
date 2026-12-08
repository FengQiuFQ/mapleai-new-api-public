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
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Dialog } from '@/components/dialog'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'
import { SecureVerificationDialog } from '@/features/auth/secure-verification/components/secure-verification-dialog'
import { formatQuota } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { useAuthStore } from '@/stores/auth-store'

import {
  downloadInvoice,
  getInvoice,
  INVOICE_QUERY_KEY,
  syncInvoice,
} from './api'
import { InvoiceStatusBadge } from './invoice-status'
import { useInvoiceLifecycle } from './use-invoice-lifecycle'
import { useInvoiceOperation } from './use-invoice-operation'

export function InvoiceDetail(props: {
  id: number
  admin?: boolean
  onClose: () => void
}) {
  const { t } = useTranslation()
  const userId = useAuthStore((state) => state.auth.user?.id)
  const sessionId = useAuthStore((state) => state.auth.session?.sid)
  const actor = useAuthStore(
    (state) => `${state.auth.user?.role}:${state.auth.user?.subsite_id}`
  )
  const client = useQueryClient()
  const lifecycle = useInvoiceLifecycle()
  const operation = useInvoiceOperation()
  const [busy, setBusy] = useState(false)
  const [action, setAction] = useState<'approve' | 'reject' | 'cancel' | null>(
    null
  )
  const [reason, setReason] = useState('')
  const [actionVersion, setActionVersion] = useState(0)
  const detail = useQuery({
    queryKey: [
      ...INVOICE_QUERY_KEY,
      userId,
      sessionId,
      actor,
      props.admin ? 'admin' : 'self',
      props.id,
    ],
    queryFn: ({ signal }) => getInvoice(props.id, Boolean(props.admin), signal),
  })
  const invoice = detail.data
  async function refresh() {
    if (busy || operation.busy || !invoice) return
    const attempt = lifecycle.begin()
    setBusy(true)
    try {
      const result = props.admin
        ? await operation.run('sync', invoice.id, { version: invoice.version })
        : await syncInvoice(invoice.id, false, attempt.signal)
      if (result && attempt.valid()) {
        await client.invalidateQueries({ queryKey: INVOICE_QUERY_KEY })
      }
    } catch (error) {
      if (attempt.valid()) handleServerError(error)
    } finally {
      if (attempt.valid()) setBusy(false)
      attempt.finish()
    }
  }
  async function download(format: 'pdf' | 'original') {
    if (busy || !invoice?.downloadable) return
    const attempt = lifecycle.begin()
    setBusy(true)
    try {
      await downloadInvoice(
        invoice.id,
        Boolean(props.admin),
        attempt.signal,
        format
      )
    } catch (error) {
      if (attempt.valid()) handleServerError(error)
    } finally {
      if (attempt.valid()) setBusy(false)
      attempt.finish()
    }
  }
  async function perform() {
    if (!invoice || !action) return
    const selectedAction = action
    const attempt = lifecycle.begin()
    setAction(null)
    try {
      const result = await operation.run(selectedAction, invoice.id, {
        version: actionVersion,
        ...(selectedAction === 'approve' ? {} : { reason: reason.trim() }),
      })
      if (result && attempt.valid()) {
        await client.invalidateQueries({ queryKey: INVOICE_QUERY_KEY })
      }
    } catch (error) {
      if (attempt.valid()) handleServerError(error)
    } finally {
      attempt.finish()
    }
  }
  const labels = {
    approve: 'Approve invoice',
    reject: 'Reject invoice',
    cancel: 'Cancel invoice',
  } as const
  return (
    <>
      <Dialog
        open
        onOpenChange={(open) => {
          if (!open) props.onClose()
        }}
        title={t('Invoice details')}
        description={invoice?.invoice_no}
      >
        {detail.isLoading && <LoadingState />}
        {!detail.isLoading && (detail.isError || !invoice) && (
          <ErrorState onRetry={() => void detail.refetch()} />
        )}
        {!detail.isLoading && !detail.isError && invoice && (
          <div className='space-y-4'>
            <InvoiceStatusBadge
              status={invoice.status}
              redFlushStatus={invoice.red_flush_status}
            />
            {['UNKNOWN', 'SUBMITTING'].includes(invoice.status) && (
              <p className='text-muted-foreground text-sm' role='status'>
                {t(
                  'The invoice issuer may have received this request. Synchronize its status before taking another action.'
                )}
              </p>
            )}
            <dl className='grid grid-cols-[auto_1fr] gap-x-4 gap-y-2 text-sm'>
              <dt className='text-muted-foreground'>
                {t('Invoice purchaser')}
              </dt>
              <dd className='break-words'>{invoice.buyer_name}</dd>
              <dt className='text-muted-foreground'>
                {t('Tax identification number')}
              </dt>
              <dd className='break-words'>{invoice.buyer_tax_id || '—'}</dd>
              <dt className='text-muted-foreground'>{t('Invoice category')}</dt>
              <dd>
                {t(
                  invoice.category === 'special'
                    ? 'Special invoice'
                    : 'Ordinary invoice'
                )}
              </dd>
              <dt className='text-muted-foreground'>{t('Invoice seller')}</dt>
              <dd>
                {t(
                  invoice.seller === 'tech'
                    ? 'Technology services'
                    : 'Default seller'
                )}
              </dd>
              <dt className='text-muted-foreground'>{t('Tax rate')}</dt>
              <dd>
                {invoice.tax_rate === 'EXEMPT'
                  ? t('Tax exempt')
                  : `${invoice.tax_rate.replace(/%$/, '')}%`}
              </dd>
              <dt className='text-muted-foreground'>{t('Invoice item')}</dt>
              <dd>{invoice.item_name}</dd>
              {invoice.specification && (
                <>
                  <dt className='text-muted-foreground'>
                    {t('Specification')}
                  </dt>
                  <dd className='break-words'>{invoice.specification}</dd>
                </>
              )}
              {invoice.unit && (
                <>
                  <dt className='text-muted-foreground'>{t('Unit')}</dt>
                  <dd>{invoice.unit}</dd>
                </>
              )}
              {invoice.remark && (
                <>
                  <dt className='text-muted-foreground'>{t('Remark')}</dt>
                  <dd className='break-words whitespace-pre-wrap'>
                    {invoice.remark}
                  </dd>
                </>
              )}
              <dt className='text-muted-foreground'>{t('Invoice amount')}</dt>
              <dd className='tabular-nums'>{invoice.invoice_amount_cny} CNY</dd>
              <dt className='text-muted-foreground'>{t('Service fee')}</dt>
              <dd className='tabular-nums'>
                {invoice.fee_amount_cny} CNY{' '}
                {invoice.fee_refunded && (
                  <span className='text-muted-foreground'>
                    ({t('Refunded')})
                  </span>
                )}
              </dd>
              <dt className='text-muted-foreground'>{t('Wallet deduction')}</dt>
              <dd className='tabular-nums'>{formatQuota(invoice.fee_quota)}</dd>
            </dl>
            {invoice.sources && invoice.sources.length > 0 && (
              <section className='space-y-2'>
                <h4 className='text-sm font-medium'>
                  {t('Invoice source records')}
                </h4>
                <ul className='max-h-48 space-y-2 overflow-y-auto text-sm'>
                  {invoice.sources.map((source) => (
                    <li
                      key={source.id}
                      className='flex flex-wrap justify-between gap-2 rounded-lg border p-2'
                    >
                      <span className='min-w-0 break-all'>
                        {source.reference}
                      </span>
                      <span className='tabular-nums'>
                        {source.amount_cny} CNY ·{' '}
                        {formatQuota(source.credited_quota)}
                      </span>
                    </li>
                  ))}
                </ul>
              </section>
            )}
            {invoice.reject_reason && (
              <p className='text-destructive text-sm' role='status'>
                {invoice.reject_reason}
              </p>
            )}
            {invoice.last_error && (
              <p className='text-muted-foreground text-sm' role='status'>
                {t(invoice.last_error)}
              </p>
            )}
            <div className='flex flex-wrap gap-2'>
              <Button
                variant='outline'
                disabled={busy || operation.busy}
                onClick={() => void refresh()}
              >
                {t('Synchronize invoice status')}
              </Button>
              {invoice.downloadable &&
                invoice.status === 'COMPLETED' &&
                invoice.red_flush_status !== 'COMPLETED' && (
                  <Button
                    disabled={busy || operation.busy}
                    onClick={() => void download('pdf')}
                  >
                    {t('Download invoice PDF')}
                  </Button>
                )}
              {invoice.downloadable &&
                invoice.status === 'COMPLETED' &&
                invoice.red_flush_status !== 'COMPLETED' && (
                  <Button
                    variant='outline'
                    disabled={busy || operation.busy}
                    onClick={() => void download('original')}
                  >
                    {t('Download original invoice')}
                  </Button>
                )}
              {props.admin && invoice.status === 'PENDING_REVIEW' && (
                <>
                  <Button
                    disabled={busy || operation.busy}
                    onClick={() => {
                      setActionVersion(invoice.version)
                      setAction('approve')
                    }}
                  >
                    {t(labels.approve)}
                  </Button>
                  <Button
                    variant='outline'
                    disabled={busy || operation.busy}
                    onClick={() => {
                      setReason('')
                      setActionVersion(invoice.version)
                      setAction('reject')
                    }}
                  >
                    {t(labels.reject)}
                  </Button>
                </>
              )}
              {props.admin &&
                ['QUEUED', 'PENDING'].includes(invoice.status) && (
                  <Button
                    variant='outline'
                    disabled={busy || operation.busy}
                    onClick={() => {
                      setReason('')
                      setActionVersion(invoice.version)
                      setAction('cancel')
                    }}
                  >
                    {t(labels.cancel)}
                  </Button>
                )}
            </div>
          </div>
        )}
      </Dialog>
      <ConfirmDialog
        open={Boolean(action)}
        onOpenChange={(open) => {
          if (!open) setAction(null)
        }}
        title={t(action ? labels[action] : 'Invoice review')}
        desc={t(
          'This action applies to the current invoice version. Changed records require a fresh review.'
        )}
        disabled={action !== 'approve' && !reason.trim()}
        isLoading={operation.busy}
        handleConfirm={() => void perform()}
      >
        {action && action !== 'approve' && (
          <div className='space-y-2'>
            <Label htmlFor='invoice-review-reason'>{t('Reason')}</Label>
            <Textarea
              id='invoice-review-reason'
              value={reason}
              onChange={(event) => setReason(event.target.value)}
              maxLength={120}
            />
          </div>
        )}
      </ConfirmDialog>
      <SecureVerificationDialog {...operation.dialogProps} />
    </>
  )
}
