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
import { Link } from '@tanstack/react-router'
import { ChartLine, CircleDollarSign } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { SidebarHeader, useSidebar } from '@/components/ui/sidebar'
import {
  DASHBOARD_DEFAULT_RANGE,
  dashboardUsageQueryOptions,
} from '@/features/dashboard/hooks/use-dashboard-usage'
import { summarizeUsage } from '@/features/dashboard/lib/usage'
import { WALLET_SECTION } from '@/features/wallet/constants'
import {
  BALANCE_SYNC_STYLE,
  useBalanceSyncIndicator,
} from '@/hooks/use-balance-sync-indicator'
import { useLiveBalance } from '@/hooks/use-live-balance'
import { useIsSidebarModuleVisible } from '@/hooks/use-sidebar-config'
import { formatQuotaWithCurrency } from '@/lib/currency'

/** How often today's spend is re-read while the console is open. */
const USAGE_REFRESH_MS = 60 * 1000

/**
 * Balance and today's spend at the top of the root sidebar, with the two
 * everyday actions under it: top up and usage. Its ring follows real balance
 * refreshes. Hidden while the sidebar is collapsed to icons.
 */
export function SidebarBalanceCard() {
  const { t } = useTranslation()
  const { setOpenMobile } = useSidebar()
  const balance = useLiveBalance()
  const syncState = useBalanceSyncIndicator(balance.syncState)
  const canTopUp = useIsSidebarModuleVisible('/wallet')
  const canSeeUsage = useIsSidebarModuleVisible('/usage-logs/common')
  const usage = useQuery({
    ...dashboardUsageQueryOptions(DASHBOARD_DEFAULT_RANGE),
    refetchInterval: USAGE_REFRESH_MS,
    refetchIntervalInBackground: false,
  })
  const spentToday = usage.data
    ? summarizeUsage(usage.data.items, usage.data.todayStart).quota
    : null

  return (
    <SidebarHeader className='gap-2.5 px-3 pt-1 pb-2 group-data-[collapsible=icon]:hidden'>
      <Link
        to='/wallet'
        search={{ section: WALLET_SECTION.TOPUP }}
        onClick={() => setOpenMobile(false)}
        data-sync={syncState}
        aria-busy={syncState === 'loading'}
        style={BALANCE_SYNC_STYLE}
        className='maple-balance-sync bg-card border-foreground/15 hover:border-foreground/30 focus-visible:ring-ring/50 relative grid gap-1.5 rounded-lg border px-3 py-2.5 text-[13px] transition-colors outline-none focus-visible:ring-[3px]'
      >
        <span className='flex items-center justify-between gap-3'>
          <span className='text-muted-foreground'>{t('Balance')}</span>
          <span className='truncate font-semibold tabular-nums'>
            {formatQuotaWithCurrency(balance.quota)}
          </span>
        </span>
        <span className='flex items-center justify-between gap-3'>
          <span className='text-muted-foreground'>{t('Used today')}</span>
          <span className='truncate font-semibold tabular-nums'>
            {spentToday == null ? '—' : formatQuotaWithCurrency(spentToday)}
          </span>
        </span>
      </Link>
      <div className='flex gap-2 *:flex-1 empty:hidden'>
        {canTopUp && (
          <Button
            size='lg'
            className='bg-foreground text-background hover:bg-foreground/90 rounded-lg'
            render={
              <Link
                to='/wallet'
                search={{ section: WALLET_SECTION.TOPUP }}
                onClick={() => setOpenMobile(false)}
              />
            }
          >
            <CircleDollarSign aria-hidden='true' />
            {t('Top up')}
          </Button>
        )}
        {canSeeUsage && (
          <Button
            size='lg'
            variant='outline'
            className='rounded-lg'
            render={
              <Link
                to='/usage-logs/$section'
                params={{ section: 'common' }}
                onClick={() => setOpenMobile(false)}
              />
            }
          >
            <ChartLine aria-hidden='true' />
            {t('Usage')}
          </Button>
        )}
      </div>
    </SidebarHeader>
  )
}
