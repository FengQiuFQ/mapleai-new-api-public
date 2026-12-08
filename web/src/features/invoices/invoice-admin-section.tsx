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
import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { useAuthStore } from '@/stores/auth-store'

import { getInvoiceConfig, INVOICE_QUERY_KEY } from './api'
import { InvoiceConfigForm } from './invoice-config-form'
import { InvoiceDetail } from './invoice-detail'
import { InvoiceIssuerConnection } from './invoice-issuer-connection'
import { InvoiceTable } from './invoice-table'
import { useInvoiceHistory } from './use-invoice-history'

export function InvoiceAdminSection() {
  const { t } = useTranslation()
  const userId = useAuthStore((state) => state.auth.user?.id)
  const sessionId = useAuthStore((state) => state.auth.session?.sid)
  const actor = useAuthStore(
    (state) => `${state.auth.user?.role}:${state.auth.user?.subsite_id}`
  )
  const role = useAuthStore((state) => state.auth.user?.role)
  const [selectedId, setSelectedId] = useState<number | null>(null)
  const config = useQuery({
    queryKey: [...INVOICE_QUERY_KEY, userId, sessionId, actor, 'config'],
    queryFn: ({ signal }) => getInvoiceConfig(signal),
    enabled: role === 100,
  })
  const orders = useInvoiceHistory(true, role === 100)
  if (role !== 100) return null
  if (config.isLoading || orders.isLoading) return <LoadingState />
  if (
    config.isError ||
    (!orders.invoices && orders.isError) ||
    !config.data ||
    !orders.invoices
  ) {
    return (
      <ErrorState
        title={t('Failed to load invoices')}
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
        <h3 className='font-medium'>{t('Invoice configuration')}</h3>
        <InvoiceConfigForm
          key={`${userId}:${sessionId}:${actor}:${config.data.version}`}
          config={config.data}
        />
      </section>
      <InvoiceIssuerConnection
        key={`${userId}:${sessionId}:${actor}:${config.data.version}`}
        config={config.data}
      />
      <section className='space-y-3'>
        <h3 className='font-medium'>{t('Invoice review')}</h3>
        <p className='text-muted-foreground text-sm'>
          {t(
            'Review the purchaser, source records and fee before approving issuance. Uncertain submissions require synchronization.'
          )}
        </p>
        <InvoiceTable
          invoices={orders.invoices}
          admin
          onSelect={(invoice) => setSelectedId(invoice.id)}
        />
        {orders.isFetchNextPageError && (
          <p role='alert' className='text-destructive text-sm'>
            {t('Failed to load older invoices. Retry to continue.')}
          </p>
        )}
        {orders.hasNextPage && (
          <Button
            variant='outline'
            disabled={orders.isFetchingNextPage}
            onClick={() => void orders.fetchNextPage()}
          >
            {t('Load older invoices')}
          </Button>
        )}
      </section>
      {selectedId !== null && (
        <InvoiceDetail
          key={`${userId}:${sessionId}:${actor}:${selectedId}`}
          id={selectedId}
          admin
          onClose={() => setSelectedId(null)}
        />
      )}
    </div>
  )
}
