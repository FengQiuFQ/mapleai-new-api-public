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
import { zodResolver } from '@hookform/resolvers/zod'
import { useQuery } from '@tanstack/react-query'
import { ChevronDown, KeyRound } from 'lucide-react'
import {
  useCallback,
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from 'react'
import { useForm, type SubmitErrorHandler } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { MultiSelect } from '@/components/multi-select'
import { Button } from '@/components/ui/button'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { SecureVerificationDialog } from '@/features/auth/secure-verification/components/secure-verification-dialog'
import { RelatedPolicyLink } from '@/features/system-settings/request-policies/related-policy-link'
import { useStatus } from '@/hooks/use-status'
import { getUserModels, getUserGroups } from '@/lib/api'
import {
  formatQuotaWithCurrency,
  getCurrencyDisplay,
  getCurrencyLabel,
} from '@/lib/currency'
import { getKeyProvider, type KeyProvider } from '@/lib/group-provider'
import { handleServerError } from '@/lib/handle-server-error'
import {
  requireServerSuccess,
  translateServerText,
} from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import {
  updateApiKey,
  getApiKey,
  getTokenAutoGroups,
  TokenCreationError,
} from '../api'
import { ERROR_MESSAGES, SUCCESS_MESSAGES } from '../constants'
import { keyActorScope, useKeyActorScope } from '../hooks/use-key-actor-scope'
import { useKeySecretOperation } from '../hooks/use-key-secret-operation'
import {
  getApiKeyFormSchema,
  type ApiKeyFormValues,
  getApiKeyFormDefaultValues,
  transformFormDataToPayload,
  transformApiKeyToFormDefaults,
} from '../lib'
import {
  getApiKeyGroupLabel,
  getStoredApiKeyGroupOption,
} from '../lib/api-key-group'
import type { ApiKey, ApiKeyFormData } from '../types'
import { ApiKeyAdmissionFields } from './api-key-admission-fields'
import { ApiKeyExpiryField } from './api-key-expiry-field'
import {
  ApiKeyGroupCombobox,
  type ApiKeyGroupOption,
} from './api-key-group-combobox'
import { ApiKeyVerificationSetting } from './api-key-verification-setting'
import { useApiKeys } from './api-keys-provider'
import { AutoGroupOrderEditor } from './auto-group-order-editor'
import { KeyProviderPicker } from './key-provider-picker'

const SWITCH_ROW_CLASS_NAME =
  'flex flex-row items-center justify-between gap-3 space-y-0'

type ApiKeysMutateDialogProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  currentRow?: ApiKey
}

/**
 * Create or edit a key: name, group, quota, expiry and the optional access
 * limits, in one dialog.
 */
export function ApiKeysMutateDialog(props: ApiKeysMutateDialogProps) {
  const { t } = useTranslation()
  const actorScope = useKeyActorScope()
  const currentRow = props.currentRow
  const isUpdate = !!currentRow
  const currentRowId = currentRow?.id
  const { triggerRefresh, rememberCreatedKeys } = useApiKeys()
  const operation = useKeySecretOperation()
  const { cancel } = operation
  const [customKey, setCustomKey] = useState('')
  const [resuming, setResuming] = useState(false)
  const createPlan = useRef<{
    payloads: ApiKeyFormData[]
    next: number
  } | null>(null)
  const activation = useRef(0)
  const invalidate = useCallback(() => {
    activation.current++
  }, [])
  const mounted = useRef(false)
  const { status, loading: statusLoading } = useStatus()
  const [isSubmitting, setIsSubmitting] = useState(false)
  const [provider, setProvider] = useState<KeyProvider | null>(null)
  const [advancedOpen, setAdvancedOpen] = useState(isUpdate)
  const [initializedTarget, setInitializedTarget] = useState<string | null>(
    null
  )
  const defaultUseAutoGroup = status?.default_use_auto_group === true

  useEffect(() => {
    mounted.current = true
    const clear = () => {
      activation.current++
      createPlan.current = null
      cancel()
      setCustomKey('')
      setResuming(false)
      setIsSubmitting(false)
    }
    const unsubscribe = useAuthStore.subscribe((state, previous) => {
      if (keyActorScope(state.auth) !== keyActorScope(previous.auth)) {
        clear()
      }
    })
    return () => {
      mounted.current = false
      invalidate()
      createPlan.current = null
      unsubscribe()
      cancel()
    }
  }, [cancel, invalidate])

  useEffect(() => {
    if (!props.open) {
      activation.current++
      createPlan.current = null
      cancel()
      setCustomKey('')
      setResuming(false)
      setIsSubmitting(false)
    }
  }, [props.open, cancel])

  const { data: modelsData } = useQuery({
    queryKey: ['user-models', actorScope],
    queryFn: async () => requireServerSuccess(await getUserModels()),
    enabled: props.open,
    staleTime: 0,
  })

  const {
    data: groupsData,
    isFetched: groupsFetched,
    isFetching: groupsFetching,
  } = useQuery({
    queryKey: ['user-groups', actorScope],
    queryFn: async () => requireServerSuccess(await getUserGroups()),
    enabled: props.open,
    staleTime: 0,
    refetchInterval: 60_000,
  })

  const {
    data: apiKeyData,
    isFetched: apiKeyFetched,
    isFetching: apiKeyFetching,
  } = useQuery({
    queryKey: ['api-key', actorScope, currentRowId],
    queryFn: async () =>
      requireServerSuccess(await getApiKey(currentRowId ?? 0)),
    enabled: props.open && isUpdate && currentRowId !== undefined,
    staleTime: 0,
  })

  const {
    data: autoGroupsData,
    isFetched: autoGroupsFetched,
    isFetching: autoGroupsFetching,
  } = useQuery({
    queryKey: ['token-auto-groups', actorScope],
    queryFn: async () => requireServerSuccess(await getTokenAutoGroups()),
    enabled: props.open,
    staleTime: 0,
    refetchInterval: 60_000,
  })

  const models = modelsData?.data || []
  const groups = useMemo<ApiKeyGroupOption[]>(() => {
    const options: ApiKeyGroupOption[] = Object.entries(
      groupsData?.data || {}
    ).map(([key, info]) => ({
      value: key,
      label: getApiKeyGroupLabel(key, t, info.label),
      desc: info.desc ? translateServerText(t, info.desc) : undefined,
      ratio: info.ratio,
      originalRatio: info.original_ratio,
      platform: info.platform,
      order: info.order,
      hidden: info.hidden,
      free_fast_enabled: info.free_fast_enabled,
      free_fast_start_time: info.free_fast_start_time,
      free_fast_end_time: info.free_fast_end_time,
    }))
    if (isUpdate && currentRow) {
      const storedOption = getStoredApiKeyGroupOption(
        apiKeyData?.data ?? currentRow,
        t
      )
      if (
        storedOption &&
        !options.some((group) => group.value === storedOption.value)
      ) {
        options.push(storedOption)
      }
    }
    return options.sort(
      (a, b) =>
        (a.order ?? 0) - (b.order ?? 0) || a.label.localeCompare(b.label)
    )
  }, [groupsData, t, isUpdate, currentRow, apiKeyData])
  const canSelectAuto = groups.some(
    (group) => group.value === 'auto' && !group.hidden
  )
  const availableAutoGroupNames = useMemo(
    () =>
      groups
        .filter((group) => !group.hidden && group.value !== 'auto')
        .map((g) => g.value),
    [groups]
  )
  const globalAutoGroups = useMemo(() => {
    const available = new Set(availableAutoGroupNames)
    return (autoGroupsData?.data?.groups || []).filter((group) =>
      available.has(group)
    )
  }, [autoGroupsData, availableAutoGroupNames])
  const globalAutoGroupOptions = useMemo(() => {
    const groupsByValue = new Map(groups.map((group) => [group.value, group]))
    return globalAutoGroups.flatMap((group) => {
      const option = groupsByValue.get(group)
      return option ? [option] : []
    })
  }, [globalAutoGroups, groups])
  const maxAutoGroups =
    Number.isInteger(autoGroupsData?.data?.max_count) &&
    Number(autoGroupsData?.data?.max_count) > 0
      ? Number(autoGroupsData?.data?.max_count)
      : 5
  const schema = useMemo(
    () => getApiKeyFormSchema(t, maxAutoGroups),
    [t, maxAutoGroups]
  )

  const form = useForm<ApiKeyFormValues>({
    resolver: zodResolver(schema),
    defaultValues: getApiKeyFormDefaultValues(defaultUseAutoGroup),
  })

  // Load existing data when updating
  useEffect(() => {
    if (!props.open) {
      form.reset(
        getApiKeyFormDefaultValues(defaultUseAutoGroup && canSelectAuto)
      )
      setInitializedTarget(null)
      setProvider(null)
      setAdvancedOpen(isUpdate)
      return
    }
    if (
      !groupsFetched ||
      groupsFetching ||
      !autoGroupsFetched ||
      autoGroupsFetching
    ) {
      return
    }
    if (isUpdate && (!apiKeyFetched || apiKeyFetching)) return
    if (!isUpdate && statusLoading) return

    const target = isUpdate && currentRow ? `update:${currentRow.id}` : 'create'
    if (initializedTarget === target) return
    if (isUpdate && currentRow) {
      if (apiKeyData?.success && apiKeyData.data) {
        form.reset(
          transformApiKeyToFormDefaults(
            apiKeyData.data,
            // Preserve this key's snapshot when discovery hides a route.
            [
              ...availableAutoGroupNames,
              ...(apiKeyData.data.auto_groups ?? []),
            ],
            maxAutoGroups
          )
        )
        setInitializedTarget(target)
      }
    } else {
      const defaults = getApiKeyFormDefaultValues(
        defaultUseAutoGroup && canSelectAuto
      )
      if (defaults.group !== 'auto') {
        const first =
          groups.find(
            (group) => !group.hidden && group.value === defaults.group
          ) ?? groups.find((group) => !group.hidden && group.value !== 'auto')
        defaults.group = first?.value ?? ''
        if (first) setProvider(getKeyProvider(first.platform))
      }
      form.reset(defaults)
      setInitializedTarget(target)
    }
  }, [
    props.open,
    isUpdate,
    currentRow,
    form,
    defaultUseAutoGroup,
    statusLoading,
    canSelectAuto,
    groups,
    groupsFetched,
    groupsFetching,
    autoGroupsFetched,
    autoGroupsFetching,
    apiKeyData,
    apiKeyFetched,
    apiKeyFetching,
    availableAutoGroupNames,
    maxAutoGroups,
    initializedTarget,
  ])

  const formTarget =
    isUpdate && currentRow ? `update:${currentRow.id}` : 'create'
  const isFormInitialized = initializedTarget === formTarget
  const selectedGroup = form.watch('group')
  const scopedGroups = useMemo(() => {
    if (provider === null || isUpdate) return groups
    return groups.filter(
      (group) =>
        !group.hidden &&
        group.value !== 'auto' &&
        getKeyProvider(group.platform) === provider
    )
  }, [groups, provider, isUpdate])
  const visibleGroups =
    provider !== null && selectedGroup === 'auto'
      ? [groups.find((group) => group.value === 'auto')].filter(
          (group): group is ApiKeyGroupOption => !!group
        )
      : scopedGroups.filter(
          (group) => provider === null || group.value !== 'auto'
        )
  const chooseProvider = (value: KeyProvider) => {
    setProvider(value)
    const candidates = groups.filter(
      (group) =>
        !group.hidden &&
        group.value !== 'auto' &&
        getKeyProvider(group.platform) === value
    )
    if (
      selectedGroup !== 'auto' &&
      !candidates.some((group) => group.value === selectedGroup)
    ) {
      form.setValue('group', candidates[0]?.value ?? '', { shouldDirty: true })
    }
  }
  const toggleSmartRouting = (enabled: boolean) => {
    form.setValue(
      'group',
      enabled
        ? 'auto'
        : (scopedGroups.find((group) => !group.hidden && group.value !== 'auto')
            ?.value ?? ''),
      { shouldDirty: true }
    )
    form.setValue('cross_group_retry', enabled, { shouldDirty: true })
  }

  // Correct group after groups load: if the form value is not in available groups, fall back
  useEffect(() => {
    if (groups.length === 0) return
    const currentGroup = selectedGroup
    if (currentGroup && !groups.some((g) => g.value === currentGroup)) {
      const fallback =
        scopedGroups.find((g) => g.value === 'default')?.value ??
        scopedGroups[0]?.value ??
        ''
      form.setValue('group', fallback)
      if (currentGroup === 'auto') {
        form.setValue('auto_groups', [])
        form.setValue('auto_groups_mode', 'inherit')
        form.setValue('cross_group_retry', false)
      }
    }
  }, [groups, scopedGroups, form, selectedGroup])

  const onSubmit = async (data: ApiKeyFormValues) => {
    if (!groups.some((group) => group.value === data.group)) {
      form.setError('group', { message: t('Select a group') })
      return
    }
    if (
      !isUpdate &&
      customKey &&
      (!/^[A-Za-z0-9_-]{16,128}$/.test(customKey) ||
        (data.tokenCount ?? 1) !== 1)
    ) {
      toast.error(
        t(
          'Custom keys require 16 to 128 letters, digits, underscores or hyphens and a quantity of one'
        )
      )
      setAdvancedOpen(true)
      return
    }
    const generation = activation.current
    const wasResuming = resuming
    const active = () => mounted.current && activation.current === generation
    const created: ApiKey[] = []
    let closeAfterSave = false
    setIsSubmitting(true)
    try {
      const basePayload = transformFormDataToPayload(data)

      if (isUpdate && currentRow) {
        const result = await updateApiKey({
          ...basePayload,
          id: currentRow.id,
        })
        if (!active()) return
        if (result.success) {
          toast.success(t(SUCCESS_MESSAGES.API_KEY_UPDATED))
          closeAfterSave = true
          triggerRefresh()
        } else {
          handleServerError(result, t(ERROR_MESSAGES.UPDATE_FAILED))
        }
      } else {
        if (!createPlan.current) {
          createPlan.current = {
            next: 0,
            payloads: Array.from(
              { length: data.tokenCount || 1 },
              (_, index) => {
                const requestId = crypto.randomUUID()
                return {
                  ...basePayload,
                  request_id: requestId,
                  name:
                    index === 0
                      ? data.name
                      : `${data.name}-${requestId.slice(0, 8)}`,
                  ...(customKey ? { custom_key: customKey } : {}),
                }
              }
            ),
          }
        }
        const plan = createPlan.current
        while (plan.next < plan.payloads.length) {
          const result = await operation.create(plan.payloads[plan.next])
          if (!active()) return
          if (!result) {
            if (!wasResuming) createPlan.current = null
            setResuming(wasResuming)
            return
          }
          created.push(result.data)
          plan.next++
        }
        if (active()) {
          createPlan.current = null
          setCustomKey('')
          setResuming(false)
          toast.success(
            t('Successfully created {{count}} API Key(s)', {
              count: plan.payloads.length,
            })
          )
          closeAfterSave = true
          triggerRefresh()
        }
      }
    } catch (error) {
      if (active()) {
        handleServerError(error, t(ERROR_MESSAGES.UNEXPECTED))
        if (
          createPlan.current &&
          (wasResuming ||
            (error instanceof TokenCreationError && error.outcomeUnknown))
        ) {
          setResuming(true)
          triggerRefresh()
        } else {
          createPlan.current = null
          setResuming(false)
        }
      }
    } finally {
      if (active()) {
        if (created.length) rememberCreatedKeys(created)
        setIsSubmitting(false)
        if (closeAfterSave) props.onOpenChange(false)
      }
    }
  }

  const onInvalid: SubmitErrorHandler<ApiKeyFormValues> = () => {
    setAdvancedOpen(true)
    toast.error(t('Please fix the highlighted fields before saving'))
  }

  const { meta: currencyMeta } = getCurrencyDisplay()
  const currencyLabel = getCurrencyLabel()
  const tokensOnly = currencyMeta.kind === 'tokens'
  const autoGroupsMode = form.watch('auto_groups_mode')
  const unlimitedQuota = form.watch('unlimited_quota')
  const allowIps = form.watch('allow_ips')
  const modelLimits = form.watch('model_limits')
  const storedKey = isUpdate && apiKeyData?.data ? apiKeyData.data : null
  const storedExpiry =
    storedKey && storedKey.expired_time > 0
      ? new Date(storedKey.expired_time * 1000)
      : null

  let submitLabel = isUpdate ? t('Save changes') : t('Create')
  if (resuming) submitLabel = t('Resume creation')
  if (isSubmitting) submitLabel = t('Saving...')

  return (
    <Dialog
      open={props.open}
      onOpenChange={(open) => {
        if (!isSubmitting) props.onOpenChange(open)
      }}
      title={
        <span className='flex items-center gap-2'>
          <span className='bg-muted/40 flex size-7 shrink-0 items-center justify-center rounded-md border'>
            <KeyRound aria-hidden='true' className='size-4' />
          </span>
          {isUpdate ? t('Edit API Key') : t('Create API Key')}
        </span>
      }
      description={
        isUpdate
          ? t('Changes apply to the next request made with this key.')
          : t('Give your key a name and choose a route to get started.')
      }
      contentClassName='gap-6 sm:max-w-[640px]'
      headerClassName='border-b pb-5'
      footerClassName='border-t pt-5'
      footer={
        <>
          <Button
            type='button'
            variant='outline'
            disabled={isSubmitting}
            onClick={() => props.onOpenChange(false)}
          >
            {t('Cancel')}
          </Button>
          <Button
            type='submit'
            form='api-key-form'
            disabled={!isFormInitialized || isSubmitting}
          >
            {submitLabel}
          </Button>
        </>
      }
    >
      <Form {...form}>
        <form
          id='api-key-form'
          onSubmit={form.handleSubmit(onSubmit, onInvalid)}
          aria-busy={!isFormInitialized}
          inert={
            !isFormInitialized || isSubmitting || resuming ? true : undefined
          }
          className='flex flex-col gap-5'
        >
          {resuming && (
            <p role='status' className='text-muted-foreground text-sm'>
              {t(
                'Retry resumes the same creation request. A recovered key must be rotated to receive a new secret.'
              )}
            </p>
          )}
          <FormField
            control={form.control}
            name='name'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Name')}</FormLabel>
                <FormControl>
                  <Input
                    {...field}
                    className='h-12'
                    placeholder={t('My API key')}
                    autoComplete='off'
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />

          {!isUpdate && (
            <KeyProviderPicker
              value={provider}
              options={groups}
              onChange={chooseProvider}
            />
          )}

          <FormField
            control={form.control}
            name='group'
            render={({ field }) => (
              <FormItem>
                <div className='flex items-center justify-between gap-3'>
                  <FormLabel>{t('Group')}</FormLabel>
                  {(canSelectAuto || selectedGroup === 'auto') && (
                    <Label className='text-muted-foreground flex items-center gap-2 text-xs font-normal'>
                      <Switch
                        checked={selectedGroup === 'auto'}
                        onCheckedChange={toggleSmartRouting}
                      />
                      {t('Smart routing')}
                    </Label>
                  )}
                </div>
                <FormControl>
                  <ApiKeyGroupCombobox
                    compact
                    options={visibleGroups}
                    value={field.value}
                    onValueChange={(group) => {
                      field.onChange(group)
                      form.setValue('cross_group_retry', group === 'auto', {
                        shouldDirty: true,
                      })
                    }}
                    placeholder={t('Select a group')}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />

          {selectedGroup === 'auto' && (
            <FormField
              control={form.control}
              name='auto_groups'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Auto group order')}</FormLabel>
                  <FormDescription>
                    {t('Choose and order the groups this API key will try.')}
                  </FormDescription>
                  <FormControl>
                    <AutoGroupOrderEditor
                      value={field.value}
                      mode={autoGroupsMode}
                      options={scopedGroups}
                      globalOptions={globalAutoGroupOptions}
                      maxCount={maxAutoGroups}
                      allowGlobalInheritance
                      onChange={(value) => {
                        form.setValue('auto_groups_mode', value.mode, {
                          shouldDirty: true,
                          shouldValidate: false,
                        })
                        form.setValue(
                          'auto_groups',
                          value.groups.slice(0, maxAutoGroups),
                          {
                            shouldDirty: true,
                            shouldValidate: true,
                          }
                        )
                      }}
                    />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
          )}

          {selectedGroup === 'auto' && (
            <FormField
              control={form.control}
              name='cross_group_retry'
              render={({ field }) => (
                <FormItem className={SWITCH_ROW_CLASS_NAME}>
                  <div className='flex flex-col gap-0.5'>
                    <FormLabel>{t('Cross-group retry')}</FormLabel>
                    <FormDescription className='text-xs'>
                      {t(
                        'When enabled, if channels in the current group fail, it will try channels in the next group in order.'
                      )}
                      <RelatedPolicyLink section='routing' />
                    </FormDescription>
                  </div>
                  <FormControl>
                    <Switch
                      checked={!!field.value}
                      onCheckedChange={field.onChange}
                    />
                  </FormControl>
                </FormItem>
              )}
            />
          )}

          <Collapsible open={advancedOpen} onOpenChange={setAdvancedOpen}>
            <CollapsibleTrigger
              render={
                <Button
                  type='button'
                  variant='ghost'
                  className='text-muted-foreground w-full justify-start gap-2 px-0'
                />
              }
            >
              <ChevronDown
                aria-hidden='true'
                className={advancedOpen ? 'size-4 rotate-180' : 'size-4'}
              />
              {t('More settings')}
              <span className='hidden truncate text-xs font-normal sm:inline'>
                {t('Quota, IP, models and expiration')}
              </span>
            </CollapsibleTrigger>
            <CollapsibleContent className='maple-disclosure-motion pt-4'>
              <div className='flex flex-col gap-5'>
                {!isUpdate && <ApiKeyVerificationSetting />}
                <div className='flex flex-col gap-3'>
                  <FormField
                    control={form.control}
                    name='unlimited_quota'
                    render={({ field }) => (
                      <FormItem className={SWITCH_ROW_CLASS_NAME}>
                        <div className='flex flex-col gap-0.5'>
                          <FormLabel>{t('Unlimited Quota')}</FormLabel>
                          <FormDescription className='text-xs'>
                            {t(
                              'Requests still draw on your wallet or subscription balance.'
                            )}
                          </FormDescription>
                        </div>
                        <FormControl>
                          <Switch
                            checked={field.value}
                            onCheckedChange={field.onChange}
                          />
                        </FormControl>
                      </FormItem>
                    )}
                  />
                  {!unlimitedQuota && (
                    <FormField
                      control={form.control}
                      name='remain_quota_dollars'
                      render={({ field }) => (
                        <FormItem>
                          <FormLabel>
                            {t('Remaining quota ({{currency}})', {
                              currency: currencyLabel,
                            })}
                          </FormLabel>
                          <FormControl>
                            <Input
                              {...field}
                              type='number'
                              min={0}
                              step={tokensOnly ? 1 : 0.01}
                              onChange={(e) =>
                                field.onChange(
                                  Number.parseFloat(e.target.value) || 0
                                )
                              }
                            />
                          </FormControl>
                          <FormDescription className='tabular-nums'>
                            {storedKey
                              ? t('Used so far: {{amount}}', {
                                  amount: formatQuotaWithCurrency(
                                    storedKey.used_quota
                                  ),
                                })
                              : t('The key stops working once this runs out.')}
                          </FormDescription>
                          <FormMessage />
                        </FormItem>
                      )}
                    />
                  )}
                </div>

                <FormField
                  control={form.control}
                  name='expired_time'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Expiration Time')}</FormLabel>
                      <ApiKeyExpiryField
                        key={formTarget}
                        value={field.value}
                        onChange={field.onChange}
                        currentExpiry={storedExpiry}
                      />
                      <FormMessage />
                    </FormItem>
                  )}
                />

                <OptionalLimit
                  label={t('Restrict by IP')}
                  description={t('Only listed addresses may use this key.')}
                  hasValue={Boolean(allowIps?.trim())}
                  onClear={() =>
                    form.setValue('allow_ips', '', { shouldDirty: true })
                  }
                >
                  <FormField
                    control={form.control}
                    name='allow_ips'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel className='sr-only'>
                          {t('IP Whitelist (supports CIDR)')}
                        </FormLabel>
                        <FormControl>
                          <Textarea
                            {...field}
                            className='min-h-20 resize-none font-mono text-xs'
                            placeholder={t('One IP or CIDR range per line')}
                            rows={3}
                          />
                        </FormControl>
                        <FormDescription>
                          {t(
                            'Do not over-trust this feature. IP may be spoofed. Please use with nginx, CDN and other gateways.'
                          )}
                        </FormDescription>
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                </OptionalLimit>

                <OptionalLimit
                  label={t('Limit models')}
                  description={t('Only the chosen models may be called.')}
                  hasValue={modelLimits.length > 0}
                  onClear={() =>
                    form.setValue('model_limits', [], { shouldDirty: true })
                  }
                >
                  <FormField
                    control={form.control}
                    name='model_limits'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel className='sr-only'>
                          {t('Model Limits')}
                        </FormLabel>
                        <FormControl>
                          <MultiSelect
                            options={models.map((m) => ({
                              label: m,
                              value: m,
                            }))}
                            selected={field.value}
                            onChange={field.onChange}
                            placeholder={t('Select models')}
                          />
                        </FormControl>
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                </OptionalLimit>

                <ApiKeyAdmissionFields form={form} />

                {!isUpdate && (
                  <div className='space-y-2'>
                    <Label htmlFor='custom-api-key'>
                      {t('Custom key (optional)')}
                    </Label>
                    <Input
                      id='custom-api-key'
                      type='password'
                      autoComplete='new-password'
                      value={customKey}
                      onChange={(event) => setCustomKey(event.target.value)}
                      disabled={resuming}
                    />
                    <p className='text-muted-foreground text-xs'>
                      {t(
                        'Leave empty for a securely generated key. Custom keys apply to one key only.'
                      )}
                    </p>
                  </div>
                )}

                <FormField
                  control={form.control}
                  name='allow_user_quota_query'
                  render={({ field }) => (
                    <FormItem className={SWITCH_ROW_CLASS_NAME}>
                      <div className='flex flex-col gap-0.5'>
                        <FormLabel>{t('Allow querying user quota')}</FormLabel>
                        <FormDescription className='text-xs'>
                          {t(
                            "When enabled, this API key can be used to check your account's remaining and used quota."
                          )}
                        </FormDescription>
                      </div>
                      <FormControl>
                        <Switch
                          checked={field.value}
                          onCheckedChange={field.onChange}
                        />
                      </FormControl>
                    </FormItem>
                  )}
                />

                {!isUpdate && (
                  <FormField
                    control={form.control}
                    name='tokenCount'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{t('Quantity')}</FormLabel>
                        <FormControl>
                          <Input
                            {...field}
                            type='number'
                            min='1'
                            onChange={(e) =>
                              field.onChange(Number(e.target.value))
                            }
                          />
                        </FormControl>
                        <FormDescription>
                          {t(
                            'Create multiple API keys at once (random suffix will be added to names)'
                          )}
                        </FormDescription>
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                )}
              </div>
            </CollapsibleContent>
          </Collapsible>
        </form>
      </Form>
      <SecureVerificationDialog {...operation.dialogProps} />
    </Dialog>
  )
}

/**
 * A switch that reveals one optional limit. It starts on when the key already
 * has the limit; switching it off clears the limit.
 */
function OptionalLimit(props: {
  label: string
  description: string
  hasValue: boolean
  onClear: () => void
  children: ReactNode
}) {
  const switchId = useId()
  // The user's last choice; until then it follows the loaded value.
  const [picked, setPicked] = useState<boolean | null>(null)
  const isOn = picked ?? props.hasValue

  return (
    <div className='flex flex-col gap-3'>
      <div className={SWITCH_ROW_CLASS_NAME}>
        <div className='flex flex-col gap-0.5'>
          <Label htmlFor={switchId}>{props.label}</Label>
          <p className='text-muted-foreground text-xs'>{props.description}</p>
        </div>
        <Switch
          id={switchId}
          checked={isOn}
          onCheckedChange={(checked) => {
            setPicked(checked)
            if (!checked) props.onClear()
          }}
        />
      </div>
      {isOn && props.children}
    </div>
  )
}
