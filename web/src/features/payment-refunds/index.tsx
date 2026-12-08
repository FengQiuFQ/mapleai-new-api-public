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
import axios from 'axios'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import {
  StaticDataTable,
  type StaticDataTableColumn,
} from '@/components/data-table'
import { Dialog } from '@/components/dialog'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Textarea } from '@/components/ui/textarea'
import { SecureVerificationDialog } from '@/features/auth/secure-verification/components/secure-verification-dialog'
import type { VerificationOperation } from '@/features/auth/secure-verification/types'
import { WalletSection } from '@/features/wallet/components/wallet-section'
import {
  dialogDraftStorage,
  DIALOG_DRAFT_PREFIX,
} from '@/lib/dialog-draft-storage'
import { AuthOperationError } from '@/lib/secure-verification'
import { useAuthStore } from '@/stores/auth-store'

import {
  REFUND_QUERY_KEY,
  readRefunds,
  writeRefund,
  saveRefundConfig,
  type PaymentRefund,
  type RefundConfig,
  type RefundRequest,
  type RefundSource,
  type RefundState,
} from './api'
import { displayToNativeAmount } from './money'
import { useRefundOperation } from './use-refund-operation'

const stateLabels: Record<RefundState, string> = {
  pending_review: 'Pending review',
  submitting: 'Processing',
  pending: 'Waiting for reconciliation',
  unknown: 'Waiting for reconciliation',
  completed: 'Completed',
  failed: 'Failed',
  rejected: 'Rejected',
  cancelled: 'Cancelled',
}
type RefundAction = {
  row: PaymentRefund
  action: 'cancel' | 'approve' | 'reject' | 'reconcile'
}
const memoryAttempts = new Map<string, string>()

export function PaymentRefundSection(props: { admin?: boolean }) {
  const user = useAuthStore((state) => state.auth.user)
  const session = useAuthStore((state) => state.auth.session?.sid)
  return (
    <PaymentRefundContent
      key={`${user?.id}:${session}:${user?.role}:${user?.subsite_id}:${props.admin}`}
      admin={props.admin}
    />
  )
}

function PaymentRefundContent(props: { admin?: boolean }) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const user = useAuthStore((state) => state.auth.user?.id)
  const session = useAuthStore((state) => state.auth.session?.sid)
  const role = useAuthStore((state) => state.auth.user?.role)
  const subsiteID = useAuthStore((state) => state.auth.user?.subsite_id)
  const actorScope = `${user}:${session}:${role}:${subsiteID}`
  const [creating, setCreating] = useState(false)
  const [selected, setSelected] = useState<RefundAction | null>(null)
  const [reason, setReason] = useState('')
  const operation = useRefundOperation()
  const path = `${props.admin ? 'admin' : 'user'}/payment-refunds`
  const queryKey = [...REFUND_QUERY_KEY, actorScope, props.admin]
  const history = useQuery({
    queryKey,
    enabled: Boolean(user && session),
    retry: false,
    queryFn: ({ signal }) =>
      readRefunds<{ items: PaymentRefund[] }>(path, signal),
  })
  const refresh = () => client.invalidateQueries({ queryKey })
  async function performAction() {
    if (!selected) return
    const { row, action } = selected
    const body =
      action === 'reject'
        ? { version: row.version, reason: reason.trim() }
        : { version: row.version }
    let proof: VerificationOperation | undefined
    if (props.admin && action === 'reject') {
      proof = {
        scope: 'payment.refund.reject',
        context: {
          refund_id: row.id,
          version: row.version,
          reason: reason.trim(),
        },
      }
    }
    if (props.admin && action === 'approve') {
      proof = {
        scope: 'payment.refund.approve',
        context: { refund_id: row.id, version: row.version },
      }
    }
    if (props.admin && action === 'reconcile') {
      proof = {
        scope: 'payment.refund.reconcile',
        context: { refund_id: row.id, version: row.version },
      }
    }
    const result = await operation.run(
      (signal, token) =>
        writeRefund<PaymentRefund>(
          `${path}/${row.id}/${action}`,
          body,
          signal,
          token
        ),
      proof
    )
    if (result) setSelected(null)
    await refresh()
  }
  const columns: StaticDataTableColumn<PaymentRefund>[] = [
    {
      id: 'source',
      header: t('Order'),
      cell: (row) => `${row.source_kind}:${row.source_id}`,
    },
    {
      id: 'amount',
      header: t('Amount'),
      cell: (row) => `${row.display_amount} ${row.currency}`,
    },
    {
      id: 'state',
      header: t('Status'),
      cell: (row) => (
        <Badge variant='outline'>{t(stateLabels[row.state])}</Badge>
      ),
    },
    {
      id: 'reason',
      header: t('Reason'),
      cell: (row) => row.review_note || row.reason,
    },
    {
      id: 'actions',
      header: t('Actions'),
      cell: (row) => {
        const actions: RefundAction['action'][] = []
        if (row.state === 'pending_review') {
          actions.push(
            ...(props.admin
              ? (['approve', 'reject'] as const)
              : (['cancel'] as const))
          )
        }
        if (
          props.admin &&
          ['unknown', 'pending', 'submitting'].includes(row.state)
        ) {
          actions.push('reconcile')
        }
        const labels = {
          cancel: 'Cancel refund',
          approve: 'Approve',
          reject: 'Reject',
          reconcile: 'Reconcile',
        }
        return (
          <div className='flex gap-2'>
            {actions.map((action) => (
              <Button
                key={action}
                variant='outline'
                size='sm'
                disabled={
                  operation.busy || history.isFetching || history.isError
                }
                onClick={() => {
                  setReason('')
                  setSelected({ row, action })
                }}
              >
                {t(labels[action])}
              </Button>
            ))}
          </div>
        )
      },
    },
  ]
  return (
    <WalletSection
      headingId={props.admin ? 'admin-payment-refunds' : 'payment-refunds'}
      title={t('Payment refunds')}
      description={t(
        'Refunds use the original payment and reserve the corresponding balance or subscription time.'
      )}
    >
      <div className='flex gap-2'>
        <Button variant='outline' onClick={() => setCreating(true)}>
          {t('Request refund')}
        </Button>
        <Button
          variant='outline'
          disabled={history.isFetching}
          onClick={() => {
            void refresh()
          }}
        >
          {t('Refresh')}
        </Button>
      </div>
      {history.isLoading && <LoadingState />}
      {history.isError && (
        <ErrorState
          onRetry={() => {
            void refresh()
          }}
        />
      )}
      {history.data && (
        <StaticDataTable
          columns={columns}
          data={history.data.items}
          getRowKey={(row) => row.id}
          emptyContent={t('No refund requests')}
        />
      )}
      {props.admin && <RefundConfiguration key={`config:${actorScope}`} />}
      {creating && (
        <RefundRequestDialog
          key={`request:${actorScope}`}
          admin={props.admin === true}
          path={path}
          scope={actorScope}
          refunds={history.data?.items ?? []}
          onClose={() => setCreating(false)}
          onRefresh={refresh}
        />
      )}
      <ConfirmDialog
        open={selected !== null}
        onOpenChange={(open) => {
          if (!open) setSelected(null)
        }}
        title={t('Confirm refund operation')}
        desc={t(
          'The operation uses this refund version. Refresh if its state has changed.'
        )}
        isLoading={operation.busy}
        disabled={selected?.action === 'reject' && reason.trim().length === 0}
        handleConfirm={() => {
          void performAction()
        }}
      >
        {selected?.action === 'reject' && (
          <div className='space-y-2'>
            <Label htmlFor='refund-rejection'>{t('Reason')}</Label>
            <Textarea
              id='refund-rejection'
              value={reason}
              maxLength={500}
              onChange={(event) => setReason(event.target.value)}
            />
          </div>
        )}
      </ConfirmDialog>
      <SecureVerificationDialog {...operation.dialogProps} />
    </WalletSection>
  )
}

function RefundRequestDialog(props: {
  admin: boolean
  path: string
  scope: string
  refunds: PaymentRefund[]
  onClose: () => void
  onRefresh: () => Promise<void>
}) {
  const { t } = useTranslation()
  const operation = useRefundOperation()
  const [kind, setKind] = useState('topup')
  const [sourceId, setSourceId] = useState('')
  const [amount, setAmount] = useState('')
  const [reason, setReason] = useState('')
  const [force, setForce] = useState(false)
  const [deduct, setDeduct] = useState(true)
  const [error, setError] = useState('')
  const [revision, setRevision] = useState(0)
  const source = useQuery({
    queryKey: [...REFUND_QUERY_KEY, props.scope, 'source', kind, sourceId],
    enabled: /^[1-9]\d*$/.test(sourceId),
    retry: false,
    queryFn: ({ signal }) =>
      readRefunds<RefundSource>(
        `user/payment-refunds/source?source_kind=${kind}&source_id=${encodeURIComponent(sourceId)}`,
        signal
      ),
  })
  const attemptScope = `${DIALOG_DRAFT_PREFIX}${props.scope}:refund:${kind}:${sourceId}`
  let attemptKey: string | null = null
  try {
    attemptKey = dialogDraftStorage()?.getItem(attemptScope) ?? null
  } catch {
    /* Storage can be disabled. */
  }
  attemptKey = attemptKey ?? memoryAttempts.get(attemptScope) ?? null
  const found = props.refunds.some((row) => row.request_key === attemptKey)
  const pending = attemptKey !== null && !found
  async function request() {
    if (
      !source.data ||
      pending ||
      found ||
      source.isFetching ||
      source.isError ||
      operation.busy
    ) {
      return
    }
    setError('')
    let nativeAmount: string
    try {
      nativeAmount = displayToNativeAmount(
        amount.trim(),
        source.data.amount_unit,
        source.data.currency_exponent
      )
    } catch {
      setError(t('Enter a valid refund amount'))
      return
    }
    const requestKey = crypto.randomUUID()
    const input: RefundRequest = {
      source_kind: kind,
      source_id: sourceId,
      amount: nativeAmount,
      reason: reason.trim(),
      idempotency_key: requestKey,
      force: props.admin && force,
      deduct: !props.admin || deduct,
    }
    const result = await operation.run(
      async (signal, proof) => {
        memoryAttempts.set(attemptScope, requestKey)
        try {
          dialogDraftStorage()?.setItem(attemptScope, requestKey)
        } catch {
          /* Keep the in-memory request marker. */
        }
        setRevision((value) => value + 1)
        try {
          return await writeRefund<PaymentRefund>(
            props.path,
            input,
            signal,
            proof
          )
        } catch (error) {
          // A definitive application rejection rolled back the hold. A lost or
          // server-error response retains the original request marker.
          if (
            error instanceof AuthOperationError &&
            axios.isAxiosError(error.cause) &&
            [400, 403, 404, 409, 422].includes(
              error.cause.response?.status ?? 0
            )
          ) {
            memoryAttempts.delete(attemptScope)
            try {
              dialogDraftStorage()?.removeItem(attemptScope)
            } catch {
              /* Disabled storage uses the in-memory marker. */
            }
            if (!signal.aborted) setRevision((value) => value + 1)
          }
          throw error
        }
      },
      props.admin
        ? { scope: 'payment.refund.request', context: { ...input } }
        : undefined
    )
    await props.onRefresh()
    if (result) {
      memoryAttempts.delete(attemptScope)
      try {
        dialogDraftStorage()?.removeItem(attemptScope)
      } catch {
        /* The readback still identifies the request. */
      }
      props.onClose()
    }
  }
  return (
    <>
      <Dialog
        open
        title={t('Request refund')}
        onOpenChange={(open) => {
          if (!open) props.onClose()
        }}
        footer={
          <Button
            disabled={
              operation.busy ||
              pending ||
              found ||
              source.isFetching ||
              source.isError ||
              !source.data?.refund_supported ||
              !amount.trim() ||
              !reason.trim()
            }
            onClick={() => {
              void request()
            }}
          >
            {t('Request refund')}
          </Button>
        }
      >
        <div className='space-y-4' data-attempt-revision={revision}>
          <div className='grid grid-cols-2 gap-3'>
            <div className='space-y-2'>
              <Label htmlFor='refund-kind'>{t('Order type')}</Label>
              <NativeSelect
                id='refund-kind'
                value={kind}
                onChange={(event) => setKind(event.target.value)}
              >
                <NativeSelectOption value='topup'>
                  {t('Top-up')}
                </NativeSelectOption>
                <NativeSelectOption value='subscription'>
                  {t('Subscription')}
                </NativeSelectOption>
              </NativeSelect>
            </div>
            <div className='space-y-2'>
              <Label htmlFor='refund-source'>{t('Order ID')}</Label>
              <Input
                id='refund-source'
                value={sourceId}
                inputMode='numeric'
                onChange={(event) => setSourceId(event.target.value)}
              />
            </div>
          </div>
          {source.isFetching && <LoadingState />}
          {source.isError && (
            <ErrorState
              onRetry={() => {
                void source.refetch()
              }}
            />
          )}
          {source.data && (
            <p className='text-muted-foreground text-sm'>
              {t('Paid')}: {source.data.display_paid_amount}{' '}
              {source.data.currency} · {t('Refunded')}:{' '}
              {source.data.display_refunded_amount} {source.data.currency}
            </p>
          )}
          <div className='space-y-2'>
            <Label htmlFor='refund-amount'>{t('Refund amount')}</Label>
            <Input
              id='refund-amount'
              inputMode='decimal'
              value={amount}
              onChange={(event) => setAmount(event.target.value)}
            />
          </div>
          <div className='space-y-2'>
            <Label htmlFor='refund-reason'>{t('Reason')}</Label>
            <Textarea
              id='refund-reason'
              value={reason}
              maxLength={500}
              onChange={(event) => setReason(event.target.value)}
            />
          </div>
          {props.admin && (
            <>
              <label className='flex items-center gap-2'>
                <Checkbox
                  checked={force}
                  onCheckedChange={(value) => setForce(value === true)}
                />
                {t('Force refund when the reserved funds are insufficient')}
              </label>
              <label className='flex items-center gap-2'>
                <Checkbox
                  checked={deduct}
                  onCheckedChange={(value) => setDeduct(value === true)}
                />
                {t('Deduct the corresponding balance or subscription time')}
              </label>
            </>
          )}
          {error && (
            <p role='alert' className='text-destructive text-sm'>
              {error}
            </p>
          )}
          {pending && (
            <div className='space-y-2'>
              <p role='status' className='text-muted-foreground text-sm'>
                {t(
                  'The refund result is unknown. Refresh its status before another submission.'
                )}
              </p>
              <Button
                variant='outline'
                onClick={() => {
                  void props.onRefresh()
                }}
              >
                {t('Refresh')}
              </Button>
            </div>
          )}
          {found && (
            <div className='space-y-2'>
              <p role='status'>
                {t(
                  'The original refund request was found. Close this dialog to manage it.'
                )}
              </p>
              <Button
                variant='outline'
                onClick={() => {
                  memoryAttempts.delete(attemptScope)
                  try {
                    dialogDraftStorage()?.removeItem(attemptScope)
                  } catch {
                    /* The request has been reconciled by its exact key. */
                  }
                  props.onClose()
                }}
              >
                {t('Close')}
              </Button>
            </div>
          )}
        </div>
      </Dialog>
      <SecureVerificationDialog {...operation.dialogProps} />
    </>
  )
}

function RefundConfiguration() {
  const { t } = useTranslation()
  const user = useAuthStore((state) => state.auth.user?.id)
  const session = useAuthStore((state) => state.auth.session?.sid)
  const role = useAuthStore((state) => state.auth.user?.role)
  const subsiteID = useAuthStore((state) => state.auth.user?.subsite_id)
  const operation = useRefundOperation()
  const [draft, setDraft] = useState<RefundConfig | null>(null)
  const query = useQuery({
    queryKey: [...REFUND_QUERY_KEY, user, session, role, subsiteID, 'config'],
    retry: false,
    queryFn: ({ signal }) =>
      readRefunds<RefundConfig>('admin/payment-refunds/config', signal),
  })
  const current = draft ?? query.data
  if (query.isLoading) return <LoadingState />
  if (query.isError || !current) {
    return (
      <ErrorState
        onRetry={() => {
          void query.refetch()
        }}
      />
    )
  }
  const fields = {
    stripe_enabled: 'Enable Stripe refunds',
    epay_enabled: 'Enable Epay refunds',
    allow_user_refund: 'Allow users to request refunds',
    allow_subsite_refund: 'Allow subsite owners to request refunds',
  } as const
  async function save() {
    if (!current || query.isFetching || query.isError) return
    let dispatched = false
    await operation.run(
      (signal, proof) => {
        dispatched = true
        return saveRefundConfig(current, signal, proof)
      },
      { scope: 'payment.refund.config', context: { ...current } }
    )
    if (dispatched) {
      setDraft(null)
      await query.refetch()
    }
  }
  return (
    <div className='space-y-3 border-t pt-4'>
      {Object.entries(fields).map(([field, label]) => (
        <label key={field} className='flex items-center gap-2'>
          <Checkbox
            checked={current[field as keyof typeof fields]}
            disabled={operation.busy || query.isFetching}
            onCheckedChange={(checked) =>
              setDraft({ ...current, [field]: checked === true })
            }
          />
          {t(label)}
        </label>
      ))}
      <Button
        variant='outline'
        disabled={operation.busy || query.isFetching || draft === null}
        onClick={() => {
          void save()
        }}
      >
        {t('Save refund settings')}
      </Button>
      <SecureVerificationDialog {...operation.dialogProps} />
    </div>
  )
}
