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
import {
  Line,
  LineChart,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from 'recharts'

import { StaticDataTable } from '@/components/data-table'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import {
  SecureVerificationDialog,
  useSecureVerification,
} from '@/features/auth/secure-verification'
import { api } from '@/lib/api'
import { formatQuota } from '@/lib/format'
import { getServerErrorMessage } from '@/lib/server-error-message'

import { prepareSubsiteAction, type SubsiteGroup } from '../api'
import { ResourceState } from '../components/resource-table'
import type { ContentPage } from '../content/types'
import { useOperationLifetime } from '../hooks/use-operation-lifetime'
import { useSubsiteResource } from '../hooks/use-subsite-resource'

type Filter = {
  start_timestamp: number
  end_timestamp: number
  user_id: number
  token_id: number
  model_name: string
  group: string
  request_id: string
}
type Summary = {
  requests: number
  quota: number
  prompt_tokens: number
  completion_tokens: number
}
type Usage = Summary & {
  id: number
  user_id: number
  username: string
  created_at: number
  model_name: string
  group: string
  token_name: string
  use_time: number
  is_stream: boolean
  request_id: string
}
type Point = Summary & { name: string; bucket: number; user_id?: number }
function localTime(seconds: number) {
  if (!Number.isFinite(seconds)) return ''
  const date = new Date(seconds * 1000)
  return new Date(date.getTime() - date.getTimezoneOffset() * 60000)
    .toISOString()
    .slice(0, 16)
}
function initialFilter(): Filter {
  const end = Math.floor(Date.now() / 1000)
  return {
    start_timestamp: end - 7 * 86400,
    end_timestamp: end,
    user_id: 0,
    token_id: 0,
    model_name: '',
    group: '',
    request_id: '',
  }
}

export function SubsiteUsage({ siteId }: { siteId: number }) {
  const { t } = useTranslation()
  const [filter, setFilter] = useState(initialFilter)
  const [draft, setDraft] = useState(filter)
  const [page, setPage] = useState(1)
  const [dimension, setDimension] = useState('trend')
  const [exporting, setExporting] = useState(false)
  const [error, setError] = useState('')
  const verification = useSecureVerification()
  const cancelVerification = verification.cancel
  const request = useRef<AbortController | null>(null)
  const cancel = useCallback(() => {
    request.current?.abort()
    cancelVerification()
  }, [cancelVerification])
  const lifetime = useOperationLifetime(cancel)
  const search = new URLSearchParams(
    Object.fromEntries(
      Object.entries(filter).map(([key, value]) => [key, String(value)])
    )
  ).toString()
  const rows = useSubsiteResource<ContentPage<Usage>>(
    `/subsite-admin/usage?${search}&p=${page}&page_size=20`
  )
  const stats = useSubsiteResource<Summary>(
    `/subsite-admin/usage/stats?${search}`
  )
  const chart = useSubsiteResource<Point[]>(
    `/subsite-admin/usage/dashboard/${dimension}?${search}`
  )
  const groups = useSubsiteResource<{ items: SubsiteGroup[] }>(
    '/subsite-admin/groups'
  )
  const exportRows = async () => {
    if (request.current) return
    const controller = new AbortController()
    request.current = controller
    const current = lifetime.capture()
    setExporting(true)
    setError('')
    try {
      const prepared = await prepareSubsiteAction(filter)
      if (!current()) return
      const proof = await verification.requestVerification({
        scope: 'subsite.manage',
        context: {
          subsite_id: siteId,
          action: 'usage_export',
          target_id: 0,
          revision: 0,
          digest: prepared.digest,
        },
      })
      if (!proof || !current()) return
      const response = await api.request<Blob>({
        method: 'post',
        url: '/api/subsite-admin/usage/export',
        data: prepared.wire,
        headers: {
          'Content-Type': 'application/json',
          'X-Security-Proof': proof.proof_token,
        },
        singleUseAuthorization: true,
        responseType: 'blob',
        signal: controller.signal,
      })
      if (!current()) return
      if (
        !String(response.headers['content-type'] ?? '').startsWith('text/csv')
      ) {
        throw new Error(t('Export failed'))
      }
      const url = URL.createObjectURL(response.data)
      const link = document.createElement('a')
      link.href = url
      link.download = 'subsite-usage.csv'
      link.click()
      setTimeout(() => URL.revokeObjectURL(url), 0)
    } catch (failure) {
      if (current()) {
        setError(getServerErrorMessage(failure, t('Export failed')))
      }
    } finally {
      request.current = null
      if (lifetime.mounted.current) setExporting(false)
    }
  }
  const apply = () => {
    if (
      !Number.isFinite(draft.start_timestamp) ||
      !Number.isFinite(draft.end_timestamp) ||
      draft.end_timestamp < draft.start_timestamp ||
      draft.end_timestamp - draft.start_timestamp > 31 * 86400
    ) {
      setError(t('Choose a time range of up to 31 days.'))
      return
    }
    setError('')
    setFilter(draft)
    setPage(1)
  }
  return (
    <div className='space-y-4'>
      <form
        className='grid gap-3 sm:grid-cols-2 lg:grid-cols-4'
        onSubmit={(event) => {
          event.preventDefault()
          apply()
        }}
      >
        {(['start_timestamp', 'end_timestamp'] as const).map((key) => (
          <div key={key} className='space-y-2'>
            <Label htmlFor={`usage-${key}`}>
              {t(key === 'start_timestamp' ? 'Start time' : 'End time')}
            </Label>
            <Input
              id={`usage-${key}`}
              type='datetime-local'
              value={localTime(draft[key])}
              onChange={(event) =>
                setDraft({
                  ...draft,
                  [key]: Math.floor(
                    new Date(event.target.value).getTime() / 1000
                  ),
                })
              }
            />
          </div>
        ))}
        {(['user_id', 'token_id'] as const).map((key) => (
          <div key={key} className='space-y-2'>
            <Label htmlFor={`usage-${key}`}>
              {t(key === 'user_id' ? 'User ID' : 'API key ID')}
            </Label>
            <Input
              id={`usage-${key}`}
              type='number'
              min={0}
              step={1}
              value={draft[key] || ''}
              onChange={(event) =>
                setDraft({ ...draft, [key]: Number(event.target.value) })
              }
            />
          </div>
        ))}
        {(['model_name', 'request_id'] as const).map((key) => (
          <div key={key} className='space-y-2'>
            <Label htmlFor={`usage-${key}`}>
              {t(key === 'model_name' ? 'Model' : 'Request ID')}
            </Label>
            <Input
              id={`usage-${key}`}
              value={draft[key]}
              onChange={(event) =>
                setDraft({ ...draft, [key]: event.target.value })
              }
            />
          </div>
        ))}
        <div className='space-y-2'>
          <Label htmlFor='usage-group'>{t('Group')}</Label>
          <NativeSelect
            id='usage-group'
            value={draft.group}
            onChange={(event) =>
              setDraft({ ...draft, group: event.target.value })
            }
          >
            <NativeSelectOption value=''>{t('All groups')}</NativeSelectOption>
            {groups.data?.items.map((group) => (
              <NativeSelectOption value={group.route} key={group.route}>
                {group.display_name}
              </NativeSelectOption>
            ))}
          </NativeSelect>
        </div>
        <div className='flex items-end gap-2'>
          <Button type='submit'>{t('Apply filters')}</Button>
          <Button
            type='button'
            variant='outline'
            disabled={exporting || rows.isPending || rows.isError}
            onClick={() => void exportRows()}
          >
            {t(exporting ? 'Exporting...' : 'Export CSV')}
          </Button>
        </div>
      </form>
      {error && (
        <p role='alert' className='text-destructive text-sm'>
          {error}
        </p>
      )}
      <ResourceState query={stats}>
        <div className='grid grid-cols-2 gap-3 lg:grid-cols-4'>
          {[
            ['Requests', stats.data?.requests ?? 0],
            ['Usage', formatQuota(stats.data?.quota ?? 0)],
            ['Input Tokens', stats.data?.prompt_tokens ?? 0],
            ['Output Tokens', stats.data?.completion_tokens ?? 0],
          ].map(([label, value]) => (
            <Card key={String(label)}>
              <CardContent className='p-4'>
                <p className='text-muted-foreground text-sm'>
                  {t(String(label))}
                </p>
                <p className='mt-1 text-xl font-semibold tabular-nums'>
                  {value}
                </p>
              </CardContent>
            </Card>
          ))}
        </div>
      </ResourceState>
      <div className='space-y-3 rounded-lg border p-4'>
        <NativeSelect
          aria-label={t('Usage breakdown')}
          value={dimension}
          onChange={(event) => setDimension(event.target.value)}
        >
          {[
            ['trend', 'Usage trend'],
            ['models', 'Models'],
            ['user-breakdown', 'Users'],
          ].map(([value, label]) => (
            <NativeSelectOption key={value} value={value}>
              {t(label)}
            </NativeSelectOption>
          ))}
        </NativeSelect>
        <ResourceState query={chart}>
          {dimension === 'trend' ? (
            <div className='h-52'>
              <ResponsiveContainer width='100%' height='100%'>
                <LineChart data={chart.data ?? []}>
                  <XAxis
                    dataKey='bucket'
                    tickFormatter={(value) =>
                      new Date(Number(value) * 1000).toLocaleDateString()
                    }
                    minTickGap={40}
                  />
                  <YAxis tickFormatter={(value) => String(value)} />
                  <Tooltip
                    labelFormatter={(value) =>
                      new Date(Number(value) * 1000).toLocaleString()
                    }
                    formatter={(value) => [
                      formatQuota(Number(value)),
                      t('Usage'),
                    ]}
                  />
                  <Line
                    dataKey='quota'
                    stroke='var(--primary)'
                    strokeWidth={2}
                    dot={false}
                    isAnimationActive={false}
                  />
                </LineChart>
              </ResponsiveContainer>
            </div>
          ) : (
            <StaticDataTable
              data={chart.data ?? []}
              getRowKey={(row) => `${row.user_id ?? ''}:${row.name}`}
              columns={[
                {
                  id: 'name',
                  header: t(dimension === 'models' ? 'Model' : 'User'),
                  cell: (row) =>
                    row.user_id ? `${row.name} (#${row.user_id})` : row.name,
                },
                {
                  id: 'requests',
                  header: t('Requests'),
                  cell: (row) => row.requests,
                },
                {
                  id: 'quota',
                  header: t('Usage'),
                  cell: (row) => formatQuota(row.quota),
                },
              ]}
              emptyContent={t('No Data')}
            />
          )}
        </ResourceState>
      </div>
      <ResourceState query={rows}>
        <StaticDataTable
          data={rows.data?.items ?? []}
          getRowKey={(row) => `${row.request_id}:${row.id}`}
          columns={[
            {
              id: 'time',
              header: t('Time'),
              cell: (row) => new Date(row.created_at * 1000).toLocaleString(),
            },
            { id: 'user', header: t('User'), cell: (row) => row.username },
            { id: 'model', header: t('Model'), cell: (row) => row.model_name },
            { id: 'key', header: t('API Key'), cell: (row) => row.token_name },
            {
              id: 'quota',
              header: t('Usage'),
              cell: (row) => formatQuota(row.quota),
            },
            {
              id: 'tokens',
              header: t('Tokens'),
              cell: (row) => `${row.prompt_tokens} / ${row.completion_tokens}`,
            },
          ]}
          emptyContent={t('No Data')}
        />
      </ResourceState>
      <div className='flex justify-end gap-2'>
        <Button
          size='sm'
          variant='outline'
          disabled={page === 1 || rows.isFetching}
          onClick={() => setPage(page - 1)}
        >
          {t('Previous')}
        </Button>
        <span>{page}</span>
        <Button
          size='sm'
          variant='outline'
          disabled={page * 20 >= (rows.data?.total ?? 0) || rows.isFetching}
          onClick={() => setPage(page + 1)}
        >
          {t('Next')}
        </Button>
      </div>
      <SecureVerificationDialog {...verification.dialogProps} />
    </div>
  )
}
