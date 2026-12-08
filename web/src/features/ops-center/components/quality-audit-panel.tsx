import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useCallback, useId, useRef, useState } from 'react'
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
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { useOperationLifetime } from '@/features/subsites/hooks/use-operation-lifetime'
import { formatTimestampToDate } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { useAuthStore } from '@/stores/auth-store'

import {
  deleteQualityPlan,
  listQualityPlans,
  listQualityResults,
  runQualityPlan,
  saveQualityPlan,
  type QualityConfig,
  type QualityPlan,
} from '../quality-api'

const defaultConfig: QualityConfig = {
  base_url: 'https://chanshui.dev',
  protocol: 'auto',
  timeout: 360,
  sections: ['fingerprint'],
  stop_condition: { match: 'any', rules: [{ type: 'fingerprint_mismatch' }] },
}
const emptyPlan: QualityPlan = {
  id: 0,
  channel_id: 0,
  name: '',
  model: '',
  enabled: true,
  interval_minutes: 60,
  config_json: JSON.stringify(defaultConfig),
  revision: 0,
  next_run_at: 0,
  last_status: '',
  last_message: '',
}

export function QualityAuditPanel() {
  const { t } = useTranslation()
  const client = useQueryClient()
  const actor = useAuthStore(
    (state) => `${state.auth.user?.id}:${state.auth.session?.sid}`
  )
  const [edit, setEdit] = useState<QualityPlan | null>(null)
  const [remove, setRemove] = useState<QualityPlan | null>(null)
  const [history, setHistory] = useState<number | null>(null)
  const [busy, setBusy] = useState(false)
  const request = useRef<AbortController | null>(null)
  const cancel = useCallback(() => request.current?.abort(), [])
  const lifetime = useOperationLifetime(cancel, () => {
    setEdit(null)
    setRemove(null)
    setHistory(null)
    setBusy(false)
  })
  const plans = useQuery({
    queryKey: ['ops-quality', actor],
    queryFn: ({ signal }) => listQualityPlans(signal),
    retry: false,
    refetchInterval: 30_000,
    refetchIntervalInBackground: false,
  })
  const act = async (action: (signal: AbortSignal) => Promise<unknown>) => {
    if (busy) return
    const current = lifetime.capture()
    const controller = new AbortController()
    request.current = controller
    setBusy(true)
    try {
      await action(controller.signal)
      if (current()) {
        setEdit(null)
        setRemove(null)
        toast.success(t('Saved successfully'))
      }
    } catch (error) {
      if (current() && !controller.signal.aborted) handleServerError(error)
    } finally {
      if (current()) {
        await client.invalidateQueries({ queryKey: ['ops-quality', actor] })
        if (current()) setBusy(false)
      }
      if (request.current === controller) request.current = null
    }
  }
  return (
    <section className='bg-card space-y-4 rounded-lg border p-4 sm:p-5'>
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <div>
          <h2 className='text-sm font-semibold'>
            {t('Channel quality audits')}
          </h2>
          <p className='text-muted-foreground mt-1 max-w-3xl text-xs'>
            {t(
              'Audits use the selected channel key and quota. Each failed plan pauses the channel until all plans pass.'
            )}
          </p>
        </div>
        <Button
          size='sm'
          variant='outline'
          disabled={busy}
          onClick={() => setEdit({ ...emptyPlan })}
        >
          {t('Add quality plan')}
        </Button>
      </div>
      {plans.isPending && <LoadingState className='min-h-24' size='sm' />}
      {plans.isError && (
        <ErrorState className='min-h-24' onRetry={() => void plans.refetch()} />
      )}
      {plans.data?.length === 0 && (
        <p className='text-muted-foreground py-4 text-sm'>
          {t('No quality plans configured')}
        </p>
      )}
      {plans.data?.map((plan) => (
        <article
          key={plan.id}
          className='flex flex-wrap items-center justify-between gap-3 rounded-md border p-3 text-sm'
        >
          <div className='min-w-0 space-y-1'>
            <div className='flex flex-wrap items-center gap-2'>
              <strong>{plan.name}</strong>
              <Badge variant='outline'>
                {plan.enabled ? t('Enabled') : t('Disabled')}
              </Badge>
              <Badge variant='secondary'>
                {plan.last_status || t('Not run')}
              </Badge>
            </div>
            <p className='text-muted-foreground text-xs'>
              {t('Channel ID')}: {plan.channel_id} · {plan.model} ·{' '}
              {plan.interval_minutes} {t('minutes')}
            </p>
            {plan.last_message && (
              <p className='max-w-3xl text-xs break-words'>
                {plan.last_message}
              </p>
            )}
          </div>
          <div className='flex flex-wrap gap-2'>
            <Button
              size='sm'
              variant='outline'
              disabled={busy}
              onClick={() => setHistory(plan.id)}
            >
              {t('History')}
            </Button>
            <Button
              size='sm'
              variant='outline'
              disabled={busy || !plan.enabled || plans.isFetching}
              onClick={() => void act((signal) => runQualityPlan(plan, signal))}
            >
              {t('Run now')}
            </Button>
            <Button
              size='sm'
              variant='outline'
              disabled={busy || plans.isFetching}
              onClick={() => setEdit(plan)}
            >
              {t('Edit')}
            </Button>
            <Button
              size='sm'
              variant='outline'
              disabled={busy || plans.isFetching}
              onClick={() => setRemove(plan)}
            >
              {t('Delete')}
            </Button>
          </div>
        </article>
      ))}
      {edit && (
        <QualityPlanDialog
          key={`${actor}:${edit.id}`}
          plan={edit}
          busy={busy}
          onClose={() => setEdit(null)}
          onSave={(plan) => void act((signal) => saveQualityPlan(plan, signal))}
        />
      )}
      {history != null && (
        <QualityHistory
          key={`${actor}:${history}`}
          id={history}
          onClose={() => setHistory(null)}
        />
      )}
      <ConfirmDialog
        open={remove != null}
        onOpenChange={(open) => !open && !busy && setRemove(null)}
        title={t('Delete quality plan')}
        desc={t(
          'This removes this plan’s pause ownership. Pauses owned by other plans or manual channel settings remain unchanged.'
        )}
        confirmText={t('Delete')}
        destructive
        isLoading={busy}
        handleConfirm={() => {
          if (remove) void act((signal) => deleteQualityPlan(remove, signal))
        }}
      />
    </section>
  )
}

function QualityPlanDialog({
  plan,
  busy,
  onClose,
  onSave,
}: {
  plan: QualityPlan
  busy: boolean
  onClose: () => void
  onSave: (plan: QualityPlan) => void
}) {
  const { t } = useTranslation()
  const formID = useId()
  const [draft, setDraft] = useState(plan)
  const [config, setConfig] = useState<QualityConfig>(() => {
    try {
      return JSON.parse(plan.config_json)
    } catch {
      return defaultConfig
    }
  })
  const [ruleIDs, setRuleIDs] = useState(() =>
    config.stop_condition.rules.map(() => crypto.randomUUID())
  )
  const condition = config.stop_condition
  const updateRule = (
    index: number,
    rule: QualityConfig['stop_condition']['rules'][number]
  ) =>
    setConfig((previous) => {
      let section: string | undefined
      if (rule.type === 'fingerprint_mismatch') section = 'fingerprint'
      if (rule.type === 'section_status') section = rule.section
      return {
        ...previous,
        sections:
          section &&
          previous.sections.length > 0 &&
          !previous.sections.includes(section)
            ? [...previous.sections, section]
            : previous.sections,
        stop_condition: {
          ...previous.stop_condition,
          rules: previous.stop_condition.rules.map((current, position) =>
            position === index ? rule : current
          ),
        },
      }
    })
  const [shared, setShared] = useState(false)
  const patch = (key: keyof QualityPlan, value: string | boolean | number) =>
    setDraft((previous) => ({ ...previous, [key]: value }))
  return (
    <Dialog
      open
      title={t(plan.id ? 'Edit quality plan' : 'Add quality plan')}
      onOpenChange={(open) => !open && !busy && onClose()}
      footer={
        <>
          <Button variant='outline' disabled={busy} onClick={onClose}>
            {t('Cancel')}
          </Button>
          <Button form={formID} type='submit' disabled={busy || !shared}>
            {t('Save changes')}
          </Button>
        </>
      }
    >
      <form
        id={formID}
        className='space-y-4'
        onSubmit={(event) => {
          event.preventDefault()
          onSave({ ...draft, config_json: JSON.stringify(config) })
        }}
      >
        <div className='grid gap-3 sm:grid-cols-2'>
          <Label className='grid gap-2'>
            {t('Name')}
            <Input
              required
              maxLength={128}
              value={draft.name}
              onChange={(event) => patch('name', event.target.value)}
            />
          </Label>
          <Label className='grid gap-2'>
            {t('Channel ID')}
            <Input
              required
              type='number'
              min={1}
              disabled={plan.id > 0}
              value={draft.channel_id || ''}
              onChange={(event) =>
                patch('channel_id', Number(event.target.value))
              }
            />
          </Label>
          <Label className='grid gap-2'>
            {t('Model')}
            <Input
              required
              maxLength={128}
              value={draft.model}
              onChange={(event) => patch('model', event.target.value)}
            />
          </Label>
          <Label className='grid gap-2'>
            {t('Interval (minutes)')}
            <Input
              required
              type='number'
              min={1}
              max={10080}
              value={draft.interval_minutes}
              onChange={(event) =>
                patch('interval_minutes', Number(event.target.value))
              }
            />
          </Label>
          <Label className='grid gap-2 sm:col-span-2'>
            {t('Audit service URL')}
            <Input
              required
              type='url'
              value={config.base_url}
              onChange={(event) =>
                setConfig({ ...config, base_url: event.target.value })
              }
            />
          </Label>
          <Label className='grid gap-2'>
            {t('Protocol')}
            <NativeSelect
              value={config.protocol}
              onChange={(event) =>
                setConfig({
                  ...config,
                  protocol: event.target.value as QualityConfig['protocol'],
                })
              }
            >
              {['auto', 'chat', 'openai', 'anthropic'].map((protocol) => (
                <NativeSelectOption key={protocol} value={protocol}>
                  {protocol}
                </NativeSelectOption>
              ))}
            </NativeSelect>
          </Label>
          <Label className='grid gap-2'>
            {t('Timeout (seconds)')}
            <Input
              required
              type='number'
              min={10}
              max={600}
              value={config.timeout}
              onChange={(event) =>
                setConfig({ ...config, timeout: Number(event.target.value) })
              }
            />
          </Label>
        </div>
        <fieldset className='space-y-2'>
          <legend className='text-sm font-medium'>{t('Audit sections')}</legend>
          <div className='flex flex-wrap gap-x-4 gap-y-2'>
            {[
              'fingerprint',
              'injection',
              'hidden',
              'cache',
              'tools',
              'web',
              'knowledge',
              'thinking',
              'iq',
            ].map((section) => (
              <Label key={section} className='flex items-center gap-2'>
                <input
                  type='checkbox'
                  checked={config.sections.includes(section)}
                  disabled={
                    config.sections.includes(section) &&
                    condition.rules.some((rule) =>
                      rule.type === 'fingerprint_mismatch'
                        ? section === 'fingerprint'
                        : rule.type === 'section_status' &&
                          rule.section === section
                    )
                  }
                  onChange={(event) =>
                    setConfig({
                      ...config,
                      sections: event.target.checked
                        ? [...config.sections, section]
                        : config.sections.filter((value) => value !== section),
                    })
                  }
                />
                {section}
              </Label>
            ))}
          </div>
          <p className='text-muted-foreground text-xs'>
            {t('No sections selected means all sections.')}
          </p>
        </fieldset>
        <fieldset className='space-y-3'>
          <legend className='text-sm font-medium'>
            {t('Pause conditions')}
          </legend>
          <div className='grid gap-3 sm:grid-cols-2'>
            <Label className='grid gap-2'>
              {t('Match conditions')}
              <NativeSelect
                value={condition.match}
                onChange={(event) =>
                  setConfig({
                    ...config,
                    stop_condition: {
                      ...condition,
                      match: event.target.value as 'any' | 'all',
                    },
                  })
                }
              >
                <NativeSelectOption value='any'>
                  {t('Any condition')}
                </NativeSelectOption>
                <NativeSelectOption value='all'>
                  {t('All conditions')}
                </NativeSelectOption>
              </NativeSelect>
            </Label>
            <Label className='grid gap-2'>
              {t('Expected fingerprint model')}
              <Input
                maxLength={128}
                value={condition.expected_model ?? ''}
                placeholder={draft.model}
                onChange={(event) =>
                  setConfig({
                    ...config,
                    stop_condition: {
                      ...condition,
                      expected_model: event.target.value,
                    },
                  })
                }
              />
            </Label>
          </div>
          {condition.rules.map((rule, index) => (
            <div
              key={ruleIDs[index]}
              className='space-y-3 rounded-md border p-3'
            >
              <Label className='grid gap-2'>
                {t('Condition')} {index + 1}
                <NativeSelect
                  value={rule.type}
                  onChange={(event) => {
                    let next: QualityConfig['stop_condition']['rules'][number] =
                      { type: 'fingerprint_mismatch' }
                    if (event.target.value === 'total_score_below') {
                      next = { type: 'total_score_below', threshold: 60 }
                    }
                    if (event.target.value === 'section_status') {
                      next = {
                        type: 'section_status',
                        section: 'tools',
                        status: 'unsupported',
                      }
                    }
                    updateRule(index, next)
                  }}
                >
                  <NativeSelectOption value='fingerprint_mismatch'>
                    {t('Fingerprint does not match')}
                  </NativeSelectOption>
                  <NativeSelectOption value='total_score_below'>
                    {t('Total score below threshold')}
                  </NativeSelectOption>
                  <NativeSelectOption value='section_status'>
                    {t('Section status matches')}
                  </NativeSelectOption>
                </NativeSelect>
              </Label>
              {rule.type === 'total_score_below' && (
                <Label className='grid gap-2'>
                  {t('Minimum score')}
                  <Input
                    required
                    type='number'
                    min={0}
                    max={100}
                    step='any'
                    value={rule.threshold ?? 60}
                    onChange={(event) =>
                      updateRule(index, {
                        ...rule,
                        threshold: Number(event.target.value),
                      })
                    }
                  />
                </Label>
              )}
              {rule.type === 'section_status' && (
                <div className='grid gap-3 sm:grid-cols-2'>
                  <Label className='grid gap-2'>
                    {t('Section')}
                    <NativeSelect
                      value={rule.section}
                      onChange={(event) =>
                        updateRule(index, {
                          ...rule,
                          section: event.target.value,
                        })
                      }
                    >
                      {['tools', 'web', 'cache', 'hidden', 'knowledge'].map(
                        (section) => (
                          <NativeSelectOption key={section} value={section}>
                            {section}
                          </NativeSelectOption>
                        )
                      )}
                    </NativeSelect>
                  </Label>
                  <Label className='grid gap-2'>
                    {t('Status value')}
                    <Input
                      required
                      maxLength={64}
                      value={rule.status ?? ''}
                      onChange={(event) =>
                        updateRule(index, {
                          ...rule,
                          status: event.target.value,
                        })
                      }
                    />
                  </Label>
                </div>
              )}
              <Button
                type='button'
                size='sm'
                variant='outline'
                disabled={condition.rules.length <= 1}
                onClick={() => {
                  setRuleIDs((previous) =>
                    previous.filter((_, position) => position !== index)
                  )
                  setConfig({
                    ...config,
                    stop_condition: {
                      ...condition,
                      rules: condition.rules.filter(
                        (_, position) => position !== index
                      ),
                    },
                  })
                }}
              >
                {t('Remove condition')}
              </Button>
            </div>
          ))}
          <Button
            type='button'
            size='sm'
            variant='outline'
            disabled={condition.rules.length >= 10}
            onClick={() => {
              setRuleIDs((previous) => [...previous, crypto.randomUUID()])
              setConfig({
                ...config,
                stop_condition: {
                  ...condition,
                  rules: [...condition.rules, { type: 'fingerprint_mismatch' }],
                },
              })
            }}
          >
            {t('Add condition')}
          </Button>
        </fieldset>
        <Label className='flex items-center gap-2'>
          <input
            type='checkbox'
            checked={draft.enabled}
            onChange={(event) => patch('enabled', event.target.checked)}
          />
          {t('Enabled')}
        </Label>
        <Label className='flex items-start gap-2 leading-relaxed'>
          <input
            className='mt-1'
            type='checkbox'
            checked={shared}
            onChange={(event) => setShared(event.target.checked)}
          />
          {t(
            'Use this channel’s API key and quota with the configured audit service.'
          )}
        </Label>
      </form>
    </Dialog>
  )
}

function QualityHistory({ id, onClose }: { id: number; onClose: () => void }) {
  const { t } = useTranslation()
  const actor = useAuthStore(
    (state) => `${state.auth.user?.id}:${state.auth.session?.sid}`
  )
  const results = useQuery({
    queryKey: ['ops-quality-results', actor, id],
    queryFn: ({ signal }) => listQualityResults(id, signal),
    retry: false,
  })
  return (
    <Dialog
      open
      title={t('Quality audit history')}
      onOpenChange={(open) => !open && onClose()}
    >
      {results.isPending && <LoadingState className='min-h-24' size='sm' />}
      {results.isError && (
        <ErrorState
          className='min-h-24'
          onRetry={() => void results.refetch()}
        />
      )}
      <div className='space-y-3'>
        {results.data?.map((result) => (
          <article
            key={result.id}
            className='space-y-2 rounded-md border p-3 text-sm'
          >
            <div className='flex flex-wrap justify-between gap-2'>
              <Badge variant='outline'>{result.status}</Badge>
              <span className='text-muted-foreground text-xs'>
                {formatTimestampToDate(result.finished_at)}
              </span>
            </div>
            <p>{result.message}</p>
            <details>
              <summary className='cursor-pointer text-xs'>
                {t('Redacted audit report')}
              </summary>
              <pre className='bg-muted mt-2 max-h-72 overflow-auto rounded p-3 text-xs break-all whitespace-pre-wrap'>
                {result.report}
              </pre>
            </details>
          </article>
        ))}
      </div>
      {results.data?.length === 0 && (
        <p className='text-muted-foreground py-4 text-sm'>{t('No records')}</p>
      )}
    </Dialog>
  )
}
