import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useCallback, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Dialog } from '@/components/dialog'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { SecureVerificationDialog } from '@/features/auth/secure-verification/components/secure-verification-dialog'
import { useSecureVerification } from '@/features/auth/secure-verification/hooks/use-secure-verification'
import { useOperationLifetime } from '@/features/subsites/hooks/use-operation-lifetime'
import { handleServerError } from '@/lib/handle-server-error'
import { useAuthStore } from '@/stores/auth-store'

import {
  getSmallConfig,
  getSmallStats,
  listSmallRecords,
  prepareSmallAction,
  submitSmallAction,
  type SmallAction,
  type SmallDetail,
  type SmallFilters,
} from '../small-api'

const skipLabels: Record<string, string> = {
  request_too_large: 'Request too large',
  response_too_large: 'Response too large',
  headers_too_large: 'Headers too large',
  active_limit: 'Active request limit reached',
  queue_full: 'Capture queue full',
  usage_unknown: 'Final usage pending',
  input_not_small: 'Input token limit exceeded',
  unsupported_body: 'Unsupported request body',
  storage_error: 'Storage write failed',
  expired: 'Expired',
  disabled: 'Disabled',
  quota_full: 'Storage limit reached',
}

export function SmallRequestPanel() {
  const actor = useAuthStore(
    (state) =>
      `${state.auth.user?.id}:${state.auth.session?.sid}:${state.auth.user?.role}:${state.auth.user?.subsite_id}`
  )
  return <SmallRequestPanelContent key={actor} actor={actor} />
}
function SmallRequestPanelContent({ actor }: { actor: string }) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const verification = useSecureVerification()
  const [busy, setBusy] = useState(false)
  const pending = useRef(false)
  const request = useRef<AbortController | null>(null)
  const [clear, setClear] = useState(false)
  const [detail, setDetail] = useState<SmallDetail | null>(null)
  const [filters, setFilters] = useState<SmallFilters>({})
  const [page, setPage] = useState(1)
  const cancel = useCallback(() => request.current?.abort(), [])
  const lifetime = useOperationLifetime(cancel, () => {
    pending.current = false
    setBusy(false)
    setClear(false)
    setDetail(null)
  })
  const config = useQuery({
    queryKey: ['ops-small', actor, 'config'],
    queryFn: ({ signal }) => getSmallConfig(signal),
    retry: false,
  })
  const stats = useQuery({
    queryKey: ['ops-small', actor, 'stats'],
    queryFn: ({ signal }) => getSmallStats(signal),
    retry: false,
  })
  const records = useQuery({
    queryKey: ['ops-small', actor, 'records', filters, page],
    queryFn: ({ signal }) => listSmallRecords(filters, page, signal),
    retry: false,
  })
  const run = async (action: SmallAction, body?: unknown) => {
    if (pending.current) return
    pending.current = true
    setBusy(true)
    const current = lifetime.capture()
    const controller = new AbortController()
    request.current = controller
    try {
      const raw = body === undefined ? '' : JSON.stringify(body)
      const operation = await prepareSmallAction(action, raw, controller.signal)
      if (!current() || controller.signal.aborted) return
      const proof = await verification.requestVerification(operation)
      if (!proof || !current() || controller.signal.aborted) return
      const result = await submitSmallAction(
        action,
        raw,
        proof.proof_token,
        controller.signal
      )
      if (!current() || controller.signal.aborted) return
      if (result instanceof Blob) {
        const url = URL.createObjectURL(result)
        const anchor = document.createElement('a')
        anchor.href = url
        anchor.download = `small-request-${action.record_id}.json`
        anchor.click()
        setTimeout(() => URL.revokeObjectURL(url), 1000)
      } else if ('record' in result) {
        setDetail(result)
      } else {
        setClear(false)
        if (action.action === 'clear') setDetail(null)
        toast.success(t('Saved successfully'))
        await client.invalidateQueries({ queryKey: ['ops-small', actor] })
      }
    } catch (error) {
      if (current() && !controller.signal.aborted) handleServerError(error)
    } finally {
      if (current()) {
        pending.current = false
        setBusy(false)
      }
      if (request.current === controller) request.current = null
    }
  }
  return (
    <section
      className='bg-card space-y-4 rounded-lg border p-4 sm:p-5'
      aria-busy={busy}
    >
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <div>
          <h2 className='text-sm font-semibold'>
            {t('Small request retention')}
          </h2>
          <p className='text-muted-foreground mt-1 max-w-3xl text-xs'>
            {t(
              'Keep text requests under 1,000 input tokens for 24 hours, with up to five response samples per request.'
            )}
          </p>
        </div>
        <Badge variant='outline'>
          {config.data?.enabled ? t('Enabled') : t('Disabled')}
        </Badge>
      </div>
      {config.isPending && <LoadingState className='min-h-20' size='sm' />}
      {config.isError && (
        <ErrorState
          className='min-h-20'
          onRetry={() => void config.refetch()}
        />
      )}
      {config.data && (
        <div className='flex flex-wrap items-center gap-2'>
          <Button
            size='sm'
            variant='outline'
            disabled={
              busy ||
              config.isFetching ||
              (!config.data.ready && !config.data.enabled)
            }
            onClick={() =>
              void run(
                { action: 'configure' },
                {
                  enabled: !config.data?.enabled,
                  revision: config.data?.revision,
                }
              )
            }
          >
            {config.data.enabled
              ? t('Disable small request retention')
              : t('Enable small request retention')}
          </Button>
          <Button
            size='sm'
            variant='outline'
            disabled={busy}
            onClick={() =>
              void client.invalidateQueries({ queryKey: ['ops-small', actor] })
            }
          >
            {t('Refresh')}
          </Button>
          <Button
            size='sm'
            variant='destructive'
            disabled={busy}
            onClick={() => setClear(true)}
          >
            {t('Clear retained requests')}
          </Button>
          {!config.data.ready && (
            <p role='status' className='text-muted-foreground text-xs'>
              {t('Small request storage is not ready on this instance.')}
            </p>
          )}
        </div>
      )}
      {stats.data && (
        <div className='text-muted-foreground space-y-1 text-xs'>
          <p>
            {t('Requests')}: {stats.data.requests} · {t('Unique requests')}:{' '}
            {stats.data.records} · {t('Duplicates')}: {stats.data.duplicates} ·{' '}
            {t('Used storage')}: {Math.ceil(stats.data.stored_bytes / 1024)} KiB
            / {Math.floor(stats.data.stored_limit_bytes / 1024 / 1024)} MiB
          </p>
          {stats.data.quota_full && (
            <p role='status' className='text-destructive'>
              {t(
                'Storage quota reached. New captures are skipped until space is available.'
              )}
            </p>
          )}
          {Object.entries(stats.data.skipped)
            .filter(([, count]) => count > 0)
            .map(([reason, count]) => (
              <span className='mr-3 inline-block' key={reason}>
                {t(skipLabels[reason] ?? 'Other')}: {count}
              </span>
            ))}
        </div>
      )}
      {stats.isError && (
        <ErrorState className='min-h-20' onRetry={() => void stats.refetch()} />
      )}
      <form
        className='grid gap-2 sm:grid-cols-3'
        onSubmit={(event) => {
          event.preventDefault()
          const data = new FormData(event.currentTarget)
          const numeric = (name: string) => {
            const value = String(data.get(name) ?? '').trim()
            return value ? Number(value) : undefined
          }
          setFilters({
            user_id: numeric('user'),
            api_key_id: numeric('key'),
            status: numeric('status'),
            min_repeats: numeric('repeats'),
            model: String(data.get('model') ?? '').trim() || undefined,
            request_id: String(data.get('request') ?? '').trim() || undefined,
          })
          setPage(1)
        }}
      >
        <Label className='grid gap-1'>
          {t('User ID')}
          <Input name='user' type='number' min={1} step={1} />
        </Label>
        <Label className='grid gap-1'>
          {t('API Key ID')}
          <Input name='key' type='number' min={1} step={1} />
        </Label>
        <Label className='grid gap-1'>
          {t('Model')}
          <Input name='model' maxLength={128} />
        </Label>
        <Label className='grid gap-1'>
          {t('Request ID')}
          <Input name='request' maxLength={128} />
        </Label>
        <Label className='grid gap-1'>
          {t('Status Code')}
          <Input name='status' type='number' min={100} max={599} step={1} />
        </Label>
        <Label className='grid gap-1'>
          {t('Minimum repeats')}
          <Input name='repeats' type='number' min={1} step={1} />
        </Label>
        <Button
          type='submit'
          size='sm'
          variant='outline'
          className='w-fit'
          disabled={records.isFetching}
        >
          {t('Search')}
        </Button>
      </form>
      {records.isPending && <LoadingState className='min-h-20' size='sm' />}
      {records.isError && (
        <ErrorState
          className='min-h-20'
          onRetry={() => void records.refetch()}
        />
      )}
      {records.data?.items.length === 0 && (
        <p className='text-muted-foreground py-4 text-sm'>
          {t('No retained small requests')}
        </p>
      )}
      <div className='space-y-2'>
        {records.data?.items.map((record) => (
          <article
            className='flex flex-wrap items-center justify-between gap-3 rounded-md border p-3 text-sm'
            key={record.id}
          >
            <div className='min-w-0 space-y-1'>
              <p className='truncate font-medium'>
                {record.model || '—'}{' '}
                <Badge variant='outline'>{record.status}</Badge>
              </p>
              <p className='text-muted-foreground text-xs'>
                {t('User ID')}: {record.user_id} · {t('API Key ID')}:{' '}
                {record.api_key_id} · {t('Repeats')}: {record.repeat_count} ·{' '}
                {t('Input tokens')}: {record.input_tokens}
              </p>
              <p className='text-muted-foreground truncate font-mono text-xs'>
                {record.request_ids.join(' · ')}
              </p>
            </div>
            <div className='flex gap-2'>
              <Button
                size='sm'
                variant='outline'
                disabled={busy}
                aria-label={t('View retained request {{id}}', {
                  id: record.id,
                })}
                onClick={() =>
                  void run({ action: 'detail', record_id: record.id })
                }
              >
                {t('Details')}
              </Button>
              <Button
                size='sm'
                variant='outline'
                disabled={busy}
                aria-label={t('Export retained request {{id}}', {
                  id: record.id,
                })}
                onClick={() =>
                  void run({ action: 'export', record_id: record.id })
                }
              >
                {t('Export')}
              </Button>
            </div>
          </article>
        ))}
      </div>
      <div className='flex gap-2'>
        <Button
          size='sm'
          variant='ghost'
          disabled={page <= 1 || records.isFetching}
          onClick={() => setPage((value) => value - 1)}
        >
          {t('Previous')}
        </Button>
        <Button
          size='sm'
          variant='ghost'
          disabled={!records.data?.has_more || records.isFetching}
          onClick={() => setPage((value) => value + 1)}
        >
          {t('Next')}
        </Button>
      </div>
      <ConfirmDialog
        open={clear}
        onOpenChange={setClear}
        title={t('Clear retained requests?')}
        desc={t('Delete all retained request and response content.')}
        destructive
        isLoading={busy}
        handleConfirm={() => void run({ action: 'clear' })}
      />
      {detail && (
        <Dialog
          open
          onOpenChange={(open) => {
            if (!open) setDetail(null)
          }}
          title={t('Retained request {{id}}', { id: detail.record.id })}
          description={t('Copy the command to replay this request.')}
          contentClassName='sm:max-w-4xl'
        >
          <div className='space-y-3'>
            <h3 className='text-sm font-semibold'>{t('Request')}</h3>
            <pre className='bg-muted max-h-56 overflow-auto rounded p-3 font-mono text-xs break-all whitespace-pre-wrap'>
              {JSON.stringify(detail.request_headers, null, 2)}
              {'\n'}
              {detail.request_body}
            </pre>
            {detail.record.data.replay_reasons?.length > 0 && (
              <p className='text-muted-foreground text-xs'>
                {detail.record.data.replay_reasons.join(' · ')}
              </p>
            )}
            <h3 className='text-sm font-semibold'>{t('Response samples')}</h3>
            {detail.responses.map((response) => (
              <div className='space-y-1' key={response.fingerprint}>
                <p className='text-xs'>
                  {response.data.status} · {t('Repeats')}:{' '}
                  {response.repeat_count}
                  {response.data.partial ? ` · ${t('Partial')}` : ''}
                </p>
                <pre className='bg-muted max-h-56 overflow-auto rounded p-3 font-mono text-xs break-all whitespace-pre-wrap'>
                  {JSON.stringify(response.headers, null, 2)}
                  {'\n'}
                  {response.body}
                </pre>
              </div>
            ))}
            {detail.record.omitted_responses > 0 && (
              <p className='text-muted-foreground text-xs'>
                {t('Responses outside the retained sample set')}:{' '}
                {detail.record.omitted_responses}
              </p>
            )}
            <h3 className='text-sm font-semibold'>{t('Replay template')}</h3>
            <pre className='bg-muted max-h-56 overflow-auto rounded p-3 font-mono text-xs break-all whitespace-pre-wrap'>
              {detail.curl}
            </pre>
          </div>
        </Dialog>
      )}
      <SecureVerificationDialog {...verification.dialogProps} />
    </section>
  )
}
