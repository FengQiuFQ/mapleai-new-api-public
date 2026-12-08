import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { SecureVerificationDialog } from '@/features/auth/secure-verification/components/secure-verification-dialog'
import { useSecureVerification } from '@/features/auth/secure-verification/hooks/use-secure-verification'
import { useOperationLifetime } from '@/features/subsites/hooks/use-operation-lifetime'
import { handleServerError } from '@/lib/handle-server-error'
import { useAuthStore } from '@/stores/auth-store'

import {
  getCaptureConfiguration,
  getCaptureRecord,
  listCaptureRecords,
  listCaptureTasks,
  prepareCaptureAction,
  submitCaptureAction,
  type CaptureAction,
  type CaptureConfig,
  type CaptureRecord,
  type CaptureTask,
} from '../capture-api'

function CaptureSettings({
  config,
  ready,
  busy,
  save,
}: {
  config: CaptureConfig
  ready: boolean
  busy: boolean
  save: (value: CaptureConfig) => void
}) {
  const { t } = useTranslation()
  const [value, setValue] = useState(config)
  const [users, setUsers] = useState(config.diagnostic_user_ids.join(','))
  useEffect(() => {
    setValue(config)
    setUsers(config.diagnostic_user_ids.join(','))
  }, [config])
  return (
    <form
      className='space-y-3'
      onSubmit={(event) => {
        event.preventDefault()
        const ids = users.trim()
          ? users.split(',').map((id) => Number(id.trim()))
          : []
        if (
          ids.some((id) => !Number.isSafeInteger(id) || id <= 0) ||
          new Set(ids).size !== ids.length
        ) {
          toast.error(t('Enter unique positive user IDs'))
          return
        }
        save({ ...value, diagnostic_user_ids: ids })
      }}
    >
      <div className='grid gap-3 sm:grid-cols-2'>
        <Label className='flex items-center gap-2'>
          <input
            type='checkbox'
            checked={value.enabled}
            disabled={!ready || busy}
            onChange={(e) => setValue({ ...value, enabled: e.target.checked })}
          />
          {t('Enable request capture')}
        </Label>
        <Label className='flex items-center gap-2'>
          <input
            type='checkbox'
            checked={value.id1_diagnostic_enabled}
            disabled={!ready || busy}
            onChange={(e) =>
              setValue({ ...value, id1_diagnostic_enabled: e.target.checked })
            }
          />
          {t('Continuous diagnostic capture (8 hours)')}
        </Label>
        <Label className='grid gap-2'>
          {t('Storage quota (MiB)')}
          <Input
            type='number'
            min={1}
            max={1048576}
            value={value.quota_mib}
            onChange={(e) =>
              setValue({ ...value, quota_mib: Number(e.target.value) })
            }
            required
          />
        </Label>
        <Label className='grid gap-2'>
          {t('Retention days')}
          <Input
            type='number'
            min={1}
            max={30}
            value={value.retention_days}
            onChange={(e) =>
              setValue({ ...value, retention_days: Number(e.target.value) })
            }
            required
          />
        </Label>
      </div>
      <Label className='grid gap-2'>
        {t('Diagnostic user IDs')}
        <Input
          value={users}
          onChange={(e) => setUsers(e.target.value)}
          placeholder='1,2,3'
          maxLength={1024}
          disabled={busy}
        />
      </Label>
      <p className='text-muted-foreground text-xs'>
        {t(
          'An empty diagnostic user list targets user 1. Capture retains private prompts and tool results; keep the scope and duration limited.'
        )}
      </p>
      <Button type='submit' size='sm' disabled={busy}>
        {t('Save settings')}
      </Button>
    </form>
  )
}

export function RequestCapturePanel() {
  const actor = useAuthStore(
    (state) =>
      `${state.auth.user?.id}:${state.auth.session?.sid}:${state.auth.user?.role}:${state.auth.user?.subsite_id}`
  )
  return <RequestCapturePanelContent key={actor} actor={actor} />
}
function RequestCapturePanelContent({ actor }: { actor: string }) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const verification = useSecureVerification()
  const [busy, setBusy] = useState(false)
  const busyRef = useRef(false)
  const abort = useRef<AbortController | null>(null)
  const [taskPage, setTaskPage] = useState(1)
  const [task, setTask] = useState<CaptureTask | null>(null)
  const [recordPage, setRecordPage] = useState(1)
  const [search, setSearch] = useState('')
  const [requestId, setRequestId] = useState('')
  const [record, setRecord] = useState<CaptureRecord | null>(null)
  const [content, setContent] = useState<{
    part: string
    text: string
    next_offset: number
    has_more: boolean
  } | null>(null)
  const [targetType, setTargetType] = useState('user')
  const [target, setTarget] = useState('')
  const [duration, setDuration] = useState(10)
  const [saveMedia, setSaveMedia] = useState(false)
  const config = useQuery({
    queryKey: ['ops-capture', actor, 'config'],
    queryFn: ({ signal }) => getCaptureConfiguration(signal),
    retry: false,
  })
  const instance = config.data?.instance_id ?? ''
  const tasks = useQuery({
    queryKey: ['ops-capture', actor, instance, 'tasks', taskPage],
    queryFn: ({ signal }) => listCaptureTasks(instance, taskPage, signal),
    enabled: !!instance,
    retry: false,
    refetchInterval: 5000,
    refetchIntervalInBackground: false,
  })
  const records = useQuery({
    queryKey: [
      'ops-capture',
      actor,
      instance,
      task?.id,
      'records',
      recordPage,
      requestId,
    ],
    queryFn: ({ signal }) =>
      listCaptureRecords(
        instance,
        task?.id ?? '',
        recordPage,
        requestId,
        signal
      ),
    enabled: !!instance && !!task,
    retry: false,
  })
  const cancel = useCallback(() => abort.current?.abort(), [])
  const lifetime = useOperationLifetime(cancel, () => {
    busyRef.current = false
    setBusy(false)
    setTask(null)
    setRecord(null)
    setContent(null)
  })
  const run = async (action: CaptureAction, body?: unknown) => {
    if (busyRef.current) return null
    busyRef.current = true
    setBusy(true)
    const current = lifetime.capture()
    const controller = new AbortController()
    abort.current = controller
    try {
      const raw = body === undefined ? '' : JSON.stringify(body)
      const operation = await prepareCaptureAction(
        action,
        raw,
        controller.signal
      )
      if (!current() || controller.signal.aborted) return null
      const proof = await verification.requestVerification(operation)
      if (!proof || !current() || controller.signal.aborted) {
        return null
      }
      const result = await submitCaptureAction(
        instance,
        action,
        raw,
        proof.proof_token,
        controller.signal
      )
      if (!current() || controller.signal.aborted) return null
      if (!['content', 'export'].includes(action.action)) {
        await client.invalidateQueries({ queryKey: ['ops-capture', actor] })
        if (!current() || controller.signal.aborted) return null
        toast.success(t('Saved successfully'))
      }
      return result
    } catch (error) {
      if (current() && !controller.signal.aborted) handleServerError(error)
      return null
    } finally {
      if (current()) {
        busyRef.current = false
        setBusy(false)
      }
      if (abort.current === controller) abort.current = null
    }
  }
  const openRecord = async (id: string) => {
    if (!task || busyRef.current) return
    const controller = new AbortController()
    abort.current?.abort()
    abort.current = controller
    const selectedTask = task.id
    const current = lifetime.capture()
    try {
      const value = await getCaptureRecord(
        instance,
        selectedTask,
        id,
        controller.signal
      )
      if (current() && !controller.signal.aborted) {
        setRecord(value)
        setContent(null)
      }
    } catch (error) {
      if (current() && !controller.signal.aborted) handleServerError(error)
    }
  }
  const readPart = async (part: string, offset = 0) => {
    if (!task || !record) return
    const result = await run({
      action: 'content',
      task_id: task.id,
      record_id: record.id,
      part,
      offset,
    })
    if (result && !(result instanceof Blob) && 'text' in result) {
      setContent({
        part,
        text: offset ? (content?.text ?? '') + result.text : result.text,
        next_offset: result.next_offset,
        has_more: result.has_more,
      })
    }
  }
  const download = async (single: boolean) => {
    if (!task) return
    const result = await run({
      action: 'export',
      task_id: task.id,
      record_id: single ? record?.id : undefined,
    })
    if (!(result instanceof Blob)) return
    const url = URL.createObjectURL(result)
    const anchor = document.createElement('a')
    anchor.href = url
    anchor.download = `request-capture-${task.id}.tar.gz`
    anchor.click()
    setTimeout(() => URL.revokeObjectURL(url), 1000)
  }
  return (
    <section
      className='bg-card space-y-4 rounded-lg border p-4 sm:p-5'
      aria-busy={busy}
    >
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <h2 className='text-sm font-semibold'>{t('Request capture')}</h2>
        <Badge variant='outline'>
          {config.data?.configuration.enabled ? t('Enabled') : t('Disabled')}
        </Badge>
      </div>
      <p className='text-muted-foreground text-xs'>
        {t(
          'Opt-in diagnostics with private storage, credential redaction and bounded retention. Body previews and exports require fresh verification.'
        )}
      </p>
      {config.isPending && <LoadingState />}
      {config.isError && (
        <ErrorState
          description={config.error.message}
          onRetry={() => void config.refetch()}
        />
      )}
      {config.data && (
        <>
          {!config.data.storage_ready && (
            <p role='status' className='text-muted-foreground text-sm'>
              {t('Capture storage is not configured on this instance.')}
            </p>
          )}
          <CaptureSettings
            config={config.data.configuration}
            ready={config.data.storage_ready}
            busy={busy || config.isFetching}
            save={(value) => void run({ action: 'configure' }, value)}
          />
          {instance && (
            <>
              <div className='text-muted-foreground text-xs'>
                {t('Used storage')}:{' '}
                {Math.ceil((tasks.data?.stats.used_bytes ?? 0) / 1024)} KiB ·{' '}
                {t('Active requests')}: {tasks.data?.stats.active_requests ?? 0}
              </div>
              {tasks.data?.stats.storage_error && (
                <p role='alert' className='text-destructive text-sm'>
                  {t('Capture storage is temporarily unavailable')}
                </p>
              )}
              <form
                className='flex flex-wrap items-end gap-2 border-t pt-4'
                onSubmit={(event) => {
                  event.preventDefault()
                  void run(
                    { action: 'create' },
                    {
                      target_type: targetType,
                      target_id: targetType === 'group' ? 0 : Number(target),
                      target_group: targetType === 'group' ? target.trim() : '',
                      duration_minutes: duration,
                      save_media: saveMedia,
                    }
                  )
                }}
              >
                <NativeSelect
                  value={targetType}
                  aria-label={t('Capture target type')}
                  onChange={(e) => setTargetType(e.target.value)}
                >
                  <NativeSelectOption value='user'>
                    {t('User')}
                  </NativeSelectOption>
                  <NativeSelectOption value='account'>
                    {t('Channel')}
                  </NativeSelectOption>
                  <NativeSelectOption value='group'>
                    {t('Group')}
                  </NativeSelectOption>
                </NativeSelect>
                <Input
                  value={target}
                  onChange={(e) => setTarget(e.target.value)}
                  aria-label={t('Capture target')}
                  placeholder={targetType === 'group' ? t('Group') : t('ID')}
                  maxLength={128}
                  required
                  className='w-40'
                />
                <Input
                  type='number'
                  value={duration}
                  onChange={(e) => setDuration(Number(e.target.value))}
                  min={1}
                  max={1440}
                  aria-label={t('Duration in minutes')}
                  required
                  className='w-24'
                />
                <Label className='flex h-9 items-center gap-2 text-xs'>
                  <input
                    type='checkbox'
                    checked={saveMedia}
                    onChange={(e) => setSaveMedia(e.target.checked)}
                  />
                  {t('Retain media')}
                </Label>
                <Button
                  size='sm'
                  type='submit'
                  disabled={busy || !config.data.configuration.enabled}
                >
                  {t('Start capture')}
                </Button>
              </form>
              {tasks.isError && (
                <ErrorState
                  description={tasks.error.message}
                  onRetry={() => void tasks.refetch()}
                />
              )}
              <div className='space-y-2'>
                {tasks.data?.items.map((row) => (
                  <div
                    key={row.id}
                    className='flex flex-wrap items-center justify-between gap-2 rounded-md border p-3 text-xs'
                  >
                    <button
                      type='button'
                      disabled={busy}
                      className='min-w-0 text-left'
                      onClick={() => {
                        abort.current?.abort()
                        setTask(row)
                        setRecord(null)
                        setContent(null)
                        setRecordPage(1)
                        setRequestId('')
                        setSearch('')
                      }}
                    >
                      <span className='font-medium'>
                        {row.target_name || row.target_group || row.target_id}
                      </span>{' '}
                      · {row.status}
                      <span className='text-muted-foreground block'>
                        {row.requests} {t('Requests')} · {row.partial}{' '}
                        {t('Partial')} · {row.bytes} B
                      </span>
                    </button>
                    <div className='flex gap-2'>
                      {row.status === 'running' && !row.mode && (
                        <Button
                          size='sm'
                          variant='outline'
                          disabled={busy}
                          onClick={() =>
                            void run({ action: 'stop', task_id: row.id })
                          }
                        >
                          {t('Stop')}
                        </Button>
                      )}
                      <Button
                        size='sm'
                        variant='ghost'
                        disabled={
                          busy ||
                          (!!row.mode &&
                            config.data?.configuration.id1_diagnostic_enabled)
                        }
                        onClick={() =>
                          void run({ action: 'delete', task_id: row.id })
                        }
                      >
                        {t('Delete')}
                      </Button>
                    </div>
                  </div>
                ))}
              </div>
              <div className='flex gap-2'>
                <Button
                  size='sm'
                  variant='ghost'
                  disabled={taskPage === 1 || tasks.isFetching}
                  onClick={() => setTaskPage(taskPage - 1)}
                >
                  {t('Previous')}
                </Button>
                <Button
                  size='sm'
                  variant='ghost'
                  disabled={!tasks.data?.has_more || tasks.isFetching}
                  onClick={() => setTaskPage(taskPage + 1)}
                >
                  {t('Next')}
                </Button>
              </div>
            </>
          )}
          {task && (
            <div className='space-y-3 border-t pt-4'>
              <div className='flex flex-wrap items-center justify-between gap-2'>
                <h3 className='text-sm font-medium'>{t('Capture records')}</h3>
                <Button
                  size='sm'
                  variant='outline'
                  disabled={busy || task.status === 'running'}
                  onClick={() => void download(false)}
                >
                  {t('Export task')}
                </Button>
              </div>
              <form
                className='flex gap-2'
                onSubmit={(event) => {
                  event.preventDefault()
                  setRequestId(search.trim())
                  setRecordPage(1)
                }}
              >
                <Input
                  value={search}
                  onChange={(e) => setSearch(e.target.value)}
                  maxLength={256}
                  aria-label={t('Capture request ID')}
                  placeholder={t('Request ID')}
                />
                <Button size='sm' type='submit' variant='outline'>
                  {t('Search')}
                </Button>
              </form>
              {records.isError && (
                <ErrorState
                  description={records.error.message}
                  onRetry={() => void records.refetch()}
                />
              )}
              {records.data?.items.map((row) => (
                <Button
                  key={row.id}
                  variant='ghost'
                  className='h-auto w-full justify-start gap-2 overflow-hidden p-2 text-xs'
                  onClick={() => void openRecord(row.id)}
                >
                  <span className='truncate font-mono'>{row.request_id}</span>
                  <span>{row.status}</span>
                  {row.partial && (
                    <Badge variant='outline'>{t('Partial')}</Badge>
                  )}
                </Button>
              ))}
              <div className='flex gap-2'>
                <Button
                  size='sm'
                  variant='ghost'
                  disabled={recordPage === 1 || records.isFetching}
                  onClick={() => setRecordPage(recordPage - 1)}
                >
                  {t('Previous')}
                </Button>
                <Button
                  size='sm'
                  variant='ghost'
                  disabled={!records.data?.has_more || records.isFetching}
                  onClick={() => setRecordPage(recordPage + 1)}
                >
                  {t('Next')}
                </Button>
              </div>
              {record && (
                <div className='space-y-2 rounded-md border p-3'>
                  <p className='font-mono text-xs break-all'>
                    {record.request_id} ·{' '}
                    {record.client_outcome ||
                      record.reason ||
                      record.error_code ||
                      record.status}
                  </p>
                  <div className='flex flex-wrap gap-2'>
                    {record.parts?.map((part) => (
                      <Button
                        size='sm'
                        variant='outline'
                        key={part.name}
                        disabled={busy || part.bytes === 0}
                        onClick={() => void readPart(part.name)}
                      >
                        {part.stage} · {part.bytes} B
                      </Button>
                    ))}
                    <Button
                      size='sm'
                      variant='outline'
                      disabled={busy}
                      onClick={() => void download(true)}
                    >
                      {t('Export record')}
                    </Button>
                  </div>
                  {content && (
                    <>
                      <pre className='bg-muted max-h-96 overflow-auto rounded p-3 text-xs break-all whitespace-pre-wrap'>
                        {content.text}
                      </pre>
                      {content.has_more && (
                        <Button
                          size='sm'
                          variant='ghost'
                          disabled={busy}
                          onClick={() =>
                            void readPart(content.part, content.next_offset)
                          }
                        >
                          {t('Load more')}
                        </Button>
                      )}
                    </>
                  )}
                </div>
              )}
            </div>
          )}
        </>
      )}
      <SecureVerificationDialog {...verification.dialogProps} />
    </section>
  )
}
