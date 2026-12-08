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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useEffect, useRef, useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { z } from 'zod'

import { ErrorState } from '@/components/error-state'
import { Button } from '@/components/ui/button'
import {
  Form,
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { WalletSection } from '@/features/wallet/components/wallet-section'
import { useAuthStore } from '@/stores/auth-store'

import {
  CRYPTO_PAYMENT_QUERY_KEY,
  createCryptoPayment,
  getCryptoPaymentOptions,
  getCryptoPaymentOrders,
} from './api'
import { CryptoOrderDialog } from './crypto-order-dialog'
import { CryptoOrderTable } from './crypto-order-table'

const amountSchema = z.object({
  amount: z
    .string()
    .regex(
      /^[0-9]{1,10}(\.[0-9]{1,2})?$/,
      'Enter an amount with at most two decimal places'
    ),
})

export function CryptoWalletSection(props: { resumeOrderId?: string }) {
  const actor = useAuthStore(
    (state) =>
      `${state.auth.user?.id}:${state.auth.session?.sid}:${state.auth.user?.role}:${state.auth.user?.subsite_id}`
  )
  return (
    <CryptoWalletContent
      key={actor}
      actor={actor}
      resumeOrderId={props.resumeOrderId}
    />
  )
}

function CryptoWalletContent(props: { resumeOrderId?: string; actor: string }) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const [orderId, setOrderId] = useState<string | null>(
    props.resumeOrderId ?? null
  )
  const request = useRef<{ amount: string; id: string } | null>(null)
  const options = useQuery({
    queryKey: [...CRYPTO_PAYMENT_QUERY_KEY, props.actor, 'options'],
    queryFn: ({ signal }) => getCryptoPaymentOptions(signal),
  })
  const orders = useQuery({
    queryKey: [...CRYPTO_PAYMENT_QUERY_KEY, props.actor, 'self'],
    queryFn: ({ signal }) => getCryptoPaymentOrders(false, signal),
    refetchInterval: (query) =>
      query.state.data?.some((order) =>
        ['creating', 'pending', 'paid'].includes(order.status)
      )
        ? 5000
        : false,
  })
  const form = useForm<z.infer<typeof amountSchema>>({
    resolver: zodResolver(amountSchema),
    defaultValues: { amount: '' },
  })
  const create = useMutation({
    mutationFn: (value: { amount: string; id: string }) =>
      createCryptoPayment(value.amount, value.id),
    onSuccess: async (order) => {
      request.current = null
      setOrderId(order.id)
      await client.invalidateQueries({ queryKey: CRYPTO_PAYMENT_QUERY_KEY })
    },
  })

  useEffect(() => {
    if (props.resumeOrderId) setOrderId(props.resumeOrderId)
  }, [props.resumeOrderId])

  if (options.isError || orders.isError) {
    return (
      <ErrorState
        title={t('Failed to load crypto payment orders')}
        onRetry={() => {
          void options.refetch()
          void orders.refetch()
        }}
      />
    )
  }
  if (
    !options.data ||
    !orders.data ||
    (!options.data.enabled && orders.data.length === 0)
  ) {
    return null
  }
  const config = options.data

  return (
    <WalletSection
      headingId='crypto-payment-heading'
      title={t('Crypto payments')}
      description={t(
        'Use the configured token and network. Credit amounts are fixed when an order is created.'
      )}
    >
      {config.enabled && (
        <Form {...form}>
          <form
            className='space-y-3 rounded-xl border p-4'
            onSubmit={form.handleSubmit((values) => {
              if (
                !request.current ||
                request.current.amount !== values.amount
              ) {
                request.current = {
                  amount: values.amount,
                  id: crypto.randomUUID(),
                }
              }
              create.mutate(request.current)
            })}
          >
            <p className='text-muted-foreground text-sm'>
              {config.token} · {config.network} · {t('Payment currency')}:{' '}
              {config.currency}
            </p>
            <p className='text-muted-foreground text-xs'>
              {t(
                'Each payment currency unit adds {{rate}} USD of wallet credit.',
                { rate: config.credit_usd_per_unit }
              )}
            </p>
            <div className='flex flex-col gap-3 sm:flex-row sm:items-end'>
              <FormField
                control={form.control}
                name='amount'
                render={({ field }) => (
                  <FormItem className='min-w-0 flex-1'>
                    <FormLabel>
                      {t('Payment amount')} ({config.currency})
                    </FormLabel>
                    <FormControl>
                      <Input
                        {...field}
                        inputMode='decimal'
                        autoComplete='off'
                        maxLength={13}
                        placeholder={`${config.minimum} – ${config.maximum}`}
                        disabled={create.isPending}
                      />
                    </FormControl>
                    <FormMessage />
                  </FormItem>
                )}
              />
              <Button type='submit' disabled={create.isPending}>
                {create.isPending
                  ? t('Creating payment')
                  : t('Create payment order')}
              </Button>
            </div>
          </form>
        </Form>
      )}
      {orders.data.length > 0 && (
        <>
          <p className='text-muted-foreground text-xs'>
            {t('Latest 100 crypto payment orders')}
          </p>
          <CryptoOrderTable
            orders={orders.data}
            onSelect={(order) => setOrderId(order.id)}
          />
        </>
      )}
      <CryptoOrderDialog orderId={orderId} onClose={() => setOrderId(null)} />
    </WalletSection>
  )
}
