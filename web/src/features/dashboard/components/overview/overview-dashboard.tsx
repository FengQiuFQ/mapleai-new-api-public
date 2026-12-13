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
  CalendarDays,
  CircleDollarSign,
  Coins,
  KeyRound,
  Layers,
  RefreshCw,
  Timer,
  Wallet,
  Zap,
} from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { SectionPageLayout } from '@/components/layout'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { getApiKeys } from '@/features/keys/api'
import { API_KEY_STATUS } from '@/features/keys/constants'
import { usePricingData } from '@/features/pricing/hooks/use-pricing-data'
import { getServiceStatus } from '@/features/service-status/api'
import { useActorScope } from '@/hooks/use-actor-scope'
import { toIntlLocale } from '@/i18n/languages'
import { formatQuotaWithCurrency } from '@/lib/currency'
import { formatCompactNumber, formatNumber } from '@/lib/format'
import { ROLE } from '@/lib/roles'
import { requireServerSuccess } from '@/lib/server-error-message'
import { cn } from '@/lib/utils'
import { useAuthStore } from '@/stores/auth-store'

import { getSelfUsageRate } from '../../api'
import {
  DASHBOARD_DEFAULT_RANGE,
  dashboardUsageQueryOptions,
} from '../../hooks/use-dashboard-usage'
import { useDashboardContentVisibility } from '../../hooks/use-status-data'
import {
  buildUsageTrend,
  DASHBOARD_GRANULARITIES,
  DASHBOARD_RANGES,
  rankUsage,
  summarizeUsage,
  type DashboardGranularityId,
  type DashboardRangeId,
} from '../../lib/usage'
import { ModelDistributionCard } from '../home/model-distribution-card'
import { ProviderBreakdownCard } from '../home/provider-breakdown-card'
import { DashboardQuickActions } from '../home/quick-actions'
import { RecentUsageCard } from '../home/recent-usage-card'
import { DashboardStatGrid, type DashboardStat } from '../home/stat-grid'
import { TokenTrendCard } from '../home/token-trend-card'
import { AnnouncementsPanel } from './announcements-panel'
import { ApiInfoPanel } from './api-info-panel'
import { FAQPanel } from './faq-panel'
import { PerformanceHealthPanel } from './performance-health-panel'
import { DashboardSetupGuide } from './setup-guide'
import { UptimePanel } from './uptime-panel'

const MODEL_ROWS = 6
const PROVIDER_ROWS = 5
const LIVE_REFRESH_MS = 60 * 1000

function formatSeconds(milliseconds: number | null | undefined): string {
  if (milliseconds == null) return '—'
  return `${(milliseconds / 1000).toFixed(2)}s`
}

/**
 * Console home: the account's figures, shortcuts, token trend, the split by
 * model and by provider and the latest requests, followed by the operator's
 * optional content panels.
 */
export function OverviewDashboard() {
  const { t, i18n } = useTranslation()
  const queryClient = useQueryClient()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const user = useAuthStore((state) => state.auth.user)
  const actor = useActorScope()
  const isAdmin = Boolean(user?.role && user.role >= ROLE.ADMIN)
  const panels = useDashboardContentVisibility()
  const [rangeId, setRangeId] = useState<DashboardRangeId>(
    DASHBOARD_DEFAULT_RANGE
  )
  // The trend follows the range's own step until the user picks another.
  const [granularityChoice, setGranularityChoice] =
    useState<DashboardGranularityId | null>(null)
  const range =
    DASHBOARD_RANGES.find((item) => item.id === rangeId) ?? DASHBOARD_RANGES[0]
  const rangeLabel = t(range.labelKey)
  const granularity: DashboardGranularityId =
    granularityChoice ?? (range.stepSeconds >= 86_400 ? 'day' : 'hour')
  const stepSeconds =
    DASHBOARD_GRANULARITIES.find((item) => item.id === granularity)
      ?.stepSeconds ?? range.stepSeconds

  const usageQuery = useQuery(dashboardUsageQueryOptions(rangeId))
  const keysQuery = useQuery({
    queryKey: ['dashboard', 'api-keys', actor],
    queryFn: async () =>
      requireServerSuccess(await getApiKeys({ p: 1, size: 100 })).data,
    staleTime: 60 * 1000,
  })
  const rateQuery = useQuery({
    queryKey: ['dashboard', 'usage-rate'],
    queryFn: async () => {
      const now = Math.floor(Date.now() / 1000)
      const response = requireServerSuccess(
        await getSelfUsageRate({
          start_timestamp: now - 3600,
          end_timestamp: now,
        })
      )
      return response.data
    },
    refetchInterval: LIVE_REFRESH_MS,
    meta: { errorToast: false },
  })
  const latencyQuery = useQuery({
    queryKey: ['service-status', '24h'],
    queryFn: () => getServiceStatus('24h'),
    staleTime: LIVE_REFRESH_MS,
    meta: { errorToast: false },
  })

  const usage = usageQuery.data
  const items = usage?.items ?? []
  const today = summarizeUsage(items, usage?.todayStart)
  const period = summarizeUsage(items)
  const trend = usage
    ? buildUsageTrend(items, usage.windowStart, usage.windowEnd, stepSeconds)
    : []
  const usageLoading = usageQuery.isPending

  // The model catalogue says which provider each model belongs to.
  const pricing = usePricingData()
  const providerOfModel = useMemo(
    () =>
      new Map(
        pricing.models.map((model) => [
          model.model_name,
          model.vendor_name ?? '',
        ])
      ),
    [pricing.models]
  )
  const providerIcons = useMemo(
    () => new Map(pricing.vendors.map((vendor) => [vendor.name, vendor.icon])),
    [pricing.vendors]
  )
  const providers = rankUsage(
    items,
    PROVIDER_ROWS,
    (item) => providerOfModel.get(item.model_name ?? '') ?? ''
  )
  // Without a single known provider the split would be one "Other" row.
  const showProviders = providers.some((row) => row.label !== '')
  const keys = keysQuery.data?.items ?? []
  const activeKeys = keys.filter(
    (key) => key.status === API_KEY_STATUS.ENABLED
  ).length
  const compact = (value: number) => formatCompactNumber(value, locale)
  const tokenCount = (value: number, complete: boolean) => {
    if (complete) return compact(value)
    if (value > 0) return `≥${compact(value)}`
    return '—'
  }
  const tokenHint = (totals: ReturnType<typeof summarizeUsage>) => (
    <>
      <span>
        {t('Input')} {tokenCount(totals.input, totals.splitKnown)}
      </span>
      <span>
        {t('Output')} {tokenCount(totals.output, totals.splitKnown)}
      </span>
      <span>
        {t('Cache')} {compact(totals.cacheRead + totals.cacheWrite)}
      </span>
    </>
  )
  const standardCost = (totals: ReturnType<typeof summarizeUsage>) => {
    if (totals.standardKnown) {
      return formatQuotaWithCurrency(totals.standardQuota)
    }
    if (totals.standardQuota > 0) {
      return `≥${formatQuotaWithCurrency(totals.standardQuota)}`
    }
    return '—'
  }

  const stats: DashboardStat[] = [
    {
      id: 'balance',
      icon: Wallet,
      label: t('Balance'),
      value: formatQuotaWithCurrency(user?.quota ?? 0),
      hint: usageLoading ? null : (
        <>
          <span>
            {rangeLabel} / {t('Actual')}{' '}
            <span className='text-foreground'>
              {formatQuotaWithCurrency(period.quota)}
            </span>
          </span>
          <span>
            {t('Standard')} {standardCost(period)}
          </span>
        </>
      ),
    },
    {
      id: 'spent-today',
      icon: CircleDollarSign,
      label: t('Spent today'),
      value: formatQuotaWithCurrency(today.quota),
      hint: (
        <span>
          {t('Standard')} {standardCost(today)}
        </span>
      ),
      loading: usageLoading,
    },
    {
      id: 'tokens-today',
      icon: Coins,
      label: t('Tokens today'),
      value: compact(today.tokens),
      hint: tokenHint(today),
      loading: usageLoading,
    },
    {
      id: 'requests-today',
      icon: Activity,
      label: t('Requests today'),
      value: formatNumber(today.requests, locale),
      hint: `${rangeLabel} ${formatNumber(period.requests, locale)}`,
      loading: usageLoading,
    },
    {
      id: 'tokens-period',
      icon: Layers,
      label: t('Tokens in period'),
      value: compact(period.tokens),
      hint: tokenHint(period),
      loading: usageLoading,
    },
    {
      id: 'api-keys',
      icon: KeyRound,
      label: t('API Keys'),
      value: (
        <span className='flex items-center gap-2'>
          {formatNumber(keysQuery.data?.total ?? 0, locale)}
          <Badge
            variant='outline'
            className='border-primary/30 text-primary font-medium'
          >
            {t('{{count}} active', { count: activeKeys })}
          </Badge>
        </span>
      ),
      loading: keysQuery.isPending,
    },
    {
      id: 'live-rate',
      icon: Zap,
      label: t('Live throughput'),
      value: (
        <>
          {formatNumber(rateQuery.data?.rpm ?? 0, locale)}
          <span className='text-muted-foreground ms-1.5 text-sm font-medium'>
            RPM
          </span>
        </>
      ),
      hint: `${compact(rateQuery.data?.tpm ?? 0)} TPM`,
      loading: rateQuery.isPending,
    },
    {
      id: 'latency',
      icon: Timer,
      label: t('Average response'),
      value: formatSeconds(latencyQuery.data?.overall.avg_latency_ms),
      hint:
        latencyQuery.data?.overall.avg_ttft_ms == null
          ? t('Last 24 hours')
          : `${t('First token')} ${formatSeconds(latencyQuery.data.overall.avg_ttft_ms)}`,
      loading: latencyQuery.isPending,
    },
  ]

  const refreshing =
    usageQuery.isFetching || rateQuery.isFetching || keysQuery.isFetching
  const showLeftPanels =
    isAdmin || panels.apiInfo || panels.announcements || panels.faq

  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>{t('Dashboard')}</SectionPageLayout.Title>
      <SectionPageLayout.Toolbar>
        <Select
          items={DASHBOARD_RANGES.map((item) => ({
            value: item.id,
            label: t(item.labelKey),
          }))}
          value={rangeId}
          onValueChange={(value) => {
            setRangeId(value as DashboardRangeId)
            setGranularityChoice(null)
          }}
        >
          <SelectTrigger
            aria-label={t('Time range')}
            className='data-[size=default]:h-9'
          >
            <CalendarDays
              aria-hidden='true'
              className='text-muted-foreground'
            />
            <SelectValue />
          </SelectTrigger>
          <SelectContent alignItemWithTrigger={false}>
            <SelectGroup>
              {DASHBOARD_RANGES.map((item) => (
                <SelectItem key={item.id} value={item.id}>
                  {t(item.labelKey)}
                </SelectItem>
              ))}
            </SelectGroup>
          </SelectContent>
        </Select>
        <Select
          items={DASHBOARD_GRANULARITIES.map((item) => ({
            value: item.id,
            label: t(item.labelKey),
          }))}
          value={granularity}
          onValueChange={(value) =>
            setGranularityChoice(value as DashboardGranularityId)
          }
        >
          <SelectTrigger
            aria-label={t('Time granularity')}
            className='hover:bg-accent dark:hover:bg-accent border-transparent data-[size=default]:h-9 dark:bg-transparent'
          >
            <SelectValue />
          </SelectTrigger>
          <SelectContent alignItemWithTrigger={false}>
            <SelectGroup>
              {DASHBOARD_GRANULARITIES.map((item) => (
                <SelectItem key={item.id} value={item.id}>
                  {t(item.labelKey)}
                </SelectItem>
              ))}
            </SelectGroup>
          </SelectContent>
        </Select>
        <Button
          variant='ghost'
          size='icon-lg'
          className='text-muted-foreground ms-auto'
          aria-label={t('Refresh')}
          onClick={() => {
            void queryClient.invalidateQueries({ queryKey: ['dashboard'] })
            void queryClient.invalidateQueries({
              queryKey: ['service-status', '24h'],
            })
          }}
        >
          <RefreshCw
            className={cn('size-4', refreshing && 'animate-spin')}
            aria-hidden='true'
          />
        </Button>
      </SectionPageLayout.Toolbar>
      <SectionPageLayout.Content>
        <div className='flex w-full flex-col gap-5'>
          {user && keysQuery.isSuccess && (
            <DashboardSetupGuide
              key={`${user.subsite_id ?? 0}:${user.id}`}
              user={user}
              hasEnabledKey={activeKeys > 0}
            />
          )}
          <DashboardStatGrid stats={stats} />
          <DashboardQuickActions />
          <TokenTrendCard
            points={trend}
            stepSeconds={stepSeconds}
            totalTokens={period.tokens}
            loading={usageLoading}
          />
          <ModelDistributionCard
            models={rankUsage(items, MODEL_ROWS)}
            rangeLabel={rangeLabel}
            loading={usageLoading}
          />
          <div
            className={cn(
              'grid grid-cols-1 gap-5',
              showProviders && 'lg:grid-cols-2'
            )}
          >
            {showProviders && (
              <ProviderBreakdownCard
                providers={providers}
                icons={providerIcons}
                rangeLabel={rangeLabel}
              />
            )}
            <RecentUsageCard />
          </div>

          {(showLeftPanels || panels.uptimeKuma) && (
            <div
              className={cn(
                'grid grid-cols-1 gap-5',
                showLeftPanels &&
                  panels.uptimeKuma &&
                  'xl:grid-cols-[minmax(0,1fr)_22rem]'
              )}
            >
              {showLeftPanels && (
                <div className='grid min-w-0 grid-cols-1 gap-5 lg:grid-cols-2'>
                  {isAdmin && (
                    <div className='lg:col-span-2'>
                      <PerformanceHealthPanel />
                    </div>
                  )}
                  {panels.apiInfo && <ApiInfoPanel />}
                  {panels.announcements && <AnnouncementsPanel />}
                  {panels.faq && <FAQPanel />}
                </div>
              )}
              {panels.uptimeKuma && <UptimePanel />}
            </div>
          )}
        </div>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
