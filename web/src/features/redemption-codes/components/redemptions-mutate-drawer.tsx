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
import { type FormEvent, useEffect, useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { DateTimePicker } from '@/components/datetime-picker'
import {
  SideDrawerSection,
  sideDrawerContentClassName,
  sideDrawerFooterClassName,
  sideDrawerFormClassName,
  sideDrawerHeaderClassName,
} from '@/components/drawer-layout'
import { Button } from '@/components/ui/button'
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
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import {
  Sheet,
  SheetClose,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { useDialogDraft } from '@/hooks/use-dialog-draft'
import {
  formatQuotaWithCurrency,
  getCurrencyDisplay,
  getCurrencyLabel,
} from '@/lib/currency'
import {
  formatQuota,
  getEditableQuotaStep,
  parseQuotaFromDollars,
} from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { addTimeToDate } from '@/lib/time'

import { createRedemption, updateRedemption, getRedemption } from '../api'
import { SUCCESS_MESSAGES } from '../constants'
import {
  getRedemptionFormSchema,
  type RedemptionFormValues,
  REDEMPTION_FORM_DEFAULT_VALUES,
  transformFormDataToPayload,
  transformRedemptionToFormDefaults,
} from '../lib'
import { REDEMPTION_INVOICE_SOURCE_TYPES, type Redemption } from '../types'
import {
  RedemptionsExportDialog,
  type RedemptionExportData,
} from './redemptions-export-dialog'
import { useRedemptions } from './redemptions-provider'

type RedemptionsMutateDrawerProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  currentRow?: Redemption
}

const invoiceSourceOptions = [
  { value: 'balance', label: 'Paid balance code (invoice eligible)' },
  {
    value: 'admin_balance',
    label: 'Administrator credit (not invoice eligible)',
  },
  {
    value: 'payment_balance',
    label: 'Payment settlement record (not invoice eligible)',
  },
  { value: 'invoice_fee', label: 'Invoice fee record (not invoice eligible)' },
  {
    value: 'invoice_fee_refund',
    label: 'Invoice fee refund record (not invoice eligible)',
  },
] as const

export function RedemptionsMutateDrawer({
  open,
  onOpenChange,
  currentRow,
}: RedemptionsMutateDrawerProps) {
  const { t } = useTranslation()
  const isUpdate = !!currentRow
  const redemptionId = currentRow?.id
  const { triggerRefresh } = useRedemptions()
  const [isSubmitting, setIsSubmitting] = useState(false)
  const [createdCodes, setCreatedCodes] = useState<RedemptionExportData | null>(
    null
  )
  const [redemptionLoadState, setRedemptionLoadState] = useState<
    'idle' | 'loading' | 'ready' | 'error'
  >('idle')
  const [loadedRedemption, setLoadedRedemption] = useState<Redemption | null>(
    null
  )

  const form = useForm<RedemptionFormValues>({
    resolver: zodResolver(getRedemptionFormSchema(t)),
    defaultValues: REDEMPTION_FORM_DEFAULT_VALUES,
  })

  // Load existing data when updating
  useEffect(() => {
    if (!open) {
      form.reset(REDEMPTION_FORM_DEFAULT_VALUES)
      setRedemptionLoadState('idle')
      setLoadedRedemption(null)
      return
    }

    if (!isUpdate || redemptionId === undefined) {
      form.reset(REDEMPTION_FORM_DEFAULT_VALUES)
      setRedemptionLoadState('ready')
      setLoadedRedemption(null)
      return
    }

    let ignoreResult = false

    form.reset(REDEMPTION_FORM_DEFAULT_VALUES)
    setRedemptionLoadState('loading')
    setLoadedRedemption(null)

    void getRedemption(redemptionId)
      .then((result) => {
        if (ignoreResult) return

        if (
          !result.success ||
          !result.data ||
          result.data.id !== redemptionId
        ) {
          setRedemptionLoadState('error')
          handleServerError(result, t('Failed to load'))
          return
        }

        form.reset(transformRedemptionToFormDefaults(result.data))
        setLoadedRedemption(result.data)
        setRedemptionLoadState('ready')
      })
      .catch((error: unknown) => {
        if (ignoreResult) return

        setRedemptionLoadState('error')
        handleServerError(error)
      })

    return () => {
      ignoreResult = true
    }
  }, [open, isUpdate, redemptionId, form, t])

  const isUpdateReady =
    !isUpdate ||
    (redemptionLoadState === 'ready' && loadedRedemption?.id === redemptionId)
  const isLoadingRedemption = redemptionLoadState === 'loading'
  const watchedValues = form.watch()
  const draft = useDialogDraft({
    key: `redemption:${redemptionId ?? 'create'}`,
    open: open && redemptionLoadState === 'ready',
    values: {
      name: watchedValues.name,
      quota_dollars: watchedValues.quota_dollars,
      expired_time: watchedValues.expired_time?.getTime() ?? null,
      count: watchedValues.count,
      invoice_source_type: isUpdate
        ? undefined
        : watchedValues.invoice_source_type,
      invoice_source_ref: isUpdate
        ? undefined
        : watchedValues.invoice_source_ref,
      invoice_amount_cny: isUpdate
        ? undefined
        : watchedValues.invoice_amount_cny,
    },
    fields: [
      'name',
      'quota_dollars',
      'expired_time',
      'count',
      ...(!isUpdate
        ? ([
            'invoice_source_type',
            'invoice_source_ref',
            'invoice_amount_cny',
          ] as const)
        : []),
    ],
    signature: JSON.stringify([
      loadedRedemption?.name,
      loadedRedemption?.quota,
      loadedRedemption?.status,
      loadedRedemption?.expired_time,
      loadedRedemption?.redeemed_time,
      loadedRedemption?.invoice_source_type,
      loadedRedemption?.invoice_source_ref,
      loadedRedemption?.invoice_amount_cny,
      getCurrencyDisplay(),
    ]),
    onRestore: (saved) => {
      if (!isUpdate) {
        const source = REDEMPTION_INVOICE_SOURCE_TYPES.find(
          (value) => value === saved.invoice_source_type
        )
        if (source) {
          form.setValue('invoice_source_type', source, { shouldDirty: true })
        }
        if (typeof saved.invoice_source_ref === 'string') {
          form.setValue('invoice_source_ref', saved.invoice_source_ref, {
            shouldDirty: true,
          })
        }
        if (typeof saved.invoice_amount_cny === 'string') {
          form.setValue(
            'invoice_amount_cny',
            source && source !== 'balance' ? '' : saved.invoice_amount_cny,
            { shouldDirty: true }
          )
        }
      }
      if (typeof saved.name === 'string') {
        form.setValue('name', saved.name, { shouldDirty: true })
      }
      if (typeof saved.quota_dollars === 'number') {
        form.setValue('quota_dollars', saved.quota_dollars, {
          shouldDirty: true,
        })
      }
      if (typeof saved.count === 'number') {
        form.setValue('count', saved.count, { shouldDirty: true })
      }
      if (
        saved.expired_time === null ||
        typeof saved.expired_time === 'number'
      ) {
        form.setValue(
          'expired_time',
          saved.expired_time === null ? null : new Date(saved.expired_time),
          { shouldDirty: true }
        )
      }
    },
  })

  const onSubmit = async (data: RedemptionFormValues) => {
    if (isUpdate && (!currentRow || !loadedRedemption || !isUpdateReady)) {
      return
    }

    setIsSubmitting(true)
    try {
      const basePayload = transformFormDataToPayload(
        data,
        isUpdate ? 'update' : 'create'
      )

      if (isUpdate && currentRow && loadedRedemption) {
        const quota = form.getFieldState('quota_dollars').isDirty
          ? basePayload.quota
          : loadedRedemption.quota
        const result = await updateRedemption({
          ...basePayload,
          quota,
          id: currentRow.id,
        })
        if (result.success) {
          draft.markSubmitted()
          toast.success(t(SUCCESS_MESSAGES.REDEMPTION_UPDATED))
          onOpenChange(false)
          triggerRefresh()
        } else {
          handleServerError(result)
        }
      } else {
        // Create mode
        const result = await createRedemption(basePayload)
        const keys = Array.isArray(result.data)
          ? result.data.filter(
              (key) => typeof key === 'string' && key.trim() !== ''
            )
          : []
        if (keys.length > 0) {
          draft.markSubmitted()
          setCreatedCodes({
            keys,
            partial: !result.success || keys.length !== basePayload.count,
            name: basePayload.name,
            quota: formatQuotaWithCurrency(basePayload.quota, {
              abbreviate: false,
            }),
          })
          onOpenChange(false)
          triggerRefresh()
        } else if (result.success) {
          draft.markSubmitted()
          onOpenChange(false)
          toast.error(
            t('No codes were returned. Check the list before retrying.')
          )
          triggerRefresh()
        } else {
          handleServerError(result)
        }
      }
    } catch (error) {
      handleServerError(error)
    } finally {
      setIsSubmitting(false)
    }
  }

  const handleSubmit = (event: FormEvent<HTMLFormElement>) => {
    if (!isUpdate) {
      const name = form.getValues('name')
      if (!name?.trim()) {
        const quota = parseQuotaFromDollars(form.getValues('quota_dollars'))
        form.setValue('name', formatQuota(quota), { shouldValidate: true })
      }
    }

    void form.handleSubmit(onSubmit)(event)
  }

  const handleSetExpiry = (months: number, days: number, hours: number) => {
    const newDate = addTimeToDate(months, days, hours)
    form.setValue('expired_time', newDate ?? null)
  }

  const { meta: currencyMeta } = getCurrencyDisplay()
  const currencyLabel = getCurrencyLabel()
  const tokensOnly = currencyMeta.kind === 'tokens'
  const quotaStep = getEditableQuotaStep()
  const quotaLabel = t('Quota ({{currency}})', { currency: currencyLabel })
  const quotaPlaceholder = tokensOnly
    ? t('Enter quota in tokens')
    : t('Enter quota in {{currency}}', { currency: currencyLabel })
  const savedSourceLabel = invoiceSourceOptions.find(
    (option) =>
      option.value === (loadedRedemption?.invoice_source_type || 'balance')
  )?.label
  let savedInvoiceAmountLabel = t('Use configured conversion rate')
  if (
    loadedRedemption?.invoice_source_type &&
    loadedRedemption.invoice_source_type !== 'balance'
  ) {
    savedInvoiceAmountLabel = t('Not invoice eligible')
  }
  if (loadedRedemption?.invoice_amount_cny) {
    savedInvoiceAmountLabel = `${loadedRedemption.invoice_amount_cny} CNY`
  }
  let submitButtonLabel = t('Save changes')
  if (isLoadingRedemption) {
    submitButtonLabel = t('Loading...')
  } else if (isSubmitting) {
    submitButtonLabel = t('Saving...')
  }

  return (
    <>
      <Sheet open={open} onOpenChange={onOpenChange}>
        <SheetContent
          className={sideDrawerContentClassName('sm:max-w-[600px]')}
        >
          <SheetHeader className={sideDrawerHeaderClassName()}>
            <SheetTitle>
              {isUpdate
                ? t('Update Redemption Code')
                : t('Create Redemption Code')}
            </SheetTitle>
            <SheetDescription>
              {isUpdate
                ? t('Update the redemption code by providing necessary info.')
                : t(
                    'Add new redemption code(s) by providing necessary info.'
                  )}{' '}
              {t('Click save when you&apos;re done.')}
            </SheetDescription>
          </SheetHeader>
          <Form {...form}>
            {draft.restored && (
              <div
                role='status'
                className='bg-muted/50 mx-4 flex items-center justify-between gap-3 rounded-lg px-3 py-2 text-sm sm:mx-6'
              >
                <span>{t('Restored your unsaved changes.')}</span>
                <Button
                  type='button'
                  variant='ghost'
                  size='sm'
                  onClick={() => {
                    const resetValues = loadedRedemption
                      ? transformRedemptionToFormDefaults(loadedRedemption)
                      : REDEMPTION_FORM_DEFAULT_VALUES
                    draft.discard({
                      ...resetValues,
                      count: resetValues.count,
                      expired_time: resetValues.expired_time?.getTime() ?? null,
                    })
                    form.reset(resetValues)
                  }}
                >
                  {t('Discard changes')}
                </Button>
              </div>
            )}
            <form
              id='redemption-form'
              onSubmit={handleSubmit}
              className={sideDrawerFormClassName()}
              aria-busy={isLoadingRedemption}
            >
              <fieldset
                disabled={!isUpdateReady || isSubmitting}
                className='contents'
              >
                <SideDrawerSection>
                  <FormField
                    control={form.control}
                    name='name'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{t('Name')}</FormLabel>
                        <FormControl>
                          <Input {...field} placeholder={t('Enter a name')} />
                        </FormControl>
                        <FormDescription>
                          {t('Name for this redemption code (1-20 characters)')}
                        </FormDescription>
                        <FormMessage />
                      </FormItem>
                    )}
                  />

                  <FormField
                    control={form.control}
                    name='quota_dollars'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{quotaLabel}</FormLabel>
                        <FormControl>
                          <Input
                            {...field}
                            type='number'
                            step={quotaStep}
                            placeholder={quotaPlaceholder}
                            onChange={(e) =>
                              field.onChange(
                                Number.parseFloat(e.target.value) || 0
                              )
                            }
                          />
                        </FormControl>
                        <FormDescription>
                          {tokensOnly
                            ? t('Enter the quota amount in tokens')
                            : t('Enter the quota amount in {{currency}}', {
                                currency: currencyLabel,
                              })}
                        </FormDescription>
                        <FormMessage />
                      </FormItem>
                    )}
                  />

                  <FormField
                    control={form.control}
                    name='expired_time'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{t('Expiration Time')}</FormLabel>
                        <div className='flex flex-col gap-2'>
                          <FormControl>
                            <DateTimePicker
                              value={field.value ?? undefined}
                              onChange={(date) => field.onChange(date ?? null)}
                              placeholder={t('Never expires')}
                            />
                          </FormControl>
                          <div className='grid grid-cols-4 gap-1.5 sm:flex sm:gap-2'>
                            <Button
                              type='button'
                              variant='outline'
                              size='sm'
                              onClick={() => handleSetExpiry(0, 0, 0)}
                            >
                              {t('Never')}
                            </Button>
                            <Button
                              type='button'
                              variant='outline'
                              size='sm'
                              onClick={() => handleSetExpiry(1, 0, 0)}
                            >
                              {t('1M')}
                            </Button>
                            <Button
                              type='button'
                              variant='outline'
                              size='sm'
                              onClick={() => handleSetExpiry(0, 7, 0)}
                            >
                              {t('1W')}
                            </Button>
                            <Button
                              type='button'
                              variant='outline'
                              size='sm'
                              onClick={() => handleSetExpiry(0, 1, 0)}
                            >
                              {t('1 Day')}
                            </Button>
                          </div>
                        </div>
                        <FormDescription>
                          {t('Leave empty for never expires')}
                        </FormDescription>
                        <FormMessage />
                      </FormItem>
                    )}
                  />

                  {!isUpdate && (
                    <FormField
                      control={form.control}
                      name='count'
                      render={({ field }) => (
                        <FormItem>
                          <FormLabel>{t('Quantity')}</FormLabel>
                          <FormControl>
                            <Input
                              {...field}
                              type='number'
                              min='1'
                              max='100'
                              placeholder={t('Number of codes to create')}
                              onChange={(e) =>
                                field.onChange(
                                  Number.parseInt(e.target.value, 10) || 1
                                )
                              }
                            />
                          </FormControl>
                          <FormDescription>
                            {t(
                              'Create multiple redemption codes at once (1-100)'
                            )}
                          </FormDescription>
                          <FormMessage />
                        </FormItem>
                      )}
                    />
                  )}
                  {!isUpdate ? (
                    <>
                      <FormField
                        control={form.control}
                        name='invoice_source_type'
                        render={({ field }) => (
                          <FormItem>
                            <FormLabel>{t('Funding source')}</FormLabel>
                            <Select
                              items={invoiceSourceOptions.map((option) => ({
                                value: option.value,
                                label: t(option.label),
                              }))}
                              value={field.value}
                              onValueChange={(value) => {
                                if (!value) return
                                field.onChange(value)
                                if (value !== 'balance') {
                                  form.setValue('invoice_amount_cny', '', {
                                    shouldDirty: true,
                                    shouldValidate: true,
                                  })
                                }
                              }}
                            >
                              <FormControl>
                                <SelectTrigger className='w-full'>
                                  <SelectValue />
                                </SelectTrigger>
                              </FormControl>
                              <SelectContent alignItemWithTrigger={false}>
                                <SelectGroup>
                                  {invoiceSourceOptions.map((option) => (
                                    <SelectItem
                                      key={option.value}
                                      value={option.value}
                                    >
                                      {t(option.label)}
                                    </SelectItem>
                                  ))}
                                </SelectGroup>
                              </SelectContent>
                            </Select>
                            <FormDescription>
                              {t(
                                'Choose administrator credit for non-cash gifts. Settlement and invoice fee records are excluded from invoicing.'
                              )}
                            </FormDescription>
                            <FormMessage />
                          </FormItem>
                        )}
                      />
                      <FormField
                        control={form.control}
                        name='invoice_source_ref'
                        render={({ field }) => (
                          <FormItem>
                            <FormLabel>{t('Funding reference')}</FormLabel>
                            <FormControl>
                              <Input
                                {...field}
                                maxLength={255}
                                autoComplete='off'
                              />
                            </FormControl>
                            <FormDescription>
                              {t(
                                'Optional internal payment or accounting reference.'
                              )}
                            </FormDescription>
                            <FormMessage />
                          </FormItem>
                        )}
                      />
                      <FormField
                        control={form.control}
                        name='invoice_amount_cny'
                        render={({ field }) => (
                          <FormItem>
                            <FormLabel>
                              {t('Actual invoice amount per code (CNY)')}
                            </FormLabel>
                            <FormControl>
                              <Input
                                {...field}
                                inputMode='decimal'
                                maxLength={13}
                                disabled={
                                  watchedValues.invoice_source_type !==
                                  'balance'
                                }
                                autoComplete='off'
                                placeholder={t(
                                  'Use configured conversion rate'
                                )}
                              />
                            </FormControl>
                            <FormDescription>
                              {t(
                                'For paid balance codes, enter the actual cash amount per code. Leave blank to use the configured CNY conversion rate.'
                              )}
                            </FormDescription>
                            <FormMessage />
                          </FormItem>
                        )}
                      />
                    </>
                  ) : (
                    loadedRedemption && (
                      <div className='space-y-2 rounded-lg border p-3 text-sm'>
                        <p className='font-medium'>{t('Funding provenance')}</p>
                        <p className='text-muted-foreground'>
                          {t(
                            'Funding provenance is fixed when the code is created.'
                          )}
                        </p>
                        <dl className='grid grid-cols-[auto_1fr] gap-x-3 gap-y-2'>
                          <dt className='text-muted-foreground'>
                            {t('Funding source')}
                          </dt>
                          <dd>
                            {savedSourceLabel
                              ? t(savedSourceLabel)
                              : loadedRedemption.invoice_source_type}
                          </dd>
                          <dt className='text-muted-foreground'>
                            {t('Funding reference')}
                          </dt>
                          <dd className='break-all'>
                            {loadedRedemption.invoice_source_ref || '—'}
                          </dd>
                          <dt className='text-muted-foreground'>
                            {t('Actual invoice amount per code (CNY)')}
                          </dt>
                          <dd>{savedInvoiceAmountLabel}</dd>
                        </dl>
                      </div>
                    )
                  )}
                </SideDrawerSection>
              </fieldset>
            </form>
          </Form>
          <SheetFooter className={sideDrawerFooterClassName()}>
            <SheetClose render={<Button variant='outline' />}>
              {t('Close')}
            </SheetClose>
            <Button
              form='redemption-form'
              type='submit'
              disabled={isSubmitting || !isUpdateReady}
            >
              {submitButtonLabel}
            </Button>
          </SheetFooter>
        </SheetContent>
      </Sheet>
      {createdCodes && (
        <RedemptionsExportDialog
          data={createdCodes}
          onClose={() => setCreatedCodes(null)}
        />
      )}
    </>
  )
}
