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
import { FlaskConical, Plus, RefreshCw } from 'lucide-react'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import {
  StaticDataTable,
  StaticRowActions,
  type StaticDataTableColumn,
} from '@/components/data-table'
import { Dialog } from '@/components/dialog'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { getLobeIcon } from '@/lib/lobe-icon'
import { getServerErrorMessage } from '@/lib/server-error-message'

import { subsiteRead, type SubsiteGroup } from '../api'
import { useSubsiteQueryScope } from '../hooks/use-subsite-resource'
import {
  readSelfOperatedChannel,
  readSelfOperatedChannels,
  SELF_OPERATED_CHANNEL_PATH,
  type SelfOperatedChannel,
} from './api'
import { SelfOperatedChannelEditor } from './channel-editor'
import { SelfOperatedChannelTestDialog } from './channel-test-dialog'
import { SELF_OPERATED_CONNECTORS, splitChannelModels } from './lib/form'
import { useChannelWrite } from './use-channel-write'

function channelStatusLabel(status: number): string {
  if (status === 1) return 'Enabled'
  if (status === 3) return 'Automatically disabled'
  return 'Disabled'
}

export function SelfOperatedChannelsSection(props: { subsiteId: number }) {
  const scope = useSubsiteQueryScope()
  return (
    <SelfOperatedChannels
      key={`${props.subsiteId}:${scope.join(':')}`}
      subsiteId={props.subsiteId}
    />
  )
}

function SelfOperatedChannels(props: { subsiteId: number }) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const [page, setPage] = useState(1)
  const [search, setSearch] = useState('')
  const [editor, setEditor] = useState<number | 'new' | null>(null)
  const [deleting, setDeleting] = useState<SelfOperatedChannel | null>(null)
  const [testing, setTesting] = useState<SelfOperatedChannel | null>(null)
  const scope = useSubsiteQueryScope()
  const write = useChannelWrite()
  const channels = useQuery({
    queryKey: [
      'subsites',
      ...scope,
      props.subsiteId,
      'self-operated-channels',
      page,
    ],
    queryFn: ({ signal }) => readSelfOperatedChannels(page, signal),
    retry: false,
    meta: { errorToast: false },
  })
  const groups = useQuery({
    queryKey: [
      'subsites',
      ...scope,
      props.subsiteId,
      'self-operated-channel-groups',
    ],
    queryFn: ({ signal }) =>
      subsiteRead<{ revision: number; items: SubsiteGroup[] }>(
        '/subsite-admin/groups',
        signal
      ),
    retry: false,
    meta: { errorToast: false },
  })
  const detail = useQuery({
    queryKey: [
      'subsites',
      ...scope,
      props.subsiteId,
      'self-operated-channel',
      editor,
    ],
    queryFn: ({ signal }) => readSelfOperatedChannel(Number(editor), signal),
    enabled: typeof editor === 'number',
    staleTime: 0,
    retry: false,
    meta: { errorToast: false },
  })
  const total = channels.data?.total ?? 0
  const publicGroup = (row: SelfOperatedChannel) =>
    groups.data?.items.find((group) => group.route === row.group)
  const rows = (channels.data?.items ?? []).filter((row) =>
    `${row.name} ${publicGroup(row)?.display_name ?? ''} ${row.models}`
      .toLowerCase()
      .includes(search.trim().toLowerCase())
  )
  useEffect(() => {
    if (
      channels.data &&
      page > 1 &&
      channels.data.items.length === 0 &&
      total <= (page - 1) * 20
    ) {
      setPage(Math.max(1, Math.ceil(total / 20)))
    }
  }, [channels.data, page, total])
  const columns: StaticDataTableColumn<SelfOperatedChannel>[] = [
    {
      id: 'name',
      header: t('Channel'),
      cell: (row) => {
        const connector = SELF_OPERATED_CONNECTORS.find(
          (item) => item.type === row.type
        )
        return (
          <div className='flex min-w-0 items-center gap-2'>
            <span aria-hidden='true' className='shrink-0'>
              {getLobeIcon(connector?.icon ?? 'OpenAI', 20)}
            </span>
            <div className='min-w-0'>
              <div className='truncate font-medium'>{row.name}</div>
              <div className='text-muted-foreground text-xs'>
                {connector?.name ?? t('Other')} ·{' '}
                {row.key_configured ? t('Key configured') : t('Key missing')}
              </div>
              <div className='text-muted-foreground truncate text-xs sm:hidden'>
                {publicGroup(row)?.display_name ?? t('Group unavailable')}
              </div>
            </div>
          </div>
        )
      },
    },
    {
      id: 'group',
      header: t('Public group'),
      className: 'hidden sm:table-cell',
      cell: (row) => {
        const group = publicGroup(row)
        return (
          <div>
            <div className='max-w-48 truncate'>
              {group?.display_name ?? t('Group unavailable')}
            </div>
            {group && (
              <span className='text-muted-foreground text-xs'>
                {group.enabled ? t('Published') : t('Draft')}
              </span>
            )}
          </div>
        )
      },
    },
    {
      id: 'models',
      header: t('Models'),
      className: 'hidden md:table-cell',
      cell: (row) => (
        <span className='tabular-nums'>
          {formatNumber(splitChannelModels(row.models).length, locale)}
        </span>
      ),
    },
    {
      id: 'status',
      header: t('Status'),
      cell: (row) => (
        <Badge variant='outline'>{t(channelStatusLabel(row.status))}</Badge>
      ),
    },
    {
      id: 'actions',
      header: t('Actions'),
      cell: (row) => (
        <div className='flex items-center justify-end gap-1'>
          <Button
            size='icon-sm'
            variant='ghost'
            aria-label={t('Test {{name}}', { name: row.name })}
            disabled={write.busy}
            onClick={() => setTesting(row)}
          >
            <FlaskConical className='size-4' />
          </Button>
          <StaticRowActions
            editLabel={t('Edit {{name}}', { name: row.name })}
            deleteLabel={t('Delete')}
            menuLabel={t('More actions for {{name}}', { name: row.name })}
            onEdit={() => setEditor(row.id)}
            onDelete={() => setDeleting(row)}
            editDisabled={write.busy}
            deleteDisabled={write.busy}
          />
        </div>
      ),
    },
  ]

  const renderChannels = () => {
    if (channels.isPending) return <LoadingState />
    if (channels.isError) {
      return (
        <ErrorState
          description={getServerErrorMessage(channels.error)}
          onRetry={() => void channels.refetch()}
        />
      )
    }
    if (rows.length === 0) {
      return (
        <EmptyState
          title={t(
            search
              ? 'No matching channels on this page'
              : 'No self-operated channels'
          )}
          description={t(
            'Add a channel, select its models, then enable the public group.'
          )}
        />
      )
    }
    return (
      <StaticDataTable
        columns={columns}
        data={rows}
        getRowKey={(row) => row.id}
      />
    )
  }

  return (
    <div className='space-y-4'>
      <div className='flex flex-wrap items-center gap-2'>
        <Input
          aria-label={t('Search channels on this page')}
          placeholder={t('Search channels on this page')}
          value={search}
          onChange={(event) => setSearch(event.target.value)}
          className='min-w-40 flex-1 sm:max-w-sm'
        />
        <Button
          variant='outline'
          size='icon'
          aria-label={t('Refresh channels')}
          disabled={channels.isFetching}
          onClick={() => {
            void channels.refetch()
            void groups.refetch()
          }}
        >
          <RefreshCw className='size-4' />
        </Button>
        <Button disabled={write.busy} onClick={() => setEditor('new')}>
          <Plus className='size-4' />
          {t('Add channel')}
        </Button>
      </div>
      <p className='text-muted-foreground text-sm'>
        {t(
          'Each channel has its own API key and public group. Manage visibility and pricing in group settings.'
        )}
      </p>
      {groups.isError && (
        <div role='alert' className='flex flex-wrap items-center gap-2 text-sm'>
          <span>{t('Public group details could not be loaded.')}</span>
          <Button
            size='sm'
            variant='outline'
            onClick={() => void groups.refetch()}
          >
            {t('Retry')}
          </Button>
        </div>
      )}
      {renderChannels()}
      {total > 0 && (
        <div className='flex flex-wrap items-center justify-between gap-2'>
          <span className='text-muted-foreground text-sm tabular-nums'>
            {t('Page {{page}} of {{pages}} · {{total}} channels', {
              page: formatNumber(page, locale),
              pages: formatNumber(Math.max(1, Math.ceil(total / 20)), locale),
              total: formatNumber(total, locale),
            })}
          </span>
          <div className='flex gap-2'>
            <Button
              variant='outline'
              size='sm'
              disabled={page <= 1 || channels.isFetching}
              onClick={() => {
                setSearch('')
                setPage(page - 1)
              }}
            >
              {t('Previous')}
            </Button>
            <Button
              variant='outline'
              size='sm'
              disabled={page * 20 >= total || channels.isFetching}
              onClick={() => {
                setSearch('')
                setPage(page + 1)
              }}
            >
              {t('Next')}
            </Button>
          </div>
        </div>
      )}
      {editor === 'new' && (
        <SelfOperatedChannelEditor
          subsiteId={props.subsiteId}
          onClose={() => setEditor(null)}
        />
      )}
      {typeof editor === 'number' &&
        (detail.data && !detail.isFetching && !detail.isError ? (
          <SelfOperatedChannelEditor
            key={editor}
            subsiteId={props.subsiteId}
            row={detail.data}
            publicName={publicGroup(detail.data)?.display_name}
            onClose={() => setEditor(null)}
          />
        ) : (
          <Dialog
            open
            title={t('Edit self-operated channel')}
            onOpenChange={(open) => {
              if (!open) setEditor(null)
            }}
          >
            {detail.isError ? (
              <ErrorState
                description={getServerErrorMessage(detail.error)}
                onRetry={() => void detail.refetch()}
              />
            ) : (
              <LoadingState />
            )}
          </Dialog>
        ))}
      {testing && (
        <SelfOperatedChannelTestDialog
          row={testing}
          onClose={() => setTesting(null)}
        />
      )}
      <ConfirmDialog
        open={deleting !== null}
        onOpenChange={(open) => {
          if (!open && !write.busy) setDeleting(null)
        }}
        title={t('Delete channel')}
        desc={t(
          'Delete {{name}} and its public group? Existing requests may be interrupted.',
          { name: deleting?.name ?? '' }
        )}
        confirmText={t('Delete')}
        destructive
        isLoading={write.busy}
        handleConfirm={() => {
          if (!deleting) return
          void write
            .run({
              method: 'delete',
              path: `${SELF_OPERATED_CHANNEL_PATH}/${deleting.id}`,
              body: {},
              authorization: {
                subsite_id: props.subsiteId,
                action: 'channel_delete',
                target_id: deleting.id,
                revision: 0,
              },
            })
            .then((done) => {
              if (done) setDeleting(null)
            })
        }}
      >
        {write.error && (
          <p role='alert' className='text-destructive text-sm'>
            {write.error}
          </p>
        )}
      </ConfirmDialog>
      {write.dialogs}
    </div>
  )
}
