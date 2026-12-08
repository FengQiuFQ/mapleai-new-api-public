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
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { StaticDataTable, StaticRowActions } from '@/components/data-table'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'

import type { SubsiteAction } from '../api'
import type { SubsiteFormAction } from '../components/action-form'
import { ResourceState } from '../components/resource-table'
import { useSubsiteResource } from '../hooks/use-subsite-resource'
import {
  AnnouncementAudienceDialog,
  AnnouncementReadStatusDialog,
} from './announcement-audience'
import type { Announcement, ContentPage } from './types'

type Actions = {
  run: (action: SubsiteAction) => Promise<boolean>
  open: (form: SubsiteFormAction) => void
  confirm: (action: SubsiteAction) => void
  busy: boolean
}
const path = '/subsite-admin/announcements'
function localTime(value?: string | null) {
  if (!value) return ''
  const date = new Date(value)
  return new Date(date.getTime() - date.getTimezoneOffset() * 60000)
    .toISOString()
    .slice(0, 16)
}

export function SubsiteAnnouncements({
  active,
  actions,
}: {
  active: boolean
  actions: Actions
}) {
  const { t } = useTranslation()
  const [page, setPage] = useState(1)
  const [search, setSearch] = useState('')
  const [status, setStatus] = useState('')
  const [selected, setSelected] = useState<Record<number, number>>({})
  const [audience, setAudience] = useState<Announcement | null>(null)
  const [readReport, setReadReport] = useState<Announcement | null>(null)
  const query = useSubsiteResource<ContentPage<Announcement>>(
    `${path}?p=${page}&page_size=20&status=${status}&search=${encodeURIComponent(search)}`
  )
  useEffect(() => {
    if (!query.data) return
    setSelected((current) => {
      const rows = query.data.items
      return Object.fromEntries(
        Object.entries(current).filter(([id, revision]) =>
          rows.some((row) => row.id === Number(id) && row.revision === revision)
        )
      )
    })
  }, [query.data])
  const disabled = !active || actions.busy
  const edit = (row?: Announcement) =>
    actions.open({
      title: row ? 'Edit announcement' : 'New announcement',
      fields: [
        { name: 'title', label: 'Title', value: row?.title, required: true },
        {
          name: 'content',
          label: 'Content',
          type: 'textarea',
          value: row?.content,
          required: true,
        },
        {
          name: 'status',
          label: 'Status',
          value: row?.status ?? 'draft',
          options: ['draft', 'active', 'archived'].map((value) => ({
            value,
            label: value,
          })),
        },
        {
          name: 'notify_mode',
          label: 'Notification mode',
          value: row?.notify_mode ?? 'silent',
          options: [
            { value: 'silent', label: 'Silent' },
            { value: 'popup', label: 'Popup' },
          ],
        },
        {
          name: 'starts_at',
          label: 'Starts at',
          type: 'datetime-local',
          value: localTime(row?.starts_at),
        },
        {
          name: 'ends_at',
          label: 'Ends at',
          type: 'datetime-local',
          value: localTime(row?.ends_at),
        },
      ],
      build: (values) => ({
        method: row ? 'put' : 'post',
        path: row ? `${path}/${row.id}` : path,
        body: {
          ...values,
          targeting: row?.targeting ?? { any_of: [] },
          revision: row?.revision ?? 0,
          starts_at: values.starts_at
            ? new Date(values.starts_at).toISOString()
            : null,
          ends_at: values.ends_at
            ? new Date(values.ends_at).toISOString()
            : null,
        },
      }),
    })
  const batch = (operation: string) =>
    actions.confirm({
      method: 'post',
      path: `${path}/batch`,
      body: {
        items: Object.entries(selected).map(([id, revision]) => ({
          id: Number(id),
          revision,
        })),
        operation,
      },
    })
  return (
    <div className='space-y-4'>
      <div className='flex flex-wrap gap-2'>
        <Input
          aria-label={t('Search announcements')}
          value={search}
          onChange={(e) => {
            setSearch(e.target.value)
            setPage(1)
            setSelected({})
          }}
          className='sm:max-w-sm'
        />
        <NativeSelect
          aria-label={t('Announcement status')}
          value={status}
          onChange={(e) => {
            setStatus(e.target.value)
            setPage(1)
            setSelected({})
          }}
        >
          <NativeSelectOption value=''>{t('All statuses')}</NativeSelectOption>
          {['draft', 'active', 'archived'].map((value) => (
            <NativeSelectOption key={value} value={value}>
              {t(value)}
            </NativeSelectOption>
          ))}
        </NativeSelect>
        <Button disabled={disabled} onClick={() => edit()}>
          {t('New announcement')}
        </Button>
      </div>
      {Object.keys(selected).length > 0 && (
        <div className='flex flex-wrap items-center gap-2'>
          <span>
            {t('{{count}} selected', { count: Object.keys(selected).length })}
          </span>
          {['active', 'draft', 'archived', 'delete'].map((operation) => (
            <Button
              key={operation}
              size='sm'
              variant='outline'
              disabled={disabled}
              onClick={() => batch(operation)}
            >
              {t(operation)}
            </Button>
          ))}
          <Button size='sm' variant='ghost' onClick={() => setSelected({})}>
            {t('Clear selection')}
          </Button>
        </div>
      )}
      <ResourceState query={query}>
        <StaticDataTable
          data={query.data?.items ?? []}
          getRowKey={(row) => row.id}
          columns={[
            {
              id: 'select',
              header: t('Select'),
              cell: (row) => (
                <Checkbox
                  aria-label={t('Select {{name}}', { name: row.title })}
                  checked={selected[row.id] === row.revision}
                  disabled={disabled}
                  onCheckedChange={(checked) =>
                    setSelected((current) => {
                      const next = { ...current }
                      if (checked) next[row.id] = row.revision
                      else delete next[row.id]
                      return next
                    })
                  }
                />
              ),
            },
            {
              id: 'title',
              header: t('Title'),
              cell: (row) => (
                <div className='max-w-md'>
                  <p className='font-medium break-words'>{row.title}</p>
                  <p className='text-muted-foreground line-clamp-2 text-xs whitespace-pre-wrap'>
                    {row.content}
                  </p>
                </div>
              ),
            },
            { id: 'status', header: t('Status'), cell: (row) => t(row.status) },
            {
              id: 'mode',
              header: t('Notification mode'),
              cell: (row) => t(row.notify_mode),
            },
            {
              id: 'actions',
              header: t('Actions'),
              cell: (row) => (
                <div className='flex flex-wrap items-center justify-end gap-1'>
                  <Button
                    variant='ghost'
                    size='sm'
                    disabled={disabled}
                    onClick={() => setAudience(row)}
                  >
                    {t('Audience')}
                  </Button>
                  <Button
                    variant='ghost'
                    size='sm'
                    onClick={() => setReadReport(row)}
                  >
                    {t('Read status')}
                  </Button>
                  <StaticRowActions
                    editLabel={t('Edit')}
                    deleteLabel={t('Delete')}
                    menuLabel={t('More actions for {{name}}', {
                      name: row.title,
                    })}
                    onEdit={() => edit(row)}
                    editDisabled={disabled}
                    deleteDisabled={disabled}
                    onDelete={() =>
                      actions.confirm({
                        method: 'delete',
                        path: `${path}/${row.id}`,
                        body: { revision: row.revision },
                      })
                    }
                  />
                </div>
              ),
            },
          ]}
          emptyContent={t('No announcements at this time')}
        />
      </ResourceState>
      <div className='flex items-center justify-end gap-2'>
        <Button
          size='sm'
          variant='outline'
          disabled={page === 1 || query.isFetching}
          onClick={() => {
            setPage(page - 1)
            setSelected({})
          }}
        >
          {t('Previous')}
        </Button>
        <span>{page}</span>
        <Button
          size='sm'
          variant='outline'
          disabled={page * 20 >= (query.data?.total ?? 0) || query.isFetching}
          onClick={() => {
            setPage(page + 1)
            setSelected({})
          }}
        >
          {t('Next')}
        </Button>
      </div>
      {audience && (
        <AnnouncementAudienceDialog
          row={audience}
          run={actions.run}
          onClose={() => setAudience(null)}
        />
      )}
      {readReport && (
        <AnnouncementReadStatusDialog
          row={readReport}
          onClose={() => setReadReport(null)}
        />
      )}
    </div>
  )
}
