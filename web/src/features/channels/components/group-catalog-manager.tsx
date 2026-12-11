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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Layers, RefreshCw } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { GroupBadge, GroupMultiplierBadge } from '@/components/group-badge'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import {
  ADMIN_PERMISSION_ACTIONS,
  ADMIN_PERMISSION_RESOURCES,
  hasPermission,
} from '@/lib/admin-permissions'
import { api } from '@/lib/api'
import { getFreeFastWindow } from '@/lib/free-fast'
import {
  KEY_PROVIDERS,
  GROUP_PLATFORM_INFO,
  getGroupPlatform,
  getKeyProvider,
  type KeyProvider,
} from '@/lib/group-provider'
import { handleServerError } from '@/lib/handle-server-error'
import { getLobeIcon } from '@/lib/lobe-icon'
import { ROLE } from '@/lib/roles'
import { requireServerSuccess } from '@/lib/server-error-message'
import { cn } from '@/lib/utils'
import { useAuthStore } from '@/stores/auth-store'

import type {
  ChannelGroupCatalog,
  ChannelGroupDisplay,
} from '../lib/channel-groups'
import { ChannelCategoryPicker } from './channel-category-picker'
import { GroupCatalogEditor } from './group-catalog-editor'

type CatalogResponse = {
  success: boolean
  message?: string
  data: ChannelGroupCatalog
}

export function GroupCatalogManager(
  props: { initialGroup?: string; groupLabel?: string; compact?: boolean } = {}
) {
  const { t } = useTranslation()
  const user = useAuthStore((state) => state.auth.user)
  const canRead = hasPermission(
    user,
    ADMIN_PERMISSION_RESOURCES.CHANNEL,
    ADMIN_PERMISSION_ACTIONS.READ
  )
  const canWrite = hasPermission(
    user,
    ADMIN_PERMISSION_RESOURCES.CHANNEL,
    ADMIN_PERMISSION_ACTIONS.WRITE
  )
  const [open, setOpen] = useState(false)
  const [draft, setDraft] = useState<ChannelGroupCatalog | null>(null)
  const [search, setSearch] = useState('')
  const [selectedProvider, setSelectedProvider] = useState<KeyProvider | null>(
    null
  )
  const [editing, setEditing] = useState<string | null>(null)
  const client = useQueryClient()
  const query = useQuery({
    queryKey: ['group-catalog'],
    enabled: open && canRead,
    retry: false,
    queryFn: async () =>
      requireServerSuccess(
        (await api.get<CatalogResponse>('/api/channel/group-catalog')).data
      ),
  })
  const save = useMutation({
    mutationFn: async (document: ChannelGroupCatalog) =>
      requireServerSuccess(
        (await api.put<CatalogResponse>('/api/channel/group-catalog', document))
          .data
      ),
    onSuccess: (result) => {
      client.setQueryData(['group-catalog'], {
        ...result,
        data: {
          ...result.data,
          channels: result.data.channels ?? query.data?.data.channels,
        },
      })
      setDraft(null)
      void client.invalidateQueries({ queryKey: ['user-groups'] })
      void client.invalidateQueries({ queryKey: ['pricing-group-info'] })
      void client.invalidateQueries({ queryKey: ['service-status'] })
      void client.invalidateQueries({ queryKey: ['pricing'] })
      void client.invalidateQueries({ queryKey: ['system-options'] })
      toast.success(t('Group display settings saved'))
    },
    onError: (error) =>
      handleServerError(error, t('Could not save group display settings')),
  })
  const document = draft ?? query.data?.data
  const update = (value: string, patch: Partial<ChannelGroupDisplay>) => {
    if (!document || !canWrite || save.isPending) return
    setDraft({
      ...document,
      groups: document.groups.map((row) =>
        row.value === value ? { ...row, ...patch } : row
      ),
    })
    if (patch.platform) setSelectedProvider(getKeyProvider(patch.platform))
  }
  const valid = document?.groups.every(
    (row) =>
      row.label.trim().length > 0 &&
      [...row.label.trim()].length <= 80 &&
      Number.isInteger(row.order) &&
      row.order >= 0 &&
      row.order <= 100000 &&
      (row.ratio === undefined ||
        (Number.isFinite(row.ratio) && row.ratio >= 0)) &&
      (!row.free_fast_enabled || getFreeFastWindow(row, Date.now()) !== null) &&
      (!row.cyber_policy ||
        (Number.isInteger(row.cyber_policy.ban_threshold) &&
          row.cyber_policy.ban_threshold >= 1 &&
          row.cyber_policy.ban_threshold <= 10000 &&
          Number.isInteger(row.cyber_policy.window_minutes) &&
          row.cyber_policy.window_minutes >= 1 &&
          row.cyber_policy.window_minutes <= 43200 &&
          Number.isInteger(row.cyber_policy.notify_every) &&
          row.cyber_policy.notify_every >= 0 &&
          row.cyber_policy.notify_every <= 10000))
  )
  const term = search.trim().toLowerCase()
  const matches = (document?.groups ?? []).filter((row) =>
    [
      row.value,
      row.label,
      row.description ?? row.default_description ?? '',
      t(GROUP_PLATFORM_INFO[getGroupPlatform(row.platform)].label),
    ].some((value) => value.toLowerCase().includes(term))
  )
  const provider =
    selectedProvider ??
    KEY_PROVIDERS.find((item) =>
      matches.some((row) => getKeyProvider(row.platform) === item)
    ) ??
    'anthropic'
  const rows = matches
    .filter((row) => getKeyProvider(row.platform) === provider)
    .sort((a, b) => a.order - b.order || a.value.localeCompare(b.value))
  const editedRow = document?.groups.find((row) => row.value === editing)
  if (!canRead) {
    return props.compact ? (
      <GroupBadge
        group={props.initialGroup}
        label={props.groupLabel}
        size='sm'
      />
    ) : null
  }
  const editLabel = props.initialGroup
    ? t('Edit public group {{name}}', {
        name: props.groupLabel ?? props.initialGroup,
      })
    : t('Group display')
  return (
    <>
      <Button
        type='button'
        variant={props.compact ? 'ghost' : 'outline'}
        size='sm'
        className={cn(
          'max-w-full min-w-0',
          props.compact && 'h-auto p-0 font-normal'
        )}
        aria-label={editLabel}
        onClick={() => {
          setEditing(props.initialGroup ?? null)
          setOpen(true)
        }}
      >
        {props.compact ? (
          <GroupBadge
            group={props.initialGroup}
            label={props.groupLabel}
            size='sm'
          />
        ) : (
          <>
            <Layers aria-hidden='true' />
            <span className='truncate'>{editLabel}</span>
          </>
        )}
      </Button>
      <Dialog
        open={open}
        onOpenChange={(nextOpen) => {
          if (!save.isPending) {
            setOpen(nextOpen)
            if (!nextOpen) {
              setDraft(null)
              setSearch('')
              setSelectedProvider(null)
              setEditing(null)
            }
          }
        }}
        title={t('Group display')}
        description={t(
          'Manage provider categories, public names, descriptions, visibility and group ratios.'
        )}
        contentClassName='sm:max-w-4xl'
        contentHeight='min(70vh, 720px)'
        footer={
          <>
            <Button
              type='button'
              variant='outline'
              disabled={query.isFetching || save.isPending}
              onClick={async () => {
                const result = await query.refetch()
                if (result.isSuccess) setDraft(null)
              }}
            >
              <RefreshCw aria-hidden='true' />
              {t('Reload')}
            </Button>
            <Button
              type='button'
              disabled={!canWrite || !draft || !valid || save.isPending}
              onClick={() => {
                if (document) {
                  save.mutate({
                    revision: document.revision,
                    groups: document.groups,
                  })
                }
              }}
            >
              {save.isPending ? t('Saving...') : t('Save changes')}
            </Button>
          </>
        }
      >
        {!document && query.isError && (
          <ErrorState
            title={t('Could not load group display settings')}
            onRetry={() => void query.refetch()}
          />
        )}
        {!document && !query.isError && <LoadingState />}
        {document && editedRow && (
          <GroupCatalogEditor
            channels={document.channels}
            row={editedRow}
            disabled={!canWrite || save.isPending}
            canEditRatio={canWrite && user?.role === ROLE.SUPER_ADMIN}
            onBack={() => setEditing(null)}
            onChange={(patch) => update(editedRow.value, patch)}
          />
        )}
        {document && !editedRow && (
          <div className='space-y-4'>
            <ChannelCategoryPicker
              value={provider}
              counts={Object.fromEntries(
                KEY_PROVIDERS.map((item) => [
                  item,
                  matches.filter((row) => getKeyProvider(row.platform) === item)
                    .length,
                ])
              )}
              onChange={setSelectedProvider}
            />
            <Input
              aria-label={t('Search groups')}
              placeholder={t('Search groups')}
              value={search}
              onChange={(event) => setSearch(event.target.value)}
            />
            <p className='text-muted-foreground text-xs'>
              {t(
                'Choose a channel to edit its category, public name and description.'
              )}
            </p>
            {rows.length === 0 && <EmptyState title={t('No group found.')} />}
            <div className='grid min-w-0 grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3'>
              {rows.map((row) => {
                const info = GROUP_PLATFORM_INFO[getGroupPlatform(row.platform)]
                const description =
                  row.description ?? row.default_description ?? ''
                return (
                  <Button
                    key={row.value}
                    type='button'
                    variant='outline'
                    aria-label={t('Edit group {{name}}', { name: row.label })}
                    onClick={() => setEditing(row.value)}
                    className='maple-press h-auto min-h-40 min-w-0 flex-col items-stretch justify-start gap-3 rounded-xl p-4 text-left whitespace-normal'
                  >
                    <span className='flex min-w-0 items-center gap-2'>
                      <span
                        aria-hidden='true'
                        className='bg-muted/60 flex size-8 shrink-0 items-center justify-center rounded-lg'
                      >
                        {getLobeIcon(info.icon, 20)}
                      </span>
                      <span className='min-w-0 truncate font-semibold'>
                        {row.label}
                      </span>
                      {row.ratio !== undefined && (
                        <GroupMultiplierBadge
                          ratio={row.ratio}
                          className='ml-auto shrink-0'
                        />
                      )}
                    </span>
                    {description && (
                      <span className='text-muted-foreground line-clamp-4 text-xs leading-relaxed font-normal break-words whitespace-pre-line'>
                        {description}
                      </span>
                    )}
                    {(row.hidden || !row.selectable) && (
                      <span className='text-muted-foreground mt-auto text-xs font-normal'>
                        {[
                          row.hidden && t('Hidden'),
                          !row.selectable && t('Not user selectable'),
                        ]
                          .filter(Boolean)
                          .join(' · ')}
                      </span>
                    )}
                  </Button>
                )
              })}
            </div>
          </div>
        )}
      </Dialog>
    </>
  )
}
