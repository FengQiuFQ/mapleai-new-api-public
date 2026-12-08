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
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'
import { formatQuota } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'

import { previewInvoice, submitInvoice } from './api'
import type {
  InvoiceApplication,
  InvoiceOptions,
  InvoicePreview,
  InvoiceSelection,
  InvoiceSource,
} from './types'
import { useInvoiceLifecycle } from './use-invoice-lifecycle'

const selectClass =
  'border-input bg-background h-9 w-full rounded-lg border px-3 text-sm'

export function InvoiceApplyForm(props: {
  options: InvoiceOptions
  sources: InvoiceSource[]
  onSubmitted: (id: number) => void
}) {
  const { t } = useTranslation()
  const lifecycle = useInvoiceLifecycle()
  const [selected, setSelected] = useState<string[]>([])
  useEffect(() => {
    setSelected((previous) => {
      const next = previous.filter((id) =>
        props.sources.some((source) => source.id === id && source.eligible)
      )
      return next.length === previous.length ? previous : next
    })
  }, [props.sources])
  const [category, setCategory] = useState<'normal' | 'special'>('normal')
  const [seller, setSeller] = useState<'default' | 'tech'>('default')
  const taxRates = props.options.tax_rates[`${seller}_${category}`] ?? []
  const [taxRate, setTaxRate] = useState('')
  const [busy, setBusy] = useState(false)
  const [preview, setPreview] = useState<{
    key: string
    value: InvoicePreview
  } | null>(null)
  const request = useRef<{ key: string; id: string } | null>(null)
  const formRef = useRef<HTMLFormElement>(null)
  const gate = useRef(false)
  const selection: InvoiceSelection = {
    source_ids: [...selected].sort(),
    category,
    seller,
    tax_rate: taxRates.includes(taxRate) ? taxRate : taxRates[0] || '',
  }
  const selectionKey = JSON.stringify(selection)
  const confirmed = preview?.key === selectionKey ? preview.value : null

  async function loadPreview() {
    if (gate.current || selected.length === 0) return
    gate.current = true
    setBusy(true)
    const attempt = lifecycle.begin()
    try {
      const value = await previewInvoice(selection, attempt.signal)
      if (attempt.valid()) setPreview({ key: selectionKey, value })
    } catch (error) {
      if (attempt.valid()) handleServerError(error)
    } finally {
      gate.current = false
      if (attempt.valid()) setBusy(false)
      attempt.finish()
    }
  }

  async function submit(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (gate.current || !confirmed?.sufficient_balance || !formRef.current) {
      return
    }
    const form = new FormData(formRef.current)
    const fields = Object.fromEntries(
      [
        'buyer_name',
        'buyer_tax_id',
        'item_name',
        'specification',
        'unit',
        'remark',
      ].map((key) => [key, String(form.get(key) ?? '').trim()])
    )
    const payload = { ...selection, ...fields }
    const key = JSON.stringify(payload)
    if (!request.current || request.current.key !== key) {
      request.current = { key, id: crypto.randomUUID() }
    }
    gate.current = true
    setBusy(true)
    const attempt = lifecycle.begin()
    try {
      const result = await submitInvoice(
        {
          ...payload,
          idempotency_key: request.current.id,
        } as InvoiceApplication,
        attempt.signal
      )
      if (!attempt.valid()) return
      request.current = null
      toast.success(t('Invoice application submitted'))
      props.onSubmitted(result.invoice.id)
    } catch (error) {
      if (attempt.valid()) handleServerError(error)
    } finally {
      gate.current = false
      if (attempt.valid()) setBusy(false)
      attempt.finish()
    }
  }

  return (
    <form
      ref={formRef}
      onSubmit={submit}
      className='space-y-4 rounded-xl border p-4'
    >
      <fieldset disabled={busy} className='space-y-3'>
        <legend className='mb-2 font-medium'>
          {t('Select invoice sources')}
        </legend>
        <p className='text-muted-foreground text-sm'>
          {t(
            'Select paid records to combine into one invoice. Existing invoices and unsupported records remain unavailable.'
          )}
        </p>
        <div className='max-h-64 space-y-2 overflow-y-auto overscroll-contain'>
          {props.sources.length === 0 && (
            <p className='text-muted-foreground text-sm'>
              {t('No eligible invoice sources yet')}
            </p>
          )}
          {props.sources.map((source) => (
            <label
              key={source.id}
              className='flex min-h-11 cursor-pointer items-start gap-3 rounded-lg border p-3'
            >
              <Checkbox
                className='mt-0.5'
                disabled={
                  !source.eligible ||
                  (selected.length >= 100 && !selected.includes(source.id))
                }
                checked={selected.includes(source.id)}
                onCheckedChange={(checked) =>
                  setSelected((previous) =>
                    checked === true
                      ? [...previous, source.id]
                      : previous.filter((id) => id !== source.id)
                  )
                }
              />
              <span className='min-w-0 flex-1'>
                <span className='block truncate text-sm'>
                  {source.reference}
                </span>
                {!source.eligible && (
                  <span className='text-muted-foreground text-xs'>
                    {t(
                      source.reason ||
                        'This record is unavailable for invoicing'
                    )}
                  </span>
                )}
              </span>
              <span className='shrink-0 text-sm tabular-nums'>
                {source.amount_cny} CNY
              </span>
            </label>
          ))}
        </div>
        <p className='text-muted-foreground text-xs' aria-live='polite'>
          {t('Selected records')}: {selected.length} / 100
        </p>
        <p className='text-muted-foreground text-sm'>
          {t('Available wallet balance')}:{' '}
          {formatQuota(props.options.user_balance)}
        </p>
        <div className='grid gap-3 sm:grid-cols-3'>
          <div className='space-y-2'>
            <Label htmlFor='invoice-category'>{t('Invoice category')}</Label>
            <select
              id='invoice-category'
              className={selectClass}
              value={category}
              onChange={(event) => {
                setCategory(event.target.value as typeof category)
                setTaxRate('')
              }}
            >
              <option value='normal'>{t('Ordinary invoice')}</option>
              <option value='special'>{t('Special invoice')}</option>
            </select>
          </div>
          <div className='space-y-2'>
            <Label htmlFor='invoice-seller'>{t('Invoice seller')}</Label>
            <select
              id='invoice-seller'
              className={selectClass}
              value={seller}
              onChange={(event) => {
                setSeller(event.target.value as typeof seller)
                setTaxRate('')
              }}
            >
              <option value='default'>{t('Default seller')}</option>
              <option value='tech'>{t('Technology services')}</option>
            </select>
          </div>
          <div className='space-y-2'>
            <Label htmlFor='invoice-tax'>{t('Tax rate')}</Label>
            <select
              id='invoice-tax'
              className={selectClass}
              value={selection.tax_rate}
              onChange={(event) => setTaxRate(event.target.value)}
            >
              {taxRates.map((rate) => (
                <option key={rate} value={rate}>
                  {rate === 'EXEMPT'
                    ? t('Tax exempt')
                    : `${rate.replace(/%$/, '')}%`}
                </option>
              ))}
            </select>
          </div>
        </div>
        <Button
          type='button'
          variant='outline'
          onClick={() => void loadPreview()}
          disabled={selected.length === 0 || !selection.tax_rate || busy}
        >
          {t('Preview invoice fees')}
        </Button>
      </fieldset>
      {confirmed && (
        <div
          className='space-y-2 rounded-lg border p-3 text-sm'
          aria-live='polite'
        >
          <div className='flex justify-between gap-3'>
            <span>{t('Invoice amount')}</span>
            <span className='tabular-nums'>
              {confirmed.invoice_amount_cny} CNY
            </span>
          </div>
          <div className='flex justify-between gap-3'>
            <span>{t('Service fee')}</span>
            <span className='tabular-nums'>{confirmed.fee_amount_cny} CNY</span>
          </div>
          <p className='text-muted-foreground text-xs'>
            {t(
              'The service fee is deducted from your wallet when the application is accepted. Rejected requests return the fee.'
            )}
          </p>
          <p className='text-muted-foreground text-xs'>
            {t('Wallet balance after invoice fee')}:{' '}
            {formatQuota(confirmed.remaining_quota)}
          </p>
          {!confirmed.sufficient_balance && (
            <p className='text-destructive' role='alert'>
              {t('Insufficient wallet balance for the invoice fee')}
            </p>
          )}
        </div>
      )}
      <fieldset disabled={busy} className='grid gap-3 sm:grid-cols-2'>
        <div className='space-y-2'>
          <Label htmlFor='invoice-buyer'>{t('Invoice purchaser')}</Label>
          <Input
            id='invoice-buyer'
            name='buyer_name'
            required
            maxLength={200}
            autoComplete='organization'
          />
        </div>
        <div className='space-y-2'>
          <Label htmlFor='invoice-tax-id'>
            {t('Tax identification number')}
          </Label>
          <Input
            id='invoice-tax-id'
            name='buyer_tax_id'
            required={category === 'special'}
            maxLength={64}
            autoComplete='off'
          />
        </div>
        <div className='space-y-2 sm:col-span-2'>
          <Label htmlFor='invoice-item'>{t('Invoice item')}</Label>
          <Input
            id='invoice-item'
            name='item_name'
            required
            maxLength={200}
            defaultValue={props.options.default_item}
          />
        </div>
        <div className='space-y-2'>
          <Label htmlFor='invoice-specification'>{t('Specification')}</Label>
          <Input
            id='invoice-specification'
            name='specification'
            maxLength={200}
          />
        </div>
        <div className='space-y-2'>
          <Label htmlFor='invoice-unit'>{t('Unit')}</Label>
          <Input id='invoice-unit' name='unit' maxLength={32} />
        </div>
        <div className='space-y-2 sm:col-span-2'>
          <Label htmlFor='invoice-remark'>{t('Remark')}</Label>
          <Textarea id='invoice-remark' name='remark' maxLength={500} />
        </div>
      </fieldset>
      <Button type='submit' disabled={busy || !confirmed?.sufficient_balance}>
        {busy ? t('Processing') : t('Submit invoice application')}
      </Button>
    </form>
  )
}
