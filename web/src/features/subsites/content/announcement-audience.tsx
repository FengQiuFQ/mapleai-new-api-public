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
import { useCallback, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { StaticDataTable } from '@/components/data-table'
import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import {
  formatQuota,
  getEditableQuotaStep,
  quotaUnitsToDollars,
} from '@/lib/format'

import type { SubsiteAction, SubsiteGroup } from '../api'
import { ResourceState } from '../components/resource-table'
import { useOperationLifetime } from '../hooks/use-operation-lifetime'
import { useSubsiteResource } from '../hooks/use-subsite-resource'
import {
  balanceOperators,
  serializeAnnouncementAudience,
  type ConditionDraft,
} from './announcement-audience-model'
import type { Announcement, AnnouncementTargeting, ContentPage } from './types'

type EditorCondition = ConditionDraft & { key: string }
type ConditionSet = { key: string; conditions: EditorCondition[] }

export function AnnouncementAudienceDialog({
  row,
  run,
  onClose,
}: {
  row: Announcement
  run: (action: SubsiteAction) => Promise<boolean>
  onClose: () => void
}) {
  const { t } = useTranslation()
  const sequence = useRef(0)
  const nextKey = () => `audience-${sequence.current++}`
  const [draft, setDraft] = useState<ConditionSet[]>(() =>
    (row.targeting?.any_of ?? []).map((group) => ({
      key: nextKey(),
      conditions: group.all_of.map((condition) => ({
        key: nextKey(),
        ...condition,
        value:
          condition.type === 'balance'
            ? String(quotaUnitsToDollars(condition.value))
            : '',
        groups: condition.type === 'subscription' ? condition.groups : [],
      })),
    }))
  )
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const cancel = useCallback(() => undefined, [])
  const lifetime = useOperationLifetime(cancel, onClose)
  const groups = useSubsiteResource<{ items: SubsiteGroup[] }>(
    '/subsite-admin/groups'
  )
  const update = (groupIndex: number, index: number, next: EditorCondition) =>
    setDraft((current) =>
      current.map((group, gi) =>
        gi === groupIndex
          ? {
              ...group,
              conditions: group.conditions.map((condition, ci) =>
                ci === index ? next : condition
              ),
            }
          : group
      )
    )
  const freshCondition = (): EditorCondition => ({
    key: nextKey(),
    type: 'balance',
    operator: 'gte',
    value: '0',
    groups: [],
  })
  const save = async () => {
    if (busy) return
    const current = lifetime.capture()
    setError('')
    let targeting: AnnouncementTargeting
    try {
      targeting = serializeAnnouncementAudience(
        draft.map((group) => group.conditions),
        groups.data?.items.map((group) => group.route) ?? []
      )
    } catch (failure) {
      setError(
        t(
          failure instanceof Error
            ? failure.message
            : 'Invalid announcement audience'
        )
      )
      return
    }
    setBusy(true)
    try {
      if (
        (await run({
          method: 'put',
          path: `/subsite-admin/announcements/${row.id}`,
          body: {
            revision: row.revision,
            title: row.title,
            content: row.content,
            status: row.status,
            notify_mode: row.notify_mode,
            starts_at: row.starts_at ?? null,
            ends_at: row.ends_at ?? null,
            targeting,
          },
        })) &&
        current()
      ) {
        onClose()
      }
    } finally {
      if (lifetime.mounted.current) setBusy(false)
    }
  }
  return (
    <Dialog
      open
      title={t('Announcement audience')}
      onOpenChange={(open) => {
        if (!open && !busy) onClose()
      }}
      contentClassName='sm:max-w-2xl'
      footer={
        <>
          <Button variant='outline' disabled={busy} onClick={onClose}>
            {t('Cancel')}
          </Button>
          <Button disabled={busy} onClick={() => void save()}>
            {t('Save changes')}
          </Button>
        </>
      }
    >
      <div className='space-y-4'>
        <p className='text-muted-foreground text-sm'>
          {t(
            'Match every condition within a set, or any matching set. No conditions means all users.'
          )}
        </p>
        {draft.map(({ key, conditions }, gi) => (
          <fieldset
            key={key}
            className='space-y-3 rounded-lg border p-3'
            disabled={busy}
          >
            <legend className='px-1 text-sm font-medium'>
              {t('Condition set {{number}}', { number: gi + 1 })}
            </legend>
            {conditions.map((condition, ci) => (
              <div
                key={condition.key}
                className='space-y-2 border-b pb-3 last:border-b-0'
              >
                <div className='flex flex-wrap items-center gap-2'>
                  <NativeSelect
                    aria-label={t('Condition type {{number}}', {
                      number: ci + 1,
                    })}
                    value={condition.type}
                    onChange={(event) =>
                      update(
                        gi,
                        ci,
                        event.target.value === 'subscription'
                          ? {
                              key: condition.key,
                              type: 'subscription',
                              operator: 'in',
                              value: '',
                              groups: [],
                            }
                          : { ...freshCondition(), key: condition.key }
                      )
                    }
                  >
                    <NativeSelectOption value='balance'>
                      {t('Balance')}
                    </NativeSelectOption>
                    <NativeSelectOption value='subscription'>
                      {t('Active subscription group')}
                    </NativeSelectOption>
                  </NativeSelect>
                  <Button
                    size='sm'
                    variant='ghost'
                    onClick={() =>
                      setDraft((current) =>
                        current
                          .map((group, index) =>
                            index === gi
                              ? {
                                  ...group,
                                  conditions: group.conditions.filter(
                                    (_, index) => index !== ci
                                  ),
                                }
                              : group
                          )
                          .filter((group) => group.conditions.length)
                      )
                    }
                  >
                    {t('Remove condition')}
                  </Button>
                </div>
                {condition.type === 'balance' ? (
                  <div className='grid gap-2 sm:grid-cols-2'>
                    <NativeSelect
                      aria-label={t('Balance comparison')}
                      value={condition.operator}
                      onChange={(event) =>
                        update(gi, ci, {
                          ...condition,
                          operator: event.target.value,
                        })
                      }
                    >
                      {balanceOperators.map((operator) => (
                        <NativeSelectOption key={operator} value={operator}>
                          {
                            { gt: '>', gte: '≥', lt: '<', lte: '≤', eq: '=' }[
                              operator
                            ]
                          }
                        </NativeSelectOption>
                      ))}
                    </NativeSelect>
                    <Input
                      type='number'
                      step={getEditableQuotaStep()}
                      aria-label={t('Balance threshold')}
                      value={condition.value}
                      onChange={(event) =>
                        update(gi, ci, {
                          ...condition,
                          value: event.target.value,
                        })
                      }
                    />
                  </div>
                ) : (
                  <ResourceState query={groups}>
                    <div className='flex flex-wrap gap-3'>
                      {groups.data?.items.map((group) => (
                        <Label
                          key={group.route}
                          className='flex items-center gap-2'
                        >
                          <Checkbox
                            checked={condition.groups.includes(group.route)}
                            onCheckedChange={(checked) =>
                              update(gi, ci, {
                                ...condition,
                                groups: checked
                                  ? [...condition.groups, group.route]
                                  : condition.groups.filter(
                                      (route) => route !== group.route
                                    ),
                              })
                            }
                          />
                          {group.display_name}
                        </Label>
                      ))}
                    </div>
                  </ResourceState>
                )}
              </div>
            ))}
            <Button
              variant='outline'
              size='sm'
              disabled={conditions.length >= 50}
              onClick={() =>
                setDraft((current) =>
                  current.map((group, index) =>
                    index === gi
                      ? {
                          ...group,
                          conditions: [...group.conditions, freshCondition()],
                        }
                      : group
                  )
                )
              }
            >
              {t('Add AND condition')}
            </Button>
          </fieldset>
        ))}
        <div className='flex flex-wrap gap-2'>
          <Button
            variant='outline'
            disabled={busy || draft.length >= 50}
            onClick={() =>
              setDraft((current) => [
                ...current,
                { key: nextKey(), conditions: [freshCondition()] },
              ])
            }
          >
            {t('Add OR condition set')}
          </Button>
          <Button variant='ghost' disabled={busy} onClick={() => setDraft([])}>
            {t('Show to all users')}
          </Button>
        </div>
        {error && (
          <p role='alert' className='text-destructive text-sm'>
            {error}
          </p>
        )}
      </div>
    </Dialog>
  )
}

type ReadStatus = {
  user_id: number
  username: string
  quota: number
  eligible: boolean
  read_at: string | null
}
export function AnnouncementReadStatusDialog({
  row,
  onClose,
}: {
  row: Announcement
  onClose: () => void
}) {
  const { t } = useTranslation()
  const [page, setPage] = useState(1)
  const [search, setSearch] = useState('')
  const query = useSubsiteResource<ContentPage<ReadStatus>>(
    `/subsite-admin/announcements/${row.id}/read-status?p=${page}&page_size=20&search=${encodeURIComponent(search)}`
  )
  return (
    <Dialog
      open
      title={t('Announcement read status')}
      description={row.title}
      onOpenChange={(open) => {
        if (!open) onClose()
      }}
    >
      <div className='space-y-3'>
        <Input
          aria-label={t('Search by user ID or username')}
          value={search}
          onChange={(event) => {
            setSearch(event.target.value)
            setPage(1)
          }}
        />
        <ResourceState query={query}>
          <StaticDataTable
            data={query.data?.items ?? []}
            getRowKey={(user) => user.user_id}
            emptyContent={t('No Data')}
            columns={[
              {
                id: 'user',
                header: t('User'),
                cell: (user) => `${user.username} (#${user.user_id})`,
              },
              {
                id: 'quota',
                header: t('Balance'),
                cell: (user) => formatQuota(user.quota),
              },
              {
                id: 'eligible',
                header: t('Currently eligible'),
                cell: (user) => t(user.eligible ? 'Yes' : 'No'),
              },
              {
                id: 'read',
                header: t('Read at'),
                cell: (user) =>
                  user.read_at
                    ? new Date(user.read_at).toLocaleString()
                    : t('Unread'),
              },
            ]}
          />
        </ResourceState>
        <div className='flex items-center justify-end gap-2'>
          <Button
            variant='outline'
            size='sm'
            disabled={page === 1 || query.isFetching}
            onClick={() => setPage(page - 1)}
          >
            {t('Previous')}
          </Button>
          <span>{page}</span>
          <Button
            variant='outline'
            size='sm'
            disabled={page * 20 >= (query.data?.total ?? 0) || query.isFetching}
            onClick={() => setPage(page + 1)}
          >
            {t('Next')}
          </Button>
        </div>
      </div>
    </Dialog>
  )
}
