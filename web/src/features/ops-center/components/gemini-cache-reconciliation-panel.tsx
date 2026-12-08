import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'
import { SecureVerificationDialog } from '@/features/auth/secure-verification/components/secure-verification-dialog'
import { useSecureVerification } from '@/features/auth/secure-verification/hooks/use-secure-verification'
import { handleServerError } from '@/lib/handle-server-error'
import { useAuthStore } from '@/stores/auth-store'

import {
  listGeminiCacheSubmissions,
  prepareGeminiCacheRelease,
  releaseGeminiCacheHold,
  type GeminiCacheSubmission,
} from '../gemini-cache-api'

function activeSession() {
  const auth = useAuthStore.getState().auth
  return `${auth.user?.id ?? 0}:${auth.session?.sid ?? ''}`
}

export function GeminiCacheReconciliationPanel() {
  const { t } = useTranslation()
  const client = useQueryClient()
  const verification = useSecureVerification()
  const session = useAuthStore(
    (state) => `${state.auth.user?.id ?? 0}:${state.auth.session?.sid ?? ''}`
  )
  const [selected, setSelected] = useState<GeminiCacheSubmission | null>(null)
  const [reason, setReason] = useState('')
  const [busy, setBusy] = useState(false)
  const busyRef = useRef(false)
  const mounted = useRef(true)
  const abort = useRef<AbortController | null>(null)
  const rows = useQuery({
    queryKey: ['gemini-cache-submissions', session],
    queryFn: ({ signal }) => listGeminiCacheSubmissions(signal),
    retry: false,
    refetchInterval: 30_000,
    refetchIntervalInBackground: false,
  })

  useEffect(() => {
    mounted.current = true
    return () => {
      mounted.current = false
      abort.current?.abort()
    }
  }, [])
  useEffect(() => {
    setSelected(null)
    setReason('')
    abort.current?.abort()
    abort.current = null
    busyRef.current = false
    setBusy(false)
  }, [session])

  const release = async () => {
    if (
      !selected ||
      !(Date.parse(selected.reconciliation_available_at) <= Date.now()) ||
      !reason.trim() ||
      new TextEncoder().encode(reason.trim()).length > 512 ||
      busyRef.current
    ) {
      return
    }
    busyRef.current = true
    setBusy(true)
    const activation = activeSession()
    const controller = new AbortController()
    abort.current = controller
    const current = () =>
      mounted.current &&
      !controller.signal.aborted &&
      activeSession() === activation
    try {
      const prepared = await prepareGeminiCacheRelease(selected, reason)
      if (!current()) return
      const proof = await verification.requestVerification(prepared.operation)
      if (!proof || !current()) return
      const result = await releaseGeminiCacheHold(
        selected.id,
        prepared.raw,
        proof.proof_token,
        controller.signal
      )
      if (!current()) return
      setSelected(null)
      setReason('')
      toast.success(
        t(
          result.status === 'completed'
            ? 'Cache hold released'
            : 'Cache hold release recorded; settlement is pending'
        )
      )
      await client.invalidateQueries({ queryKey: ['gemini-cache-submissions'] })
    } catch (error) {
      if (current()) handleServerError(error)
    } finally {
      if (abort.current === controller) {
        abort.current = null
        busyRef.current = false
        if (mounted.current) setBusy(false)
      }
    }
  }
  const available =
    selected !== null &&
    Date.parse(selected.reconciliation_available_at) <= Date.now()

  return (
    <section className='bg-card space-y-4 rounded-lg border p-4 sm:p-5'>
      <div className='flex items-start justify-between gap-3'>
        <div>
          <h2 className='text-sm font-semibold'>
            {t('Gemini cache reconciliation')}
          </h2>
          <p className='text-muted-foreground mt-1 text-xs'>
            {t('Review cache creations with an unknown provider result.')}
          </p>
        </div>
        <Button
          size='sm'
          variant='outline'
          disabled={rows.isFetching || busy}
          onClick={() => void rows.refetch()}
        >
          {t('Refresh')}
        </Button>
      </div>
      {rows.isPending && <LoadingState />}
      {rows.isError && (
        <ErrorState
          description={rows.error.message}
          onRetry={() => void rows.refetch()}
        />
      )}
      {rows.data?.length === 0 && (
        <EmptyState
          title={t('No cache holds need review')}
          className='min-h-32'
        />
      )}
      {!!rows.data?.length && (
        <div className='max-h-72 divide-y overflow-y-auto rounded-lg border'>
          {rows.data.map((row) => (
            <Button
              key={row.id}
              type='button'
              variant='ghost'
              className='h-auto w-full flex-wrap justify-between gap-2 rounded-none p-3 text-start whitespace-normal'
              disabled={busy}
              aria-pressed={selected?.id === row.id}
              onClick={() => {
                setSelected(row)
                setReason('')
              }}
            >
              <span className='min-w-0 font-mono text-xs break-all'>
                {row.request_id}
              </span>
              <span className='text-muted-foreground text-xs'>
                {t('User')} {row.user_id} · {row.group} ·{' '}
                {t('Provider result unknown')}
              </span>
            </Button>
          ))}
        </div>
      )}
      <ConfirmDialog
        open={selected !== null && !busy}
        onOpenChange={(open) => {
          if (!open) {
            setSelected(null)
            setReason('')
          }
        }}
        title={t('Review original cache hold')}
        desc={t(
          'Releasing the original hold records an administrator decision; the provider result remains unknown.'
        )}
        confirmText={t('Verify and release original hold')}
        handleConfirm={() => void release()}
        disabled={
          !available ||
          !reason.trim() ||
          new TextEncoder().encode(reason.trim()).length > 512
        }
      >
        <p className='font-mono text-xs break-all'>{selected?.request_id}</p>
        <Label className='grid gap-2'>
          {t('Reconciliation reason')}
          <Textarea
            value={reason}
            onChange={(event) => setReason(event.target.value)}
            maxLength={512}
            disabled={busy}
            required
          />
        </Label>
        {!available && (
          <p className='text-muted-foreground text-xs'>
            {t('Wait for the provider deadline before releasing this hold')}
          </p>
        )}
      </ConfirmDialog>
      <SecureVerificationDialog {...verification.dialogProps} />
    </section>
  )
}
