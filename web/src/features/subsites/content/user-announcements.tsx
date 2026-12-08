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

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import { ResourceState } from '../components/resource-table'
import {
  SUBSITE_ANNOUNCEMENTS_PATH as path,
  useSubsiteAnnouncementRead,
} from '../hooks/use-subsite-announcements'
import { useSubsiteQueryScope } from '../hooks/use-subsite-resource'
import type { UserAnnouncement } from './types'

export function SubsiteAnnouncementPopups() {
  const scope = useSubsiteQueryScope()
  return <PopupQueue key={scope.join(':')} />
}

export function UserSubsiteAnnouncementDialog({
  id,
  onClose,
}: {
  id: number
  onClose: () => void
}) {
  const { t } = useTranslation()
  const scope = useSubsiteQueryScope()
  const read = useSubsiteAnnouncementRead()
  const enabled = useAuthStore(
    (state) => (state.auth.user?.subsite_id ?? 0) > 0
  )
  const query = useQuery({
    queryKey: ['user-subsite-announcements', ...scope, 'detail', id],
    queryFn: async ({ signal }) =>
      requireServerSuccess(
        (
          await api.get<{
            success: boolean
            data: UserAnnouncement
          }>(`${path}/item/${id}`, { signal })
        ).data
      ).data,
    staleTime: 0,
    enabled,
    retry: false,
    meta: { errorToast: false },
  })
  const row =
    !enabled || query.isError || query.isFetching ? undefined : query.data
  return (
    <Dialog
      open
      title={row?.title ?? t('Announcement Details')}
      onOpenChange={(open) => {
        if (!open) onClose()
      }}
      contentClassName='sm:max-w-lg'
      footer={
        row &&
        !row.read_at && (
          <Button
            disabled={read.busy}
            onClick={() =>
              void (async () => {
                if (await read.markRead(id)) onClose()
              })()
            }
          >
            {t('Mark as read')}
          </Button>
        )
      }
    >
      <ResourceState query={query}>
        {row && (
          <p className='max-h-[55vh] overflow-y-auto text-sm break-words whitespace-pre-wrap'>
            {row.content}
          </p>
        )}
      </ResourceState>
      {read.error && read.errorID === id && (
        <p role='alert' className='text-destructive mt-3 text-sm'>
          {read.error}
        </p>
      )}
    </Dialog>
  )
}

function PopupQueue() {
  const { t } = useTranslation()
  const scope = useSubsiteQueryScope()
  const enabled = useAuthStore(
    (state) => (state.auth.user?.subsite_id ?? 0) > 0
  )
  const [dismissed, setDismissed] = useState<Set<number>>(() => new Set())
  const read = useSubsiteAnnouncementRead()
  const query = useQuery({
    queryKey: ['user-subsite-announcements', ...scope, 'popups'],
    queryFn: async ({ signal }) =>
      requireServerSuccess(
        (
          await api.get<{
            success: boolean
            data: UserAnnouncement[]
          }>(`${path}/popups`, { signal })
        ).data
      ).data,
    enabled,
    retry: false,
    meta: { errorToast: false },
  })
  const row =
    !enabled || query.isError
      ? undefined
      : query.data?.find((item) => !dismissed.has(item.id))
  const dismiss = () => {
    if (row) setDismissed((current) => new Set([...current, row.id]))
  }
  if (!row) return null
  return (
    <Dialog
      open
      title={row.title}
      onOpenChange={(open) => {
        if (!open && !read.busy) dismiss()
      }}
      contentClassName='sm:max-w-lg'
      footer={
        <>
          <Button variant='outline' disabled={read.busy} onClick={dismiss}>
            {t('Later')}
          </Button>
          <Button
            disabled={read.busy}
            onClick={() =>
              void (async () => {
                if (await read.markRead(row.id)) dismiss()
              })()
            }
          >
            {t('Mark as read')}
          </Button>
        </>
      }
    >
      <p className='max-h-[55vh] overflow-y-auto text-sm break-words whitespace-pre-wrap'>
        {row.content}
      </p>
      {read.error && read.errorID === row.id && (
        <p role='alert' className='text-destructive mt-3 text-sm'>
          {read.error}
        </p>
      )}
    </Dialog>
  )
}
