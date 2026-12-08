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
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { SecureVerificationDialog } from '@/features/auth/secure-verification/components/secure-verification-dialog'
import { handleServerError } from '@/lib/handle-server-error'
import { useAuthStore } from '@/stores/auth-store'

import {
  CRYPTO_PAYMENT_QUERY_KEY,
  getCryptoPaymentConfig,
  getCryptoPaymentOrders,
} from './api'
import { CryptoConfigForm } from './crypto-config-form'
import { CryptoOrderTable } from './crypto-order-table'
import { useMerchantOperation } from './use-merchant-operation'

export function CryptoAdminSection() {
  const actor = useAuthStore(
    (state) =>
      `${state.auth.user?.id}:${state.auth.session?.sid}:${state.auth.user?.role}:${state.auth.user?.subsite_id}`
  )
  return <CryptoAdminContent key={actor} actor={actor} />
}

function CryptoAdminContent(props: { actor: string }) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const [retryId, setRetryId] = useState<string | null>(null)
  const [closeId, setCloseId] = useState<string | null>(null)
  const config = useQuery({
    queryKey: [...CRYPTO_PAYMENT_QUERY_KEY, props.actor, 'config'],
    queryFn: ({ signal }) => getCryptoPaymentConfig(signal),
  })
  const orders = useQuery({
    queryKey: [...CRYPTO_PAYMENT_QUERY_KEY, props.actor, 'admin'],
    queryFn: ({ signal }) => getCryptoPaymentOrders(true, signal),
  })
  const operation = useMerchantOperation()
  async function perform(action: 'retry' | 'close_review', id: string) {
    setRetryId(null)
    setCloseId(null)
    try {
      await operation.run(
        action,
        id,
        action === 'retry' ? {} : { provider_checked: true }
      )
      await client.invalidateQueries({ queryKey: CRYPTO_PAYMENT_QUERY_KEY })
    } catch (error) {
      handleServerError(error)
    }
  }

  if (config.isLoading || orders.isLoading) return <LoadingState />
  if (config.isError || orders.isError || !config.data) {
    return (
      <ErrorState
        onRetry={() => {
          void config.refetch()
          void orders.refetch()
        }}
      />
    )
  }

  return (
    <div className='space-y-6'>
      <section className='space-y-3'>
        <h3 className='font-medium'>{t('Merchant crypto payments')}</h3>
        {!config.data.valid && (
          <p className='text-warning text-sm' role='status'>
            {t(
              'Configuration is incomplete. Checkout remains unavailable until the configuration is valid.'
            )}
          </p>
        )}
        <CryptoConfigForm config={config.data} />
      </section>
      <section className='space-y-3'>
        <h3 className='font-medium'>{t('Crypto payment recovery')}</h3>
        <p className='text-muted-foreground text-sm'>
          {t(
            'Only verified payments may retry wallet credit. Unknown checkout creation requires provider reconciliation and is never recreated automatically.'
          )}
        </p>
        <CryptoOrderTable
          orders={orders.data ?? []}
          admin
          busy={operation.busy}
          onRetry={(order) => setRetryId(order.id)}
          onCloseReview={(order) => setCloseId(order.id)}
        />
      </section>
      <ConfirmDialog
        open={Boolean(retryId)}
        onOpenChange={(open) => {
          if (!open) setRetryId(null)
        }}
        title={t('Retry credit')}
        desc={t(
          'Retry the wallet credit for this verified payment. The receipt prevents duplicate credits.'
        )}
        isLoading={operation.busy}
        handleConfirm={() => {
          if (retryId) void perform('retry', retryId)
        }}
      />
      <ConfirmDialog
        open={Boolean(closeId)}
        onOpenChange={(open) => {
          if (!open) setCloseId(null)
        }}
        title={t('Close after reconciliation')}
        desc={t(
          'I checked the provider and want to close this unresolved checkout. Late verified payments are still credited.'
        )}
        isLoading={operation.busy}
        handleConfirm={() => {
          if (closeId) void perform('close_review', closeId)
        }}
      />
      <SecureVerificationDialog {...operation.dialogProps} />
    </div>
  )
}
