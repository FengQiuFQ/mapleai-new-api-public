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
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { SecureVerificationDialog } from '@/features/auth/secure-verification/components/secure-verification-dialog'
import { useSecureVerification } from '@/features/auth/secure-verification/hooks/use-secure-verification'
import { api } from '@/lib/api'
import { handleServerError } from '@/lib/handle-server-error'
import { authRequestOptions, authResult } from '@/lib/secure-verification'
import { requireServerSuccess } from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

interface PaymentEvent {
  id: number
  provider: string
  order_no: string
  amount: string
  currency: string
  state: 'pending' | 'processing' | 'completed' | 'manual_review'
  attempts: number
  version: number
  updated_at: number
}

const labels = {
  pending: 'Waiting for reconciliation',
  processing: 'Processing',
  completed: 'Completed',
  manual_review: 'Manual review',
} as const

export function PaymentEventsSection() {
  const { t } = useTranslation()
  const client = useQueryClient()
  const userId = useAuthStore((state) => state.auth.user?.id)
  const sessionId = useAuthStore((state) => state.auth.session?.sid)
  const role = useAuthStore((state) => state.auth.user?.role)
  const subsiteId = useAuthStore((state) => state.auth.user?.subsite_id)
  const [provider, setProvider] = useState('all')
  const [state, setState] = useState('all')
  const [before, setBefore] = useState<number | undefined>()
  const [selected, setSelected] = useState<PaymentEvent | null>(null)
  const [busy, setBusy] = useState(false)
  const current = useRef<AbortController | null>(null)
  const mounted = useRef(false)
  const verification = useSecureVerification()
  const { cancel } = verification
  const queryKey = [
    'payment-events',
    userId,
    sessionId,
    role,
    subsiteId,
    provider,
    state,
    before,
  ]
  const events = useQuery({
    queryKey,
    enabled: Boolean(userId && sessionId),
    queryFn: async ({ signal }) => {
      const response = await api.get<{
        success: boolean
        data: { items: PaymentEvent[] }
      }>('/api/admin/payment-events', {
        signal,
        params: {
          provider: provider === 'all' ? undefined : provider,
          state: state === 'all' ? undefined : state,
          before,
        },
      })
      return requireServerSuccess(response.data).data.items
    },
  })

  useEffect(() => {
    mounted.current = true
    function invalidate() {
      const attempt = current.current
      current.current = null
      attempt?.abort()
      cancel()
      if (mounted.current) {
        setBusy(false)
        setSelected(null)
      }
    }
    const unsubscribe = useAuthStore.subscribe((next, previous) => {
      if (
        next.auth.user?.id !== previous.auth.user?.id ||
        next.auth.session?.sid !== previous.auth.session?.sid ||
        next.auth.user?.role !== previous.auth.user?.role ||
        next.auth.user?.subsite_id !== previous.auth.user?.subsite_id
      ) {
        invalidate()
      }
    })
    return () => {
      mounted.current = false
      unsubscribe()
      invalidate()
    }
  }, [cancel])

  async function replay(event: PaymentEvent) {
    if (!mounted.current || current.current) return
    const attempt = new AbortController()
    current.current = attempt
    setBusy(true)
    setSelected(null)
    try {
      const proof = await verification.requestVerification({
        scope: 'payment.event.replay',
        context: { event_id: event.id, version: event.version },
      })
      if (!proof || !mounted.current || current.current !== attempt) return
      await authResult(
        api.post(
          `/api/admin/payment-events/${event.id}/replay`,
          { version: event.version },
          {
            ...authRequestOptions,
            signal: attempt.signal,
            headers: { 'X-Security-Proof': proof.proof_token },
            singleUseAuthorization: true,
          }
        )
      )
      if (mounted.current && current.current === attempt) {
        await client.invalidateQueries({
          queryKey: ['payment-events', userId, sessionId],
        })
      }
    } catch (error) {
      if (mounted.current && current.current === attempt) {
        handleServerError(error)
        await client.invalidateQueries({
          queryKey: ['payment-events', userId, sessionId],
        })
      }
    } finally {
      if (current.current === attempt) {
        current.current = null
        if (mounted.current) setBusy(false)
      }
    }
  }

  return (
    <section className='space-y-4'>
      <div>
        <h3 className='font-medium'>{t('Payment reconciliation')}</h3>
        <p className='text-muted-foreground mt-1 text-sm'>
          {t(
            'Verified payment receipts recover interrupted credits without creating another charge. Review the provider before replaying a disputed receipt.'
          )}
        </p>
      </div>
      <div className='flex flex-wrap gap-2'>
        <Select
          value={provider}
          onValueChange={(value) => {
            if (value === null) return
            setProvider(value)
            setBefore(undefined)
          }}
        >
          <SelectTrigger className='w-40' aria-label={t('Payment provider')}>
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value='all'>{t('All providers')}</SelectItem>
            {['stripe', 'creem', 'waffo', 'epay', 'waffo_pancake'].map(
              (value) => (
                <SelectItem key={value} value={value}>
                  {value}
                </SelectItem>
              )
            )}
          </SelectContent>
        </Select>
        <Select
          value={state}
          onValueChange={(value) => {
            if (value === null) return
            setState(value)
            setBefore(undefined)
          }}
        >
          <SelectTrigger
            className='w-52'
            aria-label={t('Payment event status')}
          >
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value='all'>{t('All statuses')}</SelectItem>
            {Object.entries(labels).map(([value, label]) => (
              <SelectItem key={value} value={value}>
                {t(label)}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <Button
          variant='outline'
          disabled={events.isFetching}
          onClick={() => {
            void events.refetch()
          }}
        >
          {t('Refresh')}
        </Button>
      </div>
      {events.isLoading && <LoadingState />}
      {events.isError && (
        <ErrorState
          onRetry={() => {
            void events.refetch()
          }}
        />
      )}
      {events.data && (
        <div className='rounded-md border'>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t('Order number')}</TableHead>
                <TableHead>{t('Payment provider')}</TableHead>
                <TableHead>{t('Amount')}</TableHead>
                <TableHead>{t('Status')}</TableHead>
                <TableHead>{t('Attempts')}</TableHead>
                <TableHead>{t('Actions')}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {events.data.length === 0 && (
                <TableRow>
                  <TableCell
                    colSpan={6}
                    className='text-muted-foreground h-24 text-center'
                  >
                    {t('No payment events')}
                  </TableCell>
                </TableRow>
              )}
              {events.data.map((event) => (
                <TableRow key={event.id}>
                  <TableCell
                    className='max-w-52 truncate font-mono text-xs'
                    title={event.order_no}
                  >
                    {event.order_no}
                  </TableCell>
                  <TableCell>{event.provider}</TableCell>
                  <TableCell>
                    {event.amount} {event.currency}
                    {event.provider === 'stripe' || event.provider === 'creem'
                      ? ` (${t('minor units')})`
                      : ''}
                  </TableCell>
                  <TableCell>{t(labels[event.state])}</TableCell>
                  <TableCell>{event.attempts}</TableCell>
                  <TableCell>
                    <Button
                      variant='outline'
                      size='sm'
                      disabled={
                        busy ||
                        event.state === 'completed' ||
                        event.state === 'processing'
                      }
                      onClick={() => setSelected(event)}
                    >
                      {t('Replay verified event')}
                    </Button>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      )}
      <div className='flex gap-2'>
        {before !== undefined && (
          <Button variant='outline' onClick={() => setBefore(undefined)}>
            {t('Latest events')}
          </Button>
        )}
        {events.data?.length === 50 && (
          <Button
            variant='outline'
            disabled={events.isFetching}
            onClick={() => setBefore(events.data?.at(-1)?.id)}
          >
            {t('Older events')}
          </Button>
        )}
      </div>
      <ConfirmDialog
        open={selected !== null}
        onOpenChange={(open) => {
          if (!open) setSelected(null)
        }}
        title={t('Replay verified event')}
        desc={t(
          'Reconcile the persisted verified receipt. This action does not contact a checkout provider or initiate another charge.'
        )}
        isLoading={busy}
        handleConfirm={() => {
          if (selected) void replay(selected)
        }}
      />
      <SecureVerificationDialog {...verification.dialogProps} />
    </section>
  )
}
