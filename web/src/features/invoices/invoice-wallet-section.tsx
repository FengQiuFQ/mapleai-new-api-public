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
import {
  useInfiniteQuery,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { WalletSection } from '@/features/wallet/components/wallet-section'
import { useAuthStore } from '@/stores/auth-store'

import { getInvoiceOptions, getInvoiceSources, INVOICE_QUERY_KEY } from './api'
import { InvoiceApplyForm } from './invoice-apply-form'
import { InvoiceDetail } from './invoice-detail'
import { InvoiceTable } from './invoice-table'
import { useInvoiceHistory } from './use-invoice-history'

export function InvoiceWalletSection() {
  const { t } = useTranslation()
  const userId = useAuthStore((state) => state.auth.user?.id)
  const sessionId = useAuthStore((state) => state.auth.session?.sid)
  const actor = useAuthStore(
    (state) => `${state.auth.user?.role}:${state.auth.user?.subsite_id}`
  )
  const client = useQueryClient()
  const [selectedId, setSelectedId] = useState<number | null>(null)
  const options = useQuery({
    queryKey: [...INVOICE_QUERY_KEY, userId, sessionId, actor, 'options'],
    queryFn: ({ signal }) => getInvoiceOptions(signal),
  })
  const history = useInvoiceHistory(false)
  const sources = useInfiniteQuery({
    queryKey: [...INVOICE_QUERY_KEY, userId, sessionId, actor, 'sources'],
    initialPageParam: { before_topup: 0, before_redeem: 0 },
    queryFn: ({ signal, pageParam }) =>
      getInvoiceSources(
        signal,
        pageParam.before_topup,
        pageParam.before_redeem
      ),
    getNextPageParam: (last) =>
      last.next_topup === -1 && last.next_redeem === -1
        ? undefined
        : { before_topup: last.next_topup, before_redeem: last.next_redeem },
    enabled: options.data?.enabled === true,
  })
  const sourceItems = useMemo(
    () =>
      sources.data && [
        ...new Map(
          sources.data.pages
            .flatMap((page) => page.items)
            .map((source) => [source.id, source])
        ).values(),
      ],
    [sources.data]
  )
  if (options.isLoading || history.isLoading) return <LoadingState />
  if (
    (!options.data && options.isError) ||
    (!history.invoices && history.isError)
  ) {
    return (
      <ErrorState
        title={t('Failed to load invoices')}
        onRetry={() => {
          void options.refetch()
          void history.refetch()
          if (options.data?.enabled) void sources.refetch()
        }}
      />
    )
  }
  if (
    !options.data ||
    !history.invoices ||
    (!options.data.enabled && history.invoices.length === 0)
  ) {
    return null
  }
  return (
    <WalletSection
      headingId='invoice-heading'
      title={t('Invoices')}
      description={t(
        'Combine eligible paid records and track invoice review, issuance and refunds.'
      )}
    >
      {(options.isError ||
        history.isError ||
        (!sourceItems && sources.isError)) && (
        <ErrorState
          title={t('Failed to load invoices')}
          onRetry={() => {
            void options.refetch()
            void history.refetch()
            if (options.data.enabled) void sources.refetch()
          }}
        />
      )}
      {options.data.enabled &&
        !options.isError &&
        !(!sourceItems && sources.isError) &&
        (sources.isLoading ? (
          <LoadingState />
        ) : (
          sourceItems && (
            <InvoiceApplyForm
              key={`${userId}:${sessionId}:${actor}`}
              options={options.data}
              sources={sourceItems}
              onSubmitted={(id) => {
                setSelectedId(id)
                void client.invalidateQueries({ queryKey: INVOICE_QUERY_KEY })
              }}
            />
          )
        ))}
      {sources.isFetchNextPageError && (
        <p role='alert' className='text-destructive text-sm'>
          {t('Failed to load older invoice sources. Retry to continue.')}
        </p>
      )}
      {options.data.enabled && sources.hasNextPage && (
        <Button
          variant='outline'
          disabled={sources.isFetchingNextPage}
          onClick={() => void sources.fetchNextPage()}
        >
          {t('Load older invoice sources')}
        </Button>
      )}
      <InvoiceTable
        invoices={history.invoices}
        onSelect={(invoice) => setSelectedId(invoice.id)}
      />
      {history.hasNextPage && (
        <Button
          variant='outline'
          disabled={history.isFetchingNextPage}
          onClick={() => void history.fetchNextPage()}
        >
          {t('Load older invoices')}
        </Button>
      )}
      {selectedId !== null && (
        <InvoiceDetail
          key={`${userId}:${sessionId}:${actor}:${selectedId}`}
          id={selectedId}
          onClose={() => setSelectedId(null)}
        />
      )}
    </WalletSection>
  )
}
