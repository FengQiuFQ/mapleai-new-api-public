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
import {
  Activity,
  AlertCircle,
  CheckCircle2,
  Clock3,
  RefreshCw,
} from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import {
  DataTablePagination,
  StaticDataTable,
  useDataTable,
} from '@/components/data-table'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { SectionPageLayout } from '@/components/layout'
import { LoadingState } from '@/components/loading-state'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { DashboardStatGrid } from '@/features/dashboard/components/home/stat-grid'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber, formatTimestampToDate } from '@/lib/format'
import { cn } from '@/lib/utils'
import { useAuthStore } from '@/stores/auth-store'

import {
  getOpsSnapshot,
  listOpsIncidents,
  type OpsIncident,
  type OpsIncidentFilters,
} from './api'
import { IncidentDetailDialog } from './components/incident-detail-dialog'
import { QualityAuditPanel } from './components/quality-audit-panel'
import { RequestCapturePanel } from './components/request-capture-panel'
import { SmallRequestPanel } from './components/small-request-panel'
import { RetentionSettings } from './components/retention-settings'

const EMPTY_INCIDENTS: OpsIncident[] = []
const CATEGORY_LABELS = {
  upstream: 'Service errors',
  internal: 'Internal errors',
  client_request: 'Client request errors',
  client_disconnect: 'Client disconnected',
  rate_limit: 'Rate limited',
  unknown: 'Unknown',
} as const

export function OpsCenter() {
  const { t, i18n } = useTranslation()
  const client = useQueryClient()
  const actor = useAuthStore(
    (state) => `${state.auth.user?.id}:${state.auth.session?.sid}`
  )
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const [filters, setFilters] = useState<OpsIncidentFilters>({
    hours: 24,
    resolved: '',
    category: '',
    requestId: '',
  })
  const [requestDraft, setRequestDraft] = useState('')
  const [pagination, setPagination] = useState({ pageIndex: 0, pageSize: 25 })
  const [selectedId, setSelectedId] = useState<number | null>(null)
  const snapshot = useQuery({
    queryKey: ['ops-center', actor, 'snapshot', filters.hours],
    queryFn: ({ signal }) => getOpsSnapshot(filters.hours, signal),
    retry: false,
    refetchInterval: 30_000,
    refetchIntervalInBackground: false,
  })
  const incidents = useQuery({
    queryKey: ['ops-center', actor, 'incidents', filters, pagination],
    queryFn: ({ signal }) =>
      listOpsIncidents(
        filters,
        pagination.pageIndex + 1,
        pagination.pageSize,
        signal
      ),
    retry: false,
    refetchInterval: 30_000,
    refetchIntervalInBackground: false,
  })
  const { table } = useDataTable({
    data: incidents.data?.items ?? EMPTY_INCIDENTS,
    columns: [],
    totalCount: incidents.data?.total ?? 0,
    manualPagination: true,
    pagination,
    onPaginationChange: setPagination,
    columnVisibilityStorageKey: false,
    columnSizingStorageKey: false,
    ensurePageInRange: (pageCount) => {
      if (
        incidents.isSuccess &&
        !incidents.isFetching &&
        pagination.pageIndex >= Math.max(1, pageCount)
      ) {
        setPagination((previous) => ({
          ...previous,
          pageIndex: Math.max(0, pageCount - 1),
        }))
      }
    },
  })
  const updateFilters = (patch: Partial<OpsIncidentFilters>) => {
    setFilters((previous) => ({ ...previous, ...patch }))
    setPagination((previous) => ({ ...previous, pageIndex: 0 }))
  }
  const data = snapshot.data
  let error: string | undefined
  if (snapshot.isError) {
    error = data
      ? t('Refresh failed. Showing the last loaded data.')
      : t('Failed to load')
  }
  const number = (value: number | undefined) =>
    value == null ? '—' : formatNumber(value, locale)
  const refreshing = snapshot.isFetching || incidents.isFetching
  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>
        <span className='inline-flex items-center gap-2'>
          {t('Operations')}
          <Badge variant='outline'>Root</Badge>
        </span>
      </SectionPageLayout.Title>
      <SectionPageLayout.Content>
        <div className='space-y-4'>
          <div className='flex flex-wrap items-center justify-between gap-3'>
            <p className='text-muted-foreground max-w-2xl text-sm'>
              {t(
                'Traffic health and recorded error attempts. Retried attempts are listed separately from final request outcomes.'
              )}
            </p>
            <div className='flex items-center gap-2'>
              <NativeSelect
                value={filters.hours}
                aria-label={t('Time range')}
                onChange={(event) =>
                  updateFilters({ hours: Number(event.target.value) })
                }
              >
                <NativeSelectOption value={1}>
                  {t('Last hour')}
                </NativeSelectOption>
                <NativeSelectOption value={24}>
                  {t('Last 24 hours')}
                </NativeSelectOption>
                <NativeSelectOption value={168}>
                  {t('Last 7 days')}
                </NativeSelectOption>
              </NativeSelect>
              <Button
                variant='outline'
                size='sm'
                disabled={refreshing}
                onClick={() =>
                  void client.invalidateQueries({ queryKey: ['ops-center'] })
                }
              >
                <RefreshCw
                  className={cn('size-3.5', refreshing && 'animate-spin')}
                  aria-hidden='true'
                />
                {t('Refresh')}
              </Button>
            </div>
          </div>
          <div aria-busy={snapshot.isFetching}>
            <DashboardStatGrid
              stats={[
                {
                  id: 'requests',
                  icon: Activity,
                  label: t('Requests'),
                  value: number(data?.traffic.requests),
                  loading: snapshot.isPending,
                  hint: error,
                },
                {
                  id: 'success',
                  icon: CheckCircle2,
                  label: t('Success rate'),
                  value:
                    data && data.traffic.requests > 0
                      ? `${number((data.traffic.success / data.traffic.requests) * 100)}%`
                      : '—',
                  loading: snapshot.isPending,
                  hint: error,
                },
                {
                  id: 'latency',
                  icon: Clock3,
                  label: t('Average latency'),
                  value:
                    data && data.traffic.requests > 0
                      ? `${number(data.traffic.total_latency_ms / data.traffic.requests)} ms`
                      : '—',
                  loading: snapshot.isPending,
                  hint: error,
                },
                {
                  id: 'errors',
                  icon: AlertCircle,
                  label: t('Unresolved error events'),
                  value: number(data?.errors.unresolved),
                  loading: snapshot.isPending,
                  hint: error,
                },
              ]}
            />
            <p className='text-muted-foreground mt-2 text-xs'>
              {t(
                'Traffic totals include stored performance buckets. The current bucket appears after the performance flush; error events update independently.'
              )}
            </p>
          </div>
          <section
            className='bg-card space-y-4 rounded-lg border p-4 sm:p-5'
            aria-busy={incidents.isFetching}
          >
            <div>
              <h2 className='text-sm font-semibold'>{t('Error events')}</h2>
              <p className='text-muted-foreground mt-1 text-xs'>
                {t(
                  'Events are indexed after this feature is enabled. Earlier errors remain in request logs. Client disconnects and rate limits are listed separately.'
                )}
              </p>
              {data && (
                <p className='text-muted-foreground mt-1 text-xs'>
                  {t(
                    'Server errors: {{server}} · Rate limits: {{rate}} · Client disconnects: {{disconnect}}',
                    {
                      server: number(data.errors.server_5xx),
                      rate: number(data.errors.rate_limit),
                      disconnect: number(data.errors.client_disconnect),
                    }
                  )}
                </p>
              )}
            </div>
            <form
              className='flex flex-wrap items-center gap-2'
              onSubmit={(event) => {
                event.preventDefault()
                updateFilters({ requestId: requestDraft.trim() })
              }}
            >
              <Input
                value={requestDraft}
                onChange={(event) => setRequestDraft(event.target.value)}
                placeholder={t('Request ID')}
                aria-label={t('Request ID')}
                maxLength={128}
                className='h-8 w-full sm:w-64'
              />
              <Button type='submit' size='sm' variant='outline'>
                {t('Search')}
              </Button>
              <NativeSelect
                value={filters.resolved}
                aria-label={t('Status')}
                onChange={(event) =>
                  updateFilters({ resolved: event.target.value })
                }
              >
                <NativeSelectOption value=''>
                  {t('All statuses')}
                </NativeSelectOption>
                <NativeSelectOption value='false'>
                  {t('Unresolved')}
                </NativeSelectOption>
                <NativeSelectOption value='true'>
                  {t('Resolved')}
                </NativeSelectOption>
              </NativeSelect>
              <NativeSelect
                value={filters.category}
                aria-label={t('Category')}
                onChange={(event) =>
                  updateFilters({ category: event.target.value })
                }
              >
                <NativeSelectOption value=''>
                  {t('All categories')}
                </NativeSelectOption>
                {Object.entries(CATEGORY_LABELS).map(([key, label]) => (
                  <NativeSelectOption key={key} value={key}>
                    {t(label)}
                  </NativeSelectOption>
                ))}
              </NativeSelect>
              {(filters.requestId ||
                filters.category ||
                filters.resolved ||
                requestDraft) && (
                <Button
                  type='button'
                  size='sm'
                  variant='ghost'
                  onClick={() => {
                    setRequestDraft('')
                    updateFilters({ resolved: '', category: '', requestId: '' })
                  }}
                >
                  {t('Reset')}
                </Button>
              )}
            </form>
            {incidents.isPending && <LoadingState />}
            {incidents.isError && !incidents.data && (
              <ErrorState
                description={incidents.error.message}
                onRetry={() => void incidents.refetch()}
              />
            )}
            {incidents.isError && incidents.data && (
              <p role='status' className='text-destructive text-xs'>
                {t('Refresh failed. Showing the last loaded data.')}
              </p>
            )}
            {incidents.data && (
              <>
                <div className='hidden md:block'>
                  <StaticDataTable
                    data={incidents.data.items}
                    getRowKey={(row) => row.id}
                    emptyContent={
                      <EmptyState
                        title={t('No error events found.')}
                        className='min-h-28'
                      />
                    }
                    columns={[
                      {
                        id: 'time',
                        header: t('Time'),
                        className: 'w-40',
                        cell: (row) => formatTimestampToDate(row.created_at),
                      },
                      {
                        id: 'request',
                        header: t('Request ID'),
                        cell: (row) => (
                          <button
                            type='button'
                            className='max-w-full truncate text-left font-mono text-xs underline-offset-4 hover:underline'
                            onClick={() => setSelectedId(row.id)}
                          >
                            {row.request_id}
                          </button>
                        ),
                      },
                      {
                        id: 'model',
                        header: t('Model'),
                        cell: (row) => row.model_name || '—',
                      },
                      {
                        id: 'upstream-request',
                        header: t('Channel Request ID'),
                        cell: (row) => row.upstream_request_id || '—',
                      },
                      {
                        id: 'code',
                        header: t('Status Code'),
                        className: 'w-24',
                        cell: (row) => row.status_code || '—',
                      },
                      {
                        id: 'category',
                        header: t('Category'),
                        cell: (row) =>
                          t(
                            CATEGORY_LABELS[
                              row.category as keyof typeof CATEGORY_LABELS
                            ] || 'Unknown'
                          ),
                      },
                      {
                        id: 'resolved',
                        header: t('Status'),
                        className: 'w-28',
                        cell: (row) => (
                          <Badge variant='outline'>
                            {row.resolved ? t('Resolved') : t('Unresolved')}
                          </Badge>
                        ),
                      },
                      {
                        id: 'details',
                        header: t('Details'),
                        className: 'w-24',
                        cell: (row) => (
                          <Button
                            size='sm'
                            variant='ghost'
                            onClick={() => setSelectedId(row.id)}
                          >
                            {t('Details')}
                          </Button>
                        ),
                      },
                    ]}
                  />
                </div>
                <div className='divide-y rounded-lg border md:hidden'>
                  {incidents.data.items.length ? (
                    incidents.data.items.map((row) => (
                      <button
                        key={row.id}
                        type='button'
                        className='hover:bg-muted/50 flex w-full flex-col gap-2 p-3 text-start text-sm'
                        onClick={() => setSelectedId(row.id)}
                      >
                        <span className='flex justify-between gap-2'>
                          <span className='min-w-0 truncate font-medium'>
                            {row.model_name || row.request_id}
                          </span>
                          <Badge variant='outline'>
                            {row.resolved ? t('Resolved') : t('Unresolved')}
                          </Badge>
                        </span>
                        <span className='text-muted-foreground truncate font-mono text-xs'>
                          {row.request_id}
                        </span>
                        {row.upstream_request_id && (
                          <span className='text-muted-foreground truncate font-mono text-xs'>
                            {t('Channel Request ID')}: {row.upstream_request_id}
                          </span>
                        )}
                        <span className='text-muted-foreground flex flex-wrap justify-between gap-2 text-xs'>
                          <span>
                            {row.status_code || '—'} ·{' '}
                            {t(
                              CATEGORY_LABELS[
                                row.category as keyof typeof CATEGORY_LABELS
                              ] || 'Unknown'
                            )}
                          </span>
                          <span>{formatTimestampToDate(row.created_at)}</span>
                        </span>
                      </button>
                    ))
                  ) : (
                    <EmptyState
                      title={t('No error events found.')}
                      className='min-h-28'
                    />
                  )}
                </div>
                <DataTablePagination table={table} compact />
              </>
            )}
          </section>
          <RetentionSettings />
          <RequestCapturePanel />
          <SmallRequestPanel />
          <QualityAuditPanel />
        </div>
        {selectedId !== null && (
          <IncidentDetailDialog
            key={`${actor}:${selectedId}`}
            id={selectedId}
            onClose={() => setSelectedId(null)}
          />
        )}
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
