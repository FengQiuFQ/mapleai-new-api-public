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
import { Link } from '@tanstack/react-router'
import { WalletMinimal } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { NotificationPopover } from '@/components/notification-popover'
import { ThemeSwitch } from '@/components/theme-switch'
import { Button } from '@/components/ui/button'
import { WALLET_SECTION } from '@/features/wallet/constants'
import {
  BALANCE_SYNC_STYLE,
  useBalanceSyncIndicator,
} from '@/hooks/use-balance-sync-indicator'
import { useLiveBalance } from '@/hooks/use-live-balance'
import { useNotifications } from '@/hooks/use-notifications'
import { formatQuotaWithCurrency } from '@/lib/currency'

import { Header } from './header'

type AppHeaderProps = {
  /** Receives the element that pages portal their title into */
  titleRef?: (node: HTMLDivElement | null) => void
}

/**
 * Console top bar: sidebar toggle and the current page title with its
 * actions on the left; notices, the light/dark switch and the balance on the
 * right. Navigation, search and the account menu live in the sidebar.
 */
export function AppHeader(props: AppHeaderProps) {
  const { t } = useTranslation()
  const notifications = useNotifications()
  const balance = useLiveBalance()
  const syncState = useBalanceSyncIndicator(balance.syncState)

  return (
    <Header className='border-b'>
      {/* Only the newest title shows while a page transition overlaps two pages. */}
      <div
        ref={props.titleRef}
        className='flex min-w-0 flex-1 items-center [&>*:not(:last-child)]:hidden'
      />
      <div className='flex shrink-0 items-center gap-1'>
        <NotificationPopover
          open={notifications.popoverOpen}
          onOpenChange={notifications.setPopoverOpen}
          unreadCount={notifications.unreadCount}
          activeTab={notifications.activeTab}
          onTabChange={notifications.setActiveTab}
          notice={notifications.notice}
          announcements={notifications.announcements}
          loading={notifications.loading}
        />
        <ThemeSwitch />
        <Button
          variant='outline'
          size='lg'
          aria-label={t('Balance')}
          data-sync={syncState}
          aria-busy={syncState === 'loading'}
          style={BALANCE_SYNC_STYLE}
          className='maple-balance-sync relative ms-1.5 rounded-lg font-semibold tabular-nums'
          render={
            <Link to='/wallet' search={{ section: WALLET_SECTION.TOPUP }} />
          }
        >
          <WalletMinimal aria-hidden='true' />
          {formatQuotaWithCurrency(balance.quota)}
        </Button>
      </div>
    </Header>
  )
}
