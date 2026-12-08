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
import { useQueryClient } from '@tanstack/react-query'
import { useEffect, useRef, useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { z } from 'zod'

import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import {
  Form,
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import { SecureVerificationDialog } from '@/features/auth/secure-verification/components/secure-verification-dialog'
import { handleServerError } from '@/lib/handle-server-error'

import { CRYPTO_PAYMENT_QUERY_KEY } from './api'
import type { CryptoPaymentConfigResponse } from './types'
import { useMerchantOperation } from './use-merchant-operation'

const configSchema = z.object({
  enabled: z.boolean(),
  merchant_id: z.string().max(64),
  api_base: z.string().max(2048),
  notify_url: z.string().max(2048),
  return_url: z.string().max(2048),
  token: z.string().max(32),
  network: z.string().max(32),
  currency: z.string().max(8),
  minimum: z.string().regex(/^[0-9]{1,7}(\.[0-9]{1,2})?$/),
  maximum: z.string().regex(/^[0-9]{1,7}(\.[0-9]{1,2})?$/),
  credit_usd_per_unit: z.string().regex(/^[0-9]{1,4}(\.[0-9]{1,8})?$/),
  order_ttl_minutes: z.number().int().min(5).max(120),
  secret: z.string().max(2048),
  clear_secret: z.boolean(),
})

const FIELDS = [
  { name: 'merchant_id', label: 'Merchant ID' },
  { name: 'api_base', label: 'Merchant API base URL' },
  { name: 'notify_url', label: 'Payment callback base URL' },
  { name: 'return_url', label: 'Payment return URL' },
  { name: 'token', label: 'Token' },
  { name: 'network', label: 'Network' },
  { name: 'currency', label: 'Payment currency' },
  { name: 'minimum', label: 'Minimum payment amount' },
  { name: 'maximum', label: 'Maximum payment amount' },
  {
    name: 'credit_usd_per_unit',
    label: 'USD wallet credit per payment currency unit',
  },
] as const

export function CryptoConfigForm(props: {
  config: CryptoPaymentConfigResponse
}) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const operation = useMerchantOperation()
  const [saving, setSaving] = useState(false)
  const mounted = useRef(true)
  const savingRef = useRef(false)
  const form = useForm<z.infer<typeof configSchema>>({
    resolver: zodResolver(configSchema),
    defaultValues: {
      ...props.config.configuration,
      secret: '',
      clear_secret: false,
    },
  })
  useEffect(() => {
    mounted.current = true
    return () => {
      mounted.current = false
      form.setValue('secret', '')
    }
  }, [form])

  async function save(values: z.infer<typeof configSchema>) {
    if (savingRef.current) return
    savingRef.current = true
    setSaving(true)
    const { secret, clear_secret, ...configuration } = values
    try {
      const result = await operation.run<CryptoPaymentConfigResponse>(
        'configure',
        '',
        {
          configuration,
          secret,
          clear_secret,
        }
      )
      if (!mounted.current || !result) return
      form.reset({ ...result.configuration, secret: '', clear_secret: false })
      toast.success(t('Crypto payment configuration saved'))
      await client.invalidateQueries({ queryKey: CRYPTO_PAYMENT_QUERY_KEY })
    } catch (error) {
      if (mounted.current) handleServerError(error)
    } finally {
      values.secret = ''
      if (mounted.current) {
        form.setValue('secret', '')
        setSaving(false)
      }
      savingRef.current = false
    }
  }

  return (
    <Form {...form}>
      <form className='space-y-4' onSubmit={form.handleSubmit(save)}>
        <FormField
          control={form.control}
          name='enabled'
          render={({ field }) => (
            <FormItem className='flex items-center justify-between'>
              <FormLabel>{t('Enable merchant crypto payments')}</FormLabel>
              <FormControl>
                <Switch
                  checked={field.value}
                  onCheckedChange={field.onChange}
                  disabled={saving}
                />
              </FormControl>
              <FormMessage />
            </FormItem>
          )}
        />
        <p className='text-muted-foreground text-sm'>
          {t(
            'Configure the merchant gateway, HTTPS callback and wallet conversion before enabling checkout.'
          )}
        </p>
        <div className='grid gap-4 sm:grid-cols-2'>
          {FIELDS.map((item) => (
            <FormField
              key={item.name}
              control={form.control}
              name={item.name}
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t(item.label)}</FormLabel>
                  <FormControl>
                    <Input {...field} autoComplete='off' disabled={saving} />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
          ))}
        </div>
        <p className='text-muted-foreground text-xs'>
          {t(
            'Use https://YOUR_SITE/api/crypto-payment/notify for the callback base. Each order adds its own identifier. Return URL must point to the wallet page.'
          )}
        </p>
        <FormField
          control={form.control}
          name='order_ttl_minutes'
          render={({ field }) => (
            <FormItem>
              <FormLabel>{t('Order lifetime in minutes')}</FormLabel>
              <FormControl>
                <Input
                  type='number'
                  min={5}
                  max={120}
                  value={field.value}
                  onChange={(event) =>
                    field.onChange(Number(event.target.value))
                  }
                  disabled={saving}
                />
              </FormControl>
              <FormMessage />
            </FormItem>
          )}
        />
        <FormField
          control={form.control}
          name='secret'
          render={({ field }) => (
            <FormItem>
              <FormLabel>{t('Merchant signing secret')}</FormLabel>
              <FormControl>
                <Input
                  {...field}
                  type='password'
                  autoComplete='new-password'
                  placeholder={
                    props.config.secret_configured
                      ? t('Configured; leave blank to keep')
                      : t('Not configured')
                  }
                  disabled={saving}
                />
              </FormControl>
              <FormMessage />
            </FormItem>
          )}
        />
        <FormField
          control={form.control}
          name='clear_secret'
          render={({ field }) => (
            <FormItem className='flex items-center gap-2'>
              <FormControl>
                <Checkbox
                  checked={field.value}
                  onCheckedChange={(checked) =>
                    field.onChange(checked === true)
                  }
                  disabled={saving || form.watch('enabled')}
                />
              </FormControl>
              <FormLabel>{t('Remove the saved signing secret')}</FormLabel>
              <FormMessage />
            </FormItem>
          )}
        />
        <Button type='submit' disabled={saving}>
          {t('Save changes')}
        </Button>
      </form>
      <SecureVerificationDialog {...operation.dialogProps} />
    </Form>
  )
}
