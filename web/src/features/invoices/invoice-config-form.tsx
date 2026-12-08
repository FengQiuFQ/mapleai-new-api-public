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
import { useQueryClient } from '@tanstack/react-query'
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { SecureVerificationDialog } from '@/features/auth/secure-verification/components/secure-verification-dialog'
import { handleServerError } from '@/lib/handle-server-error'

import { INVOICE_QUERY_KEY } from './api'
import type { InvoiceConfig, InvoiceConfigInput } from './types'
import { useInvoiceOperation } from './use-invoice-operation'

const fields = [
  { name: 'api_base_url', label: 'Invoice issuer API base URL', type: 'url' },
  {
    name: 'surcharge_percent',
    label: 'Invoice surcharge percentage',
    type: 'text',
  },
  { name: 'cny_to_balance_rate', label: 'Wallet units per CNY', type: 'text' },
  { name: 'default_item', label: 'Default invoice item', type: 'text' },
  {
    name: 'min_amount_cny',
    label: 'Minimum invoice amount (CNY)',
    type: 'text',
  },
] as const

function draft(config: InvoiceConfig): InvoiceConfigInput {
  const {
    api_key_configured: _key,
    webhook_secret_configured: _webhook,
    ...configuration
  } = config
  return {
    configuration,
    api_key: '',
    webhook_secret: '',
    clear_api_key: false,
    clear_webhook_secret: false,
  }
}

export function InvoiceConfigForm({ config }: { config: InvoiceConfig }) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const operation = useInvoiceOperation()
  const [values, setValues] = useState(() => draft(config))
  const mounted = useRef(false)
  const gate = useRef(false)
  useEffect(() => {
    mounted.current = true
    return () => {
      mounted.current = false
    }
  }, [])
  function clearSecrets() {
    setValues((previous) => ({ ...previous, api_key: '', webhook_secret: '' }))
  }
  async function save(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (gate.current) return
    gate.current = true
    try {
      const result = await operation.run<InvoiceConfig>('configure', 0, values)
      if (!result || !mounted.current) return
      setValues(draft(result))
      toast.success(t('Invoice configuration saved'))
      await client.invalidateQueries({ queryKey: INVOICE_QUERY_KEY })
    } catch (error) {
      if (mounted.current) handleServerError(error)
    } finally {
      gate.current = false
      if (mounted.current) clearSecrets()
    }
  }
  return (
    <>
      <form className='space-y-4' onSubmit={save}>
        <div className='flex items-center justify-between gap-4'>
          <Label htmlFor='invoice-enabled'>
            {t('Enable invoice applications')}
          </Label>
          <Switch
            id='invoice-enabled'
            checked={values.configuration.enabled}
            disabled={operation.busy}
            onCheckedChange={(enabled) =>
              setValues((previous) => ({
                ...previous,
                configuration: { ...previous.configuration, enabled },
              }))
            }
          />
        </div>
        <p className='text-muted-foreground text-sm'>
          {t(
            'Configure the invoice issuer and fee policy before enabling applications. Changing the API origin requires new credentials and reconciliation of active requests.'
          )}
        </p>
        <fieldset
          disabled={operation.busy}
          className='grid gap-4 sm:grid-cols-2'
        >
          {fields.map((field) => (
            <div key={field.name} className='space-y-2'>
              <Label htmlFor={`invoice-config-${field.name}`}>
                {t(field.label)}
              </Label>
              <Input
                id={`invoice-config-${field.name}`}
                type={field.type}
                value={values.configuration[field.name]}
                maxLength={field.name === 'api_base_url' ? 2048 : 200}
                onChange={(event) =>
                  setValues((previous) => ({
                    ...previous,
                    configuration: {
                      ...previous.configuration,
                      [field.name]: event.target.value,
                    },
                  }))
                }
                autoComplete='off'
                required
              />
            </div>
          ))}
          <div className='space-y-2'>
            <Label htmlFor='invoice-api-key'>
              {t('Invoice issuer API key')}
            </Label>
            <Input
              id='invoice-api-key'
              type='password'
              autoComplete='new-password'
              value={values.api_key}
              maxLength={2048}
              onChange={(event) =>
                setValues((previous) => ({
                  ...previous,
                  api_key: event.target.value,
                }))
              }
              placeholder={
                config.api_key_configured
                  ? t('Configured; leave blank to keep')
                  : t('Not configured')
              }
            />
          </div>
          <div className='space-y-2'>
            <Label htmlFor='invoice-webhook-secret'>
              {t('Invoice webhook secret')}
            </Label>
            <Input
              id='invoice-webhook-secret'
              type='password'
              autoComplete='new-password'
              value={values.webhook_secret}
              maxLength={2048}
              onChange={(event) =>
                setValues((previous) => ({
                  ...previous,
                  webhook_secret: event.target.value,
                }))
              }
              placeholder={
                config.webhook_secret_configured
                  ? t('Configured; leave blank to keep')
                  : t('Not configured')
              }
            />
          </div>
          <label className='flex min-h-11 items-center gap-2 text-sm'>
            <Checkbox
              checked={values.clear_api_key}
              disabled={values.configuration.enabled}
              onCheckedChange={(checked) =>
                setValues((previous) => ({
                  ...previous,
                  clear_api_key: checked === true,
                }))
              }
            />
            {t('Remove saved invoice API key')}
          </label>
          <label className='flex min-h-11 items-center gap-2 text-sm'>
            <Checkbox
              checked={values.clear_webhook_secret}
              onCheckedChange={(checked) =>
                setValues((previous) => ({
                  ...previous,
                  clear_webhook_secret: checked === true,
                }))
              }
            />
            {t('Remove saved invoice webhook secret')}
          </label>
        </fieldset>
        <Button disabled={operation.busy} type='submit'>
          {t('Save invoice configuration')}
        </Button>
      </form>
      <SecureVerificationDialog {...operation.dialogProps} />
    </>
  )
}
