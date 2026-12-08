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
import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { StaticDataTable } from '@/components/data-table'
import { Dialog } from '@/components/dialog'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Textarea } from '@/components/ui/textarea'
import { api } from '@/lib/api'
import {
  getServerErrorMessage,
  requireServerSuccess,
} from '@/lib/server-error-message'

import type { SubsiteAction } from '../api'
import { ResourceState } from '../components/resource-table'
import { useOperationLifetime } from '../hooks/use-operation-lifetime'
import { useSubsiteResource } from '../hooks/use-subsite-resource'
import type { Attachment, ContentPage, Ticket, TicketDetail } from './types'

type Actions = {
  run: (action: SubsiteAction) => Promise<boolean>
  busy: boolean
}
const statuses = ['open', 'in_progress', 'waiting_user', 'resolved', 'closed']
export function SubsiteTickets({
  siteId,
  active,
  actions,
  admin = false,
}: {
  siteId: number
  active: boolean
  actions: Actions
  admin?: boolean
}) {
  const { t } = useTranslation()
  const path = admin
    ? `/admin/subsites/${siteId}/tickets`
    : '/subsite-admin/tickets'
  const [page, setPage] = useState(1)
  const [status, setStatus] = useState('')
  const [selected, setSelected] = useState<Record<number, number>>({})
  const [opened, setOpened] = useState<number | null>(null)
  const [creating, setCreating] = useState(false)
  const query = useSubsiteResource<ContentPage<Ticket>>(
    `${path}?p=${page}&page_size=20&status=${status}`
  )
  const disabled = (!active && !admin) || actions.busy
  const batch = async (next: string) => {
    if (
      await actions.run({
        method: 'post',
        path: `${path}/batch-status`,
        body: {
          items: Object.entries(selected).map(([id, revision]) => ({
            id: Number(id),
            revision,
          })),
          status: next,
        },
      })
    ) {
      setSelected({})
    }
  }
  return (
    <div className='space-y-4'>
      <div className='flex flex-wrap gap-2'>
        <NativeSelect
          aria-label={t('Ticket status')}
          value={status}
          onChange={(e) => {
            setStatus(e.target.value)
            setPage(1)
            setSelected({})
          }}
        >
          <NativeSelectOption value=''>{t('All statuses')}</NativeSelectOption>
          {statuses.map((value) => (
            <NativeSelectOption key={value} value={value}>
              {t(value)}
            </NativeSelectOption>
          ))}
        </NativeSelect>
        {!admin && (
          <Button disabled={disabled} onClick={() => setCreating(true)}>
            {t('New support ticket')}
          </Button>
        )}
      </div>
      {!admin && (
        <p className='text-muted-foreground text-sm'>
          {t(
            'Contact the platform team here. One new ticket per day; existing tickets can receive replies.'
          )}
        </p>
      )}
      {Object.keys(selected).length > 0 && (
        <div className='flex flex-wrap gap-2'>
          {['resolved', 'closed', 'open'].map((next) => (
            <Button
              key={next}
              size='sm'
              variant='outline'
              disabled={disabled}
              onClick={() => void batch(next)}
            >
              {t(next)}
            </Button>
          ))}
          <Button variant='ghost' size='sm' onClick={() => setSelected({})}>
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
                  disabled={disabled}
                  aria-label={t('Select {{name}}', { name: row.subject })}
                  checked={selected[row.id] === row.revision}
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
              id: 'subject',
              header: t('Subject'),
              cell: (row) => (
                <Button
                  variant='link'
                  className='max-w-md text-left break-words whitespace-normal'
                  onClick={() => setOpened(row.id)}
                >
                  {row.subject}
                </Button>
              ),
            },
            {
              id: 'priority',
              header: t('Priority'),
              cell: (row) => t(row.priority),
            },
            { id: 'status', header: t('Status'), cell: (row) => t(row.status) },
            {
              id: 'time',
              header: t('Last reply'),
              cell: (row) => new Date(row.last_message_at).toLocaleString(),
            },
          ]}
          emptyContent={t('No support tickets')}
        />
      </ResourceState>
      <div className='flex justify-end gap-2'>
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
      {creating && (
        <TicketComposer
          path={path}
          actions={actions}
          onClose={() => setCreating(false)}
        />
      )}
      {opened !== null && (
        <TicketConversation
          key={opened}
          path={path}
          ticketId={opened}
          actions={actions}
          disabled={disabled}
          onClose={() => setOpened(null)}
        />
      )}
    </div>
  )
}

function TicketConversation({
  path,
  ticketId,
  actions,
  disabled,
  onClose,
}: {
  path: string
  ticketId: number
  actions: Actions
  disabled: boolean
  onClose: () => void
}) {
  const { t } = useTranslation()
  const query = useSubsiteResource<TicketDetail>(`${path}/${ticketId}`)
  const [reply, setReply] = useState(false)
  const [before, setBefore] = useState<number | null>(null)
  const [older, setOlder] = useState<TicketDetail['messages']>([])
  const [loading, setLoading] = useState(false)
  const [preview, setPreview] = useState<string | null>(null)
  const [error, setError] = useState('')
  const request = useRef<AbortController | null>(null)
  const cancel = useCallback(() => request.current?.abort(), [])
  const lifetime = useOperationLifetime(cancel, onClose)
  useEffect(
    () => () => {
      if (preview) URL.revokeObjectURL(preview)
    },
    [preview]
  )
  const row = query.data?.ticket
  const openAttachment = async (id: number) => {
    if (request.current) return
    const current = lifetime.capture()
    const controller = new AbortController()
    request.current = controller
    setError('')
    setLoading(true)
    try {
      const response = await api.get<Blob>(
        `/api${path}/${ticketId}/attachments/${id}`,
        { responseType: 'blob', signal: controller.signal }
      )
      if (!current()) return
      if (
        !['image/png', 'image/jpeg', 'image/webp', 'image/gif'].includes(
          response.data.type
        ) ||
        response.data.size > 5 * 1024 * 1024
      ) {
        throw new Error(t('Invalid image attachment'))
      }
      setPreview(URL.createObjectURL(response.data))
    } catch (failure) {
      if (current()) setError(getServerErrorMessage(failure))
    } finally {
      request.current = null
      if (lifetime.mounted.current) setLoading(false)
    }
  }
  const earlier = async () => {
    if (request.current || !query.data) return
    const messages = [...older, ...query.data.messages]
    const first = Math.min(...messages.map((message) => message.id))
    const current = lifetime.capture()
    const controller = new AbortController()
    request.current = controller
    setLoading(true)
    try {
      const response = await api.get<{ success: boolean; data: TicketDetail }>(
        `/api${path}/${ticketId}`,
        { params: { before: first }, signal: controller.signal }
      )
      if (!current()) return
      const data = requireServerSuccess(response.data).data
      setOlder((currentRows) => [...data.messages, ...currentRows])
      setBefore(data.has_more ? first : 0)
    } catch (failure) {
      if (current()) setError(getServerErrorMessage(failure))
    } finally {
      request.current = null
      if (lifetime.mounted.current) setLoading(false)
    }
  }
  return (
    <>
      <Dialog
        open
        title={row?.subject ?? t('Support ticket')}
        onOpenChange={(open) => {
          if (!open) onClose()
        }}
        contentClassName='sm:max-w-2xl'
      >
        <ResourceState query={query}>
          {row && (
            <div className='space-y-4'>
              <div className='flex flex-wrap items-center gap-2'>
                <span>
                  {t('Status')}: {t(row.status)}
                </span>
                <NativeSelect
                  aria-label={t('Update ticket status')}
                  value={row.status}
                  disabled={disabled || query.isFetching}
                  onChange={(event) =>
                    void actions.run({
                      method: 'put',
                      path: `${path}/${ticketId}/status`,
                      body: {
                        revision: row.revision,
                        status: event.target.value,
                      },
                    })
                  }
                >
                  {statuses.map((value) => (
                    <NativeSelectOption key={value} value={value}>
                      {t(value)}
                    </NativeSelectOption>
                  ))}
                </NativeSelect>
              </div>
              {before !== 0 && query.data?.has_more && (
                <Button
                  variant='outline'
                  size='sm'
                  disabled={loading}
                  onClick={() => void earlier()}
                >
                  {t('Load earlier replies')}
                </Button>
              )}
              <div className='max-h-[50vh] space-y-3 overflow-y-auto'>
                {[...older, ...(query.data?.messages ?? [])]
                  .sort((a, b) => a.id - b.id)
                  .map((message) => (
                    <article key={message.id} className='rounded-lg border p-3'>
                      <p className='text-muted-foreground mb-2 text-xs'>
                        {t(
                          message.author_role === 'platform'
                            ? 'Platform team'
                            : 'Subsite owner'
                        )}{' '}
                        · {new Date(message.created_at).toLocaleString()}
                      </p>
                      <p className='text-sm break-words whitespace-pre-wrap'>
                        {message.content}
                      </p>
                      <div className='mt-2 flex flex-wrap gap-2'>
                        {message.attachments?.map((attachment) => (
                          <Button
                            key={attachment.id}
                            variant='outline'
                            size='sm'
                            disabled={loading}
                            onClick={() => void openAttachment(attachment.id)}
                          >
                            {attachment.file_name}
                          </Button>
                        ))}
                      </div>
                    </article>
                  ))}
              </div>
              {error && (
                <p role='alert' className='text-destructive text-sm'>
                  {error}
                </p>
              )}
              {row.status !== 'closed' && (
                <Button
                  disabled={disabled || query.isFetching}
                  onClick={() => setReply(true)}
                >
                  {t('Reply')}
                </Button>
              )}
            </div>
          )}
        </ResourceState>
      </Dialog>
      {preview && (
        <Dialog
          open
          title={t('Attachment')}
          onOpenChange={(open) => {
            if (!open) setPreview(null)
          }}
        >
          <img
            src={preview}
            alt={t('Support ticket attachment')}
            className='max-h-[70vh] w-full object-contain'
          />
        </Dialog>
      )}
      {reply && row && (
        <TicketComposer
          path={path}
          ticket={row}
          actions={actions}
          onClose={() => {
            setReply(false)
          }}
        />
      )}
    </>
  )
}

function TicketComposer({
  path,
  ticket,
  actions,
  onClose,
}: {
  path: string
  ticket?: Ticket
  actions: Actions
  onClose: () => void
}) {
  const { t } = useTranslation()
  const [subject, setSubject] = useState('')
  const [content, setContent] = useState('')
  const [priority, setPriority] = useState('normal')
  const [attachments, setAttachments] = useState<Attachment[]>([])
  const [uploading, setUploading] = useState(false)
  const [error, setError] = useState('')
  const request = useRef<AbortController | null>(null)
  const cancel = useCallback(() => request.current?.abort(), [])
  const lifetime = useOperationLifetime(cancel, onClose)
  const upload = async (file?: File) => {
    if (!file || request.current) return
    if (
      attachments.length >= 4 ||
      file.size > 5 * 1024 * 1024 ||
      !['image/png', 'image/jpeg', 'image/webp', 'image/gif'].includes(
        file.type
      )
    ) {
      setError(
        t(
          'Choose up to four PNG, JPEG, WebP or GIF images, each no larger than 5 MB.'
        )
      )
      return
    }
    const controller = new AbortController()
    request.current = controller
    const current = lifetime.capture()
    setUploading(true)
    setError('')
    const data = new FormData()
    data.set('file', file)
    try {
      const response = await api.post<{ success: boolean; data: Attachment }>(
        `/api${path}/attachments`,
        data,
        { signal: controller.signal }
      )
      const attachment = requireServerSuccess(response.data).data
      if (current()) setAttachments((rows) => [...rows, attachment])
    } catch (failure) {
      if (current()) setError(getServerErrorMessage(failure))
    } finally {
      request.current = null
      if (lifetime.mounted.current) setUploading(false)
    }
  }
  const remove = async (attachment: Attachment) => {
    if (request.current) return
    const current = lifetime.capture()
    const controller = new AbortController()
    request.current = controller
    setUploading(true)
    try {
      const response = await api.delete<{ success: boolean }>(
        `/api${path}/attachments/${attachment.id}`,
        { signal: controller.signal }
      )
      requireServerSuccess(response.data)
      if (current()) {
        setAttachments((rows) => rows.filter((row) => row.id !== attachment.id))
      }
    } catch (failure) {
      if (current()) setError(getServerErrorMessage(failure))
    } finally {
      request.current = null
      if (lifetime.mounted.current) setUploading(false)
    }
  }
  const submit = async () => {
    if (
      uploading ||
      actions.busy ||
      (!content.trim() && !attachments.length) ||
      (!ticket && !subject.trim())
    ) {
      return
    }
    const current = lifetime.capture()
    if (
      (await actions.run({
        method: 'post',
        path: ticket ? `${path}/${ticket.id}/replies` : path,
        body: {
          ...(ticket ? { revision: ticket.revision } : { subject, priority }),
          content,
          attachment_ids: attachments.map((row) => row.id),
        },
      })) &&
      current()
    ) {
      onClose()
    }
  }
  return (
    <Dialog
      open
      title={t(ticket ? 'Reply to ticket' : 'New support ticket')}
      onOpenChange={(open) => {
        if (!open && !actions.busy && !uploading) onClose()
      }}
      footer={
        <>
          <Button
            variant='outline'
            disabled={actions.busy || uploading}
            onClick={onClose}
          >
            {t('Cancel')}
          </Button>
          <Button
            disabled={
              actions.busy ||
              uploading ||
              (!content.trim() && !attachments.length) ||
              (!ticket && !subject.trim())
            }
            onClick={() => void submit()}
          >
            {t('Send')}
          </Button>
        </>
      }
    >
      <div className='space-y-4'>
        {!ticket && (
          <>
            <div className='space-y-2'>
              <Label htmlFor='ticket-subject'>{t('Subject')}</Label>
              <Input
                id='ticket-subject'
                value={subject}
                maxLength={200}
                onChange={(event) => setSubject(event.target.value)}
                disabled={actions.busy}
              />
            </div>
            <div className='space-y-2'>
              <Label htmlFor='ticket-priority'>{t('Priority')}</Label>
              <NativeSelect
                id='ticket-priority'
                value={priority}
                onChange={(event) => setPriority(event.target.value)}
                disabled={actions.busy}
              >
                {['normal', 'high', 'urgent'].map((value) => (
                  <NativeSelectOption key={value} value={value}>
                    {t(value)}
                  </NativeSelectOption>
                ))}
              </NativeSelect>
            </div>
          </>
        )}
        <div className='space-y-2'>
          <Label htmlFor='ticket-content'>{t('Message')}</Label>
          <Textarea
            id='ticket-content'
            value={content}
            maxLength={4000}
            onChange={(event) => setContent(event.target.value)}
            disabled={actions.busy}
          />
        </div>
        <div className='space-y-2'>
          <Label htmlFor='ticket-attachment'>{t('Attach image')}</Label>
          <Input
            id='ticket-attachment'
            type='file'
            accept='image/png,image/jpeg,image/webp,image/gif'
            disabled={actions.busy || uploading || attachments.length >= 4}
            onChange={(event) => {
              void upload(event.target.files?.[0])
              event.target.value = ''
            }}
          />
          <p className='text-muted-foreground text-xs'>
            {t(
              'Up to four images, 5 MB each. Unsubmitted attachments expire automatically.'
            )}
          </p>
        </div>
        {attachments.map((attachment) => (
          <div
            key={attachment.id}
            className='flex items-center justify-between gap-2 text-sm'
          >
            <span className='truncate'>{attachment.file_name}</span>
            <Button
              variant='ghost'
              size='sm'
              disabled={actions.busy || uploading}
              onClick={() => void remove(attachment)}
            >
              {t('Remove')}
            </Button>
          </div>
        ))}
        {uploading && <LoadingState />}
        {error && <ErrorState description={error} />}
      </div>
    </Dialog>
  )
}
