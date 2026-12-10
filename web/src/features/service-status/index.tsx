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
import { Activity, Layers, RefreshCw } from 'lucide-react'
import { useEffect, useMemo, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { SectionPageLayout } from '@/components/layout/components/section-page-layout'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { GroupNotificationSettings } from '@/features/group-notifications/group-watch-button'
import { useActorScope } from '@/hooks/use-actor-scope'
import { useCountdown } from '@/hooks/use-countdown'
import { api, type getUserGroups } from '@/lib/api'
import dayjs from '@/lib/dayjs'
import {
  GROUP_PLATFORMS,
  GROUP_PLATFORM_INFO,
  getGroupPlatform,
} from '@/lib/group-provider'
import { requireServerSuccess } from '@/lib/server-error-message'
import { cn } from '@/lib/utils'

import { getServiceStatus } from './api'
import { GroupStatusCard } from './components/group-status-card'
import { StatusSummary } from './components/status-summary'
import { VendorStatus } from './components/vendor-status'
import { isServiceStatusRange, orderGroupsForDisplay } from './lib/status'
import type { ServiceStatusRange } from './types'

const DEFAULT_REFRESH_INTERVAL_MS = 120_000
const SKELETON_CARDS = [0, 1, 2, 3]
interface ServiceStatusProps {
  range: ServiceStatusRange
  onRangeChange: (range: ServiceStatusRange) => void
}

export function ServiceStatus(props: ServiceStatusProps) {
  const { t } = useTranslation()
  const actor = useActorScope()
  const statusQuery = useQuery({
    queryKey: ['service-status', actor, props.range],
    queryFn: ({ signal }) => getServiceStatus(props.range, signal),
    refetchInterval: (query) =>
      (query.state.data?.probe_interval_seconds ??
        DEFAULT_REFRESH_INTERVAL_MS / 1000) * 1000,
    meta: { errorToast: false },
  })
  const groupsQuery = useQuery({
    queryKey: ['user-groups', actor],
    queryFn: async ({ signal }) =>
      requireServerSuccess(
        (
          await api.get<Awaited<ReturnType<typeof getUserGroups>>>(
            '/api/user/self/groups',
            { signal }
          )
        ).data
      ),
    meta: { errorToast: false },
    refetchInterval:
      (statusQuery.data?.probe_interval_seconds ??
        DEFAULT_REFRESH_INTERVAL_MS / 1000) * 1000,
  })
  const data = statusQuery.data
  const hybrid = data?.coverage_kind === 'hybrid'
  const automaticChecks = hybrid || data?.coverage_kind === 'active_probes'
  const refreshIntervalMs =
    (data?.probe_interval_seconds ?? DEFAULT_REFRESH_INTERVAL_MS / 1000) * 1000
  let monitoringCadence = t('Measured on live requests')
  let monitoringDescription = t(
    'Availability and latency of the model groups your account can use, measured on live requests.'
  )
  if (hybrid) {
    monitoringCadence = t(
      'Live requests first · idle checks every {{seconds}} seconds',
      { seconds: refreshIntervalMs / 1000 }
    )
    monitoringDescription = t(
      'Availability and first-token latency from live requests, with automatic checks while idle.'
    )
  } else if (automaticChecks) {
    monitoringCadence = t('Active checks every {{seconds}} seconds', {
      seconds: refreshIntervalMs / 1000,
    })
    monitoringDescription = t(
      'Availability and first-token latency from active checks.'
    )
  }
  const { secondsLeft, start } = useCountdown({
    initialSeconds: refreshIntervalMs / 1000,
  })
  const lastRefreshAt = Math.max(
    statusQuery.dataUpdatedAt,
    statusQuery.errorUpdatedAt
  )
  useEffect(() => {
    if (lastRefreshAt > 0) {
      start(
        Math.max(
          1,
          Math.ceil((refreshIntervalMs - (Date.now() - lastRefreshAt)) / 1000)
        )
      )
    }
  }, [lastRefreshAt, refreshIntervalMs, start])
  const groupInfo = groupsQuery.data?.data
  const sections = useMemo(() => {
    const groups = orderGroupsForDisplay(data?.groups ?? [])
      .filter((group) => !groupInfo?.[group.group]?.hidden)
      .sort(
        (a, b) =>
          (groupInfo?.[a.group]?.order ?? 0) -
          (groupInfo?.[b.group]?.order ?? 0)
      )
    return GROUP_PLATFORMS.map((platform) => ({
      platform,
      groups: groups.filter(
        (group) =>
          getGroupPlatform(groupInfo?.[group.group]?.platform) === platform
      ),
    })).filter((section) => section.groups.length > 0)
  }, [data?.groups, groupInfo])

  let content: ReactNode
  if (!data) {
    content = statusQuery.isError ? (
      <ErrorState
        title={t('Could not load service status')}
        description={t('Check your connection and try again.')}
        onRetry={() => void statusQuery.refetch()}
      />
    ) : (
      <div
        role='status'
        aria-label={t('Loading...')}
        className='grid gap-4 md:grid-cols-2 2xl:grid-cols-4'
      >
        {SKELETON_CARDS.map((key) => (
          <Skeleton key={key} className='h-72 w-full rounded-xl' />
        ))}
      </div>
    )
  } else if (sections.length === 0) {
    content = (
      <EmptyState
        icon={Layers}
        title={t('No groups available')}
        description={
          data.groups.length === 0
            ? t('Your account cannot use any model group yet.')
            : t('No groups are currently displayed.')
        }
      />
    )
  } else {
    content = (
      <div className='space-y-7'>
        {data.overall.request_count === 0 && !automaticChecks && (
          <p
            role='status'
            className='text-muted-foreground flex items-center gap-2 rounded-lg border px-4 py-3 text-sm'
          >
            <Activity aria-hidden='true' className='size-4 shrink-0' />
            <span>{t('No traffic in this period yet')}</span> ·{' '}
            <span>{t('No data is different from an outage.')}</span>
          </p>
        )}
        {sections.map((section) => (
          <section
            key={section.platform}
            aria-labelledby={`provider-${section.platform}`}
          >
            <div className='mb-4 flex items-center gap-2.5'>
              <h3
                id={`provider-${section.platform}`}
                className='text-muted-foreground text-xs font-semibold tracking-wider uppercase'
              >
                {t(GROUP_PLATFORM_INFO[section.platform].label)}
              </h3>
              <span className='text-muted-foreground bg-muted/50 rounded-md border px-1.5 py-0.5 text-xs tabular-nums'>
                {section.groups.length}
              </span>
            </div>
            <ul className='grid gap-x-4 gap-y-0 md:grid-cols-2 2xl:grid-cols-4'>
              {section.groups.map((group) => (
                <li
                  key={`${actor}:${props.range}:${group.group}`}
                  className='row-span-5 mb-4 grid min-w-0 grid-rows-subgrid'
                >
                  <GroupStatusCard
                    group={group}
                    stepSeconds={data.step_seconds}
                    windowEnd={data.window_end}
                    description={groupInfo?.[group.group]?.desc}
                    ratio={groupInfo?.[group.group]?.ratio}
                    platform={section.platform}
                    label={groupInfo?.[group.group]?.label}
                    activeProbes={
                      automaticChecks && group.active_probe_enabled !== false
                    }
                    countdownSeconds={secondsLeft}
                    free_fast_enabled={
                      groupInfo?.[group.group]?.free_fast_enabled
                    }
                    free_fast_start_time={
                      groupInfo?.[group.group]?.free_fast_start_time
                    }
                    free_fast_end_time={
                      groupInfo?.[group.group]?.free_fast_end_time
                    }
                  />
                </li>
              ))}
            </ul>
          </section>
        ))}
      </div>
    )
  }
  return (
    <SectionPageLayout stackActionsOnMobile>
      <SectionPageLayout.Title>{t('Channel status')}</SectionPageLayout.Title>
      <SectionPageLayout.Toolbar>
        <div className='flex w-full flex-wrap items-center justify-between gap-3 py-1'>
          <div className='flex flex-wrap items-center gap-x-5 gap-y-2'>
            <Tabs
              value={props.range}
              onValueChange={(value) => {
                if (isServiceStatusRange(value)) props.onRangeChange(value)
              }}
            >
              <TabsList aria-label={t('Time range')}>
                <TabsTrigger value='90m'>{t('90 min')}</TabsTrigger>
                <TabsTrigger value='24h'>{t('24 hours')}</TabsTrigger>
                <TabsTrigger value='7d'>{t('7 days')}</TabsTrigger>
                <TabsTrigger value='30d'>{t('30 days')}</TabsTrigger>
              </TabsList>
            </Tabs>
            <p className='text-muted-foreground text-xs'>{monitoringCadence}</p>
          </div>
          <div className='flex flex-wrap items-center gap-4'>
            {data && <StatusSummary data={data} />}
            <GroupNotificationSettings />
            <Button
              type='button'
              variant='outline'
              size='icon'
              aria-label={t('Refresh channel status')}
              disabled={statusQuery.isFetching}
              onClick={() => {
                void statusQuery.refetch()
                void groupsQuery.refetch()
              }}
            >
              <RefreshCw
                aria-hidden='true'
                className={cn(
                  'size-4',
                  statusQuery.isFetching &&
                    'animate-spin motion-reduce:animate-none'
                )}
              />
            </Button>
          </div>
        </div>
      </SectionPageLayout.Toolbar>
      <SectionPageLayout.Content>
        <div className='w-full'>
          <div className='text-muted-foreground mb-5 flex flex-wrap items-center justify-between gap-2 text-xs'>
            <p>{monitoringDescription}</p>
            {statusQuery.dataUpdatedAt > 0 && (
              <p className='tabular-nums'>
                {t('Updated {{time}} · refreshes every {{seconds}} seconds', {
                  time: dayjs(statusQuery.dataUpdatedAt).format('HH:mm:ss'),
                  seconds: refreshIntervalMs / 1000,
                })}
              </p>
            )}
          </div>
          {data?.coverage_kind === 'observed_samples' && (
            <p className='text-muted-foreground mb-4 text-xs'>
              {t(
                'Sample coverage only; empty windows have no confirmed observations.'
              )}
            </p>
          )}
          {data != null && statusQuery.isError && (
            <p role='status' className='text-destructive mb-4 text-xs'>
              {t('Refresh failed. Showing the last loaded data.')}
            </p>
          )}
          {content}
          <div className='mt-6'>
            <VendorStatus />
          </div>
        </div>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
