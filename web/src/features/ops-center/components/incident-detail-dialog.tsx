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
import { Link } from '@tanstack/react-router'
import { useCallback, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { useOperationLifetime } from '@/features/subsites/hooks/use-operation-lifetime'
import { formatTimestampToDate } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { useAuthStore } from '@/stores/auth-store'

import { getOpsIncident, setOpsIncidentResolution } from '../api'

export function IncidentDetailDialog({
  id,
  onClose,
}: {
  id: number
  onClose: () => void
}) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const actor = useAuthStore(
    (state) => `${state.auth.user?.id}:${state.auth.session?.sid}`
  )
  const [busy, setBusy] = useState(false)
  const request = useRef<AbortController | null>(null)
  const cancel = useCallback(() => request.current?.abort(), [])
  const lifetime = useOperationLifetime(cancel, onClose)
  const detail = useQuery({
    queryKey: ['ops-center', actor, 'incident', id],
    queryFn: ({ signal }) => getOpsIncident(id, signal),
    retry: false,
  })
  const resolve = async () => {
    if (busy || !detail.data) return
    const current = lifetime.capture()
    const controller = new AbortController()
    request.current = controller
    setBusy(true)
    try {
      await setOpsIncidentResolution(detail.data.incident, controller.signal)
    } catch (error) {
      if (current() && !controller.signal.aborted) handleServerError(error)
    } finally {
      // A lost response can follow a committed action. Read the revision before
      // allowing another action, without replaying the uncertain mutation.
      if (current()) {
        await client.invalidateQueries({ queryKey: ['ops-center', actor] })
        if (current()) setBusy(false)
      }
      if (request.current === controller) request.current = null
    }
  }
  const incident = detail.data?.incident
  const actionLabel = incident?.resolved
    ? t('Reopen event')
    : t('Mark as resolved')
  const timestamp = (value: number) => formatTimestampToDate(value)
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !busy) onClose()
      }}
      title={t('Error event details')}
      footer={
        incident && (
          <Button
            onClick={() => void resolve()}
            disabled={busy || detail.isFetching || detail.isError}
          >
            {busy ? t('Saving...') : actionLabel}
          </Button>
        )
      }
    >
      {detail.isPending && <LoadingState />}
      {detail.isError && (
        <ErrorState
          className='min-h-28'
          description={detail.error.message}
          onRetry={() => void detail.refetch()}
        />
      )}
      {incident && (
        <div className='space-y-5'>
          <dl className='grid grid-cols-1 gap-3 text-sm sm:grid-cols-2'>
            {[
              [t('Request ID'), incident.request_id],
              [t('Channel Request ID'), incident.upstream_request_id || '—'],
              [t('Model'), incident.model_name || '—'],
              [t('Group'), incident.use_group || '—'],
              [t('Channel ID'), incident.channel_id || '—'],
              [t('User ID'), incident.user_id || '—'],
              [t('Status Code'), incident.status_code || '—'],
              [t('Error Code'), incident.error_code || '—'],
              [t('Time'), timestamp(incident.created_at)],
            ].map(([label, value]) => (
              <div key={label} className='min-w-0'>
                <dt className='text-muted-foreground text-xs'>{label}</dt>
                <dd className='mt-1 break-all'>{value}</dd>
              </div>
            ))}
            <div>
              <dt className='text-muted-foreground text-xs'>{t('Status')}</dt>
              <dd className='mt-1'>
                <Badge variant='outline'>
                  {incident.resolved ? t('Resolved') : t('Unresolved')}
                </Badge>
              </dd>
            </div>
          </dl>
          <Link
            to='/usage-logs/$section'
            params={{ section: 'common' }}
            search={{
              requestId: incident.request_id,
              startTime: incident.created_at - 3600,
              endTime: incident.created_at + 3600,
            }}
            className='text-primary text-sm underline underline-offset-4'
          >
            {t('Open request logs')}
          </Link>
          <div className='space-y-2'>
            <h3 className='text-sm font-semibold'>{t('Resolution history')}</h3>
            {detail.data?.actions.length ? (
              <ol className='divide-y rounded-md border'>
                {detail.data.actions.map((action) => (
                  <li
                    key={action.id}
                    className='flex flex-wrap items-center justify-between gap-2 p-3 text-xs'
                  >
                    <span>
                      {action.resolved ? t('Resolved') : t('Reopened')} ·{' '}
                      {t('User ID')} {action.actor_id}
                    </span>
                    <time className='text-muted-foreground'>
                      {timestamp(action.created_at)}
                    </time>
                  </li>
                ))}
              </ol>
            ) : (
              <EmptyState
                title={t('No resolution history.')}
                className='min-h-24'
                bordered
              />
            )}
          </div>
        </div>
      )}
    </Dialog>
  )
}
