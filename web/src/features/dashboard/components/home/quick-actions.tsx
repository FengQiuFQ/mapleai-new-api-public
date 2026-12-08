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
import {
  BarChart3,
  Cable,
  Gift,
  KeyRound,
  LayoutGrid,
  type LucideIcon,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { useIsSidebarModuleVisible } from '@/hooks/use-sidebar-config'

type QuickAction = {
  to: '/keys' | '/connect' | '/pricing' | '/usage-logs' | '/wallet'
  /** i18n key */
  labelKey: string
  icon: LucideIcon
}

const QUICK_ACTIONS: readonly QuickAction[] = [
  { to: '/keys', labelKey: 'Create API Key', icon: KeyRound },
  { to: '/connect', labelKey: 'Connect hub', icon: Cable },
  { to: '/pricing', labelKey: 'Model Square', icon: LayoutGrid },
  { to: '/usage-logs', labelKey: 'View usage logs', icon: BarChart3 },
  { to: '/wallet', labelKey: 'Redeem a code', icon: Gift },
]

/**
 * Equal-width shortcuts to the most used console pages: one row once the
 * content area is wide enough for every label, otherwise a grid.
 */
export function DashboardQuickActions() {
  const { t } = useTranslation()
  const visibility: Record<QuickAction['to'], boolean> = {
    '/keys': useIsSidebarModuleVisible('/keys'),
    '/connect': true,
    '/pricing': true,
    '/usage-logs': useIsSidebarModuleVisible('/usage-logs'),
    '/wallet': useIsSidebarModuleVisible('/wallet'),
  }
  const actions = QUICK_ACTIONS.filter((action) => visibility[action.to])

  return (
    <nav
      aria-label={t('Quick actions')}
      className='grid grid-cols-2 gap-3 @2xl/content:grid-cols-3 @5xl/content:auto-cols-fr @5xl/content:grid-flow-col @5xl/content:grid-cols-none @7xl/content:gap-4'
    >
      {actions.map((action) => (
        <Link
          key={action.to}
          to={action.to}
          className='maple-press bg-card hover:border-foreground/25 hover:bg-muted/40 focus-visible:ring-ring/50 flex min-w-0 items-center gap-3 rounded-xl border px-4 py-3.5 text-sm font-medium outline-none focus-visible:ring-[3px]'
        >
          <span className='text-muted-foreground bg-muted/60 flex size-8 shrink-0 items-center justify-center rounded-md border'>
            <action.icon className='size-4' aria-hidden='true' />
          </span>
          <span className='truncate'>{t(action.labelKey)}</span>
        </Link>
      ))}
    </nav>
  )
}
