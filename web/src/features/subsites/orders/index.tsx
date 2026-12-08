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
import { useQuery } from '@tanstack/react-query'
import { useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { StaticDataTable } from '@/components/data-table'
import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Textarea } from '@/components/ui/textarea'
import { displayToNativeAmount } from '@/features/payment-refunds/money'
import { DIALOG_DRAFT_PREFIX, dialogDraftStorage } from '@/lib/dialog-draft-storage'
import { formatQuota } from '@/lib/format'

import { subsiteRead } from '../api'
import { ResourceState } from '../components/resource-table'
import type { ContentPage } from '../content/types'
import { useOperationLifetime } from '../hooks/use-operation-lifetime'
import { useSubsiteAction } from '../hooks/use-subsite-action'
import { useSubsiteQueryScope } from '../hooks/use-subsite-resource'
import type { SubsiteOrder, SubsiteRefund } from './types'

const noOperation = () => undefined
type RefundAttempt = { key: string; dispatched: boolean }
const attempts = new Map<string, RefundAttempt>()

// Only an opaque idempotency key and an uncertain-dispatch marker are retained.
// Closing a dialog must never turn an unknown write into a fresh submission.
function readAttempt(scope: string): RefundAttempt | undefined {
  const memory = attempts.get(scope)
  if (memory) return memory
  try {
    const raw = dialogDraftStorage()?.getItem(scope)
    if (raw) {
      const value: unknown = JSON.parse(raw)
      if (value && typeof value === 'object' && 'key' in value && typeof value.key === 'string' && 'dispatched' in value && typeof value.dispatched === 'boolean') {
        const attempt = { key: value.key, dispatched: value.dispatched }
        attempts.set(scope, attempt)
        return attempt
      }
    }
  } catch {
    // Disabled storage still preserves the write marker during this page visit.
  }
  return undefined
}
function saveAttempt(scope: string, attempt?: RefundAttempt) {
  if (attempt) attempts.set(scope, attempt)
  else attempts.delete(scope)
  try {
    const storage = dialogDraftStorage()
    if (attempt) storage?.setItem(scope, JSON.stringify(attempt))
    else storage?.removeItem(scope)
  } catch {
    // The in-memory marker continues to prevent a duplicate write.
  }
}

export function SubsiteOrders({ siteId = 0, active = false }: { siteId?: number; active?: boolean } = {}) {
  const { t } = useTranslation()
  const scope = useSubsiteQueryScope()
  const [activation, setActivation] = useState(0)
  const [kind, setKind] = useState('')
  const [search, setSearch] = useState('')
  const [page, setPage] = useState(1)
  const [opened, setOpened] = useState<string | null>(null)
  useOperationLifetime(noOperation, () => {
    setOpened(null)
    setActivation((value) => value + 1)
  })
  const path = `/subsite-admin/orders?p=${page}&page_size=20&kind=${kind}&search=${encodeURIComponent(search)}`
  const query = useQuery({
    queryKey: ['subsites', ...scope, siteId, activation, path],
    queryFn: ({ signal }) => subsiteRead<ContentPage<SubsiteOrder>>(path, signal),
    retry: false,
  })
  return <div className='space-y-4'>
    <div className='flex flex-wrap gap-2'>
      <Input className='sm:max-w-sm' aria-label={t('Search orders by username or order ID')} value={search} onChange={(event) => { setSearch(event.target.value); setPage(1) }} />
      <NativeSelect aria-label={t('Order type')} value={kind} onChange={(event) => { setKind(event.target.value); setPage(1) }}>
        {[
          ['', 'All orders'], ['topup', 'Balance top-up'], ['subscription', 'Subscription'],
          ['crypto', 'Crypto payment'], ['chain', 'On-chain deposit'],
        ].map(([value, label]) => <NativeSelectOption key={value} value={value}>{t(label)}</NativeSelectOption>)}
      </NativeSelect>
    </div>
    <ResourceState query={query}><StaticDataTable data={query.data?.items ?? []} getRowKey={(row) => row.key} emptyContent={t('No orders')}
      columns={[
        { id: 'id', header: t('Order ID'), cell: (row) => <Button variant='link' className='font-mono text-xs' onClick={() => setOpened(row.key)}>{row.key}</Button> },
        { id: 'user', header: t('User'), cell: (row) => row.username },
        { id: 'status', header: t('Status'), cell: (row) => t(row.status) },
        { id: 'paid', header: t('Paid amount'), cell: (row) => row.display_paid_amount ? `${row.display_paid_amount} ${row.currency}` : '—' },
        { id: 'quota', header: t('Credited balance'), cell: (row) => formatQuota(row.credited_quota) },
        { id: 'created', header: t('Created'), cell: (row) => new Date(row.created_at * 1000).toLocaleString() },
      ]} /></ResourceState>
    <div className='flex items-center justify-end gap-2'>
      <Button variant='outline' size='sm' disabled={page === 1 || query.isFetching} onClick={() => setPage(page - 1)}>{t('Previous')}</Button>
      <span>{page}</span>
      <Button variant='outline' size='sm' disabled={page * 20 >= (query.data?.total ?? 0) || query.isFetching} onClick={() => setPage(page + 1)}>{t('Next')}</Button>
    </div>
    {opened && <SubsiteOrderDetail key={`${siteId}:${activation}:${opened}`} orderKey={opened} siteId={siteId} active={active} activation={activation} onClose={() => setOpened(null)} />}
  </div>
}

function SubsiteOrderDetail({ orderKey, siteId, active, activation, onClose }: { orderKey: string; siteId: number; active: boolean; activation: number; onClose: () => void }) {
  const { t } = useTranslation()
  const scope = useSubsiteQueryScope()
  const actions = useSubsiteAction()
  const lifetime = useOperationLifetime(noOperation, onClose)
  const writing = useRef(false)
  const [pending, setPending] = useState(false)
  const [amount, setAmount] = useState('')
  const [reason, setReason] = useState('')
  const [error, setError] = useState('')
  const [, setAttemptRevision] = useState(0)
  const draftScope = `${DIALOG_DRAFT_PREFIX}${scope[0] ?? 'anonymous'}:subsite-refund:${JSON.stringify([scope, siteId, orderKey])}`
  const requestScope = `${draftScope}:request`
  const requestAttempt = readAttempt(requestScope)
  const path = `/subsite-admin/orders/${encodeURIComponent(orderKey)}`
  const query = useQuery({
    queryKey: ['subsites', ...scope, siteId, activation, path],
    queryFn: ({ signal }) => subsiteRead<{ order: SubsiteOrder; user_balance: number }>(path, signal),
    staleTime: 0,
    refetchOnMount: 'always',
    retry: false,
  })
  const row = query.isFetching || query.isError ? undefined : query.data?.order
  const supportsRefund = row?.source_kind === 'topup' || row?.source_kind === 'subscription'
  const history = useQuery({
    queryKey: ['subsites', ...scope, siteId, activation, `${path}/refunds`],
    queryFn: ({ signal }) => subsiteRead<{ items: SubsiteRefund[]; limit: number }>(`${path}/refunds`, signal),
    enabled: siteId > 0 && Boolean(row && supportsRefund),
    staleTime: 0,
    refetchOnMount: 'always',
    retry: false,
  })
  const busy = actions.busy || pending
  const writable = active && siteId > 0 && !busy && Boolean(row && supportsRefund)
  const refresh = () => {
    void query.refetch()
    void history.refetch()
  }
  const requestRefund = async () => {
    if (!writable || !row?.refund_available || writing.current || readAttempt(requestScope)?.dispatched) return
    const targetID = Number(row.source_id)
    if (!Number.isSafeInteger(targetID) || targetID < 1) return
    let nativeAmount = ''
    try {
      if (amount.trim()) nativeAmount = displayToNativeAmount(amount.trim(), row.amount_unit, row.currency_exponent)
    } catch {
      setError(t('Enter a valid refund amount'))
      return
    }
    const attempt = readAttempt(requestScope) ?? { key: crypto.randomUUID(), dispatched: false }
    saveAttempt(requestScope, attempt)
    const current = lifetime.capture()
    writing.current = true
    setPending(true)
    setError('')
    try {
      const success = await actions.run({
        method: 'post',
        path: `${path}/refund-request`,
        body: { source_kind: row.source_kind, source_id: row.source_id, amount: nativeAmount, reason: reason.trim(), idempotency_key: attempt.key },
        authorization: { subsite_id: siteId, action: 'refund_request', target_id: targetID, revision: 0 },
      }, () => {
        saveAttempt(requestScope, { ...attempt, dispatched: true })
        if (current()) setAttemptRevision((value) => value + 1)
      })
      if (success && current()) {
        saveAttempt(requestScope)
        setAmount('')
        setReason('')
        refresh()
      }
    } finally {
      writing.current = false
      if (current()) {
        setPending(false)
        setAttemptRevision((value) => value + 1)
      }
    }
  }
  const cancelRefund = async (refund: SubsiteRefund) => {
    const cancelScope = `${draftScope}:cancel:${refund.id}:${refund.version}`
    if (!writable || writing.current || refund.state !== 'pending_review' || readAttempt(cancelScope)?.dispatched) return
    const current = lifetime.capture()
    writing.current = true
    setPending(true)
    try {
      const success = await actions.run({
        method: 'post', path: `/subsite-admin/refunds/${refund.id}/cancel`,
        body: { id: refund.id, version: refund.version },
        authorization: { subsite_id: siteId, action: 'refund_cancel', target_id: refund.id, revision: refund.version },
      }, () => {
        saveAttempt(cancelScope, { key: `${refund.id}:${refund.version}`, dispatched: true })
        if (current()) setAttemptRevision((value) => value + 1)
      })
      if (success && current()) {
        saveAttempt(cancelScope)
        refresh()
      }
    } finally {
      writing.current = false
      if (current()) {
        setPending(false)
        setAttemptRevision((value) => value + 1)
      }
    }
  }
  return <>
    <Dialog open title={t('Order details')} description={orderKey} onOpenChange={(open) => { if (!open) onClose() }}>
      <ResourceState query={query}>{row && <div className='space-y-5'>
        <dl className='grid grid-cols-2 gap-3 text-sm'>
          {[
            [t('User'), `${row.username} (#${row.user_id})`],
            [t('Status'), t(row.status)],
            [t('Paid amount'), row.display_paid_amount ? `${row.display_paid_amount} ${row.currency}` : '—'],
            [t('Refunded amount'), row.display_refunded_amount ? `${row.display_refunded_amount} ${row.currency}` : '—'],
            [t('Credited balance'), formatQuota(row.credited_quota)],
            [t('Current user balance'), formatQuota(query.data?.user_balance ?? 0)],
            [t('Subscription time remaining'), `${Math.floor(row.remaining_seconds / 86400)} ${t('days')}`],
          ].map(([label, value]) => <div key={label}><dt className='text-muted-foreground'>{label}</dt><dd className='mt-1 break-words'>{value}</dd></div>)}
        </dl>
        {siteId > 0 && supportsRefund && <>
          <div className='flex items-center justify-between gap-2'>
            <h3 className='font-medium'>{t('Refund history')}</h3>
            <Button variant='outline' size='sm' disabled={busy || query.isFetching || history.isFetching} onClick={refresh}>{t('Refresh refund history')}</Button>
          </div>
          <ResourceState query={history}><StaticDataTable data={history.isFetching || history.isError ? [] : history.data?.items ?? []} getRowKey={(refund) => refund.id} emptyContent={t('No refunds')}
            columns={[
              { id: 'id', header: t('Refund ID'), cell: (refund) => refund.id },
              { id: 'amount', header: t('Refund amount'), cell: (refund) => refund.display_amount ? `${refund.display_amount} ${refund.currency}` : '—' },
              { id: 'state', header: t('Status'), cell: (refund) => t(refund.state) },
              { id: 'action', header: t('Actions'), cell: (refund) => {
                const uncertain = readAttempt(`${draftScope}:cancel:${refund.id}:${refund.version}`)?.dispatched
                return refund.state === 'pending_review' ? <div>
                  <Button size='sm' variant='outline' disabled={!writable || history.isFetching || Boolean(uncertain)} onClick={() => void cancelRefund(refund)}>{t('Cancel refund request')}</Button>
                  {uncertain && <p role='status' className='text-muted-foreground mt-1 text-xs'>{t('The cancellation result is unknown. Refresh the refund history before taking further action.')}</p>}
                </div> : '—'
              } },
            ]} /></ResourceState>
          {row.refund_available && <form className='space-y-3' onSubmit={(event) => { event.preventDefault(); void requestRefund() }}>
            <div className='space-y-2'>
              <Label htmlFor='subsite-refund-amount'>{t('Refund amount')}</Label>
              <Input id='subsite-refund-amount' inputMode='decimal' value={amount} maxLength={80} disabled={!writable || Boolean(requestAttempt?.dispatched)} onChange={(event) => setAmount(event.target.value)} />
              <p className='text-muted-foreground text-xs'>{t('Leave blank to request the remaining refundable amount. Amounts use the displayed currency.')}</p>
            </div>
            <div className='space-y-2'>
              <Label htmlFor='subsite-refund-reason'>{t('Refund reason')}</Label>
              <Textarea id='subsite-refund-reason' value={reason} maxLength={500} disabled={!writable || Boolean(requestAttempt?.dispatched)} onChange={(event) => setReason(event.target.value)} />
            </div>
            <Button type='submit' disabled={!writable || Boolean(requestAttempt?.dispatched)}>{t('Request refund')}</Button>
          </form>}
          {requestAttempt?.dispatched && <p role='status' className='text-muted-foreground text-sm'>{t('This refund request may have been submitted. Refresh the refund history before taking further action.')}</p>}
          {error && <p role='alert' className='text-destructive text-sm'>{error}</p>}
        </>}
      </div>}</ResourceState>
    </Dialog>
    {actions.dialogs}
  </>
}
