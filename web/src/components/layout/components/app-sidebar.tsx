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
import { useLocation } from '@tanstack/react-router'
import { motion, useReducedMotion } from 'motion/react'

import { ProfileDropdown } from '@/components/profile-dropdown'
import { Search } from '@/components/search'
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarHeader,
  SidebarMenu,
  SidebarMenuItem,
  SidebarRail,
} from '@/components/ui/sidebar'
import { useLayout } from '@/context/layout-provider'
import { useSidebarView } from '@/hooks/use-sidebar-view'
import { MOTION_TRANSITION, MOTION_VARIANTS } from '@/lib/motion'
import { useSettingsNavStore } from '@/stores/settings-nav-store'

import { hideAdvancedNavItems } from '../lib/advanced-nav'
import { NavGroup } from './nav-group'
import { SidebarAdvancedToggle } from './sidebar-advanced-toggle'
import { SidebarBalanceCard } from './sidebar-balance-card'
import { SidebarViewHeader } from './sidebar-view-header'
import { SystemBrand } from './system-brand'

/**
 * Application sidebar.
 *
 * Adopts the Vercel / Cloudflare "drill-in" pattern: the URL drives
 * which sidebar *view* is rendered. Clicking a top-level entry like
 * `System Settings` swaps the sidebar to a contextual workspace —
 * with a `← Back to Dashboard` affordance — instead of stacking the
 * sub-navigation inside the root tree.
 *
 * Layout, top to bottom: brand with version, search, the balance card with
 * top-up and usage buttons (or the back link of a nested view), the
 * navigation groups and the account menu.
 *
 * Architecture:
 *   - View resolution + filtering: {@link useSidebarView}
 *   - View registry: `layout/lib/sidebar-view-registry.ts`
 *   - Per-view header: {@link SidebarViewHeader}
 *
 * Adding a new nested view only requires registering a {@link SidebarView}
 * in the registry; this component requires no changes.
 */
export function AppSidebar() {
  const { collapsible, variant } = useLayout()
  const { key, view, navGroups } = useSidebarView()
  const shouldReduce = useReducedMotion()
  const pathname = useLocation({ select: (l) => l.pathname })
  const showAll = useSettingsNavStore((s) => s.showAll)

  // A nested view may class some entries as advanced. They are filtered here
  // rather than in `useSidebarView` so the command menu still finds them.
  const essential = view?.advancedUrls
    ? hideAdvancedNavItems(navGroups, view.advancedUrls, pathname)
    : null
  const visibleNavGroups =
    essential && !showAll ? essential.navGroups : navGroups

  return (
    <Sidebar collapsible={collapsible} variant={variant}>
      <SidebarHeader className='gap-2.5 px-3 pt-3 pb-2 group-data-[collapsible=icon]:px-2'>
        <SystemBrand variant='sidebar' />
        <Search className='w-full flex-none group-data-[collapsible=icon]:hidden sm:w-full lg:w-full xl:w-full' />
      </SidebarHeader>

      {view && <SidebarViewHeader view={view} />}
      {(!view || view.showBalance) && <SidebarBalanceCard />}

      <SidebarContent className='py-2'>
        {/* The incoming view replaces the old one at once; only its entrance
            is animated, so switching never waits on an exit. */}
        <motion.div
          key={key}
          initial={shouldReduce ? false : MOTION_VARIANTS.sidebarSlide.initial}
          animate={MOTION_VARIANTS.sidebarSlide.animate}
          transition={MOTION_TRANSITION.snappy}
          className='flex flex-col'
        >
          {visibleNavGroups.map((props) => (
            <NavGroup key={props.id || props.title} {...props} />
          ))}
        </motion.div>
      </SidebarContent>

      {essential && essential.advancedCount > 0 && <SidebarAdvancedToggle />}

      <SidebarFooter className='border-sidebar-border border-t px-3 py-3 group-data-[collapsible=icon]:px-2'>
        <SidebarMenu>
          <SidebarMenuItem>
            <ProfileDropdown variant='sidebar' />
          </SidebarMenuItem>
        </SidebarMenu>
      </SidebarFooter>

      <SidebarRail />
    </Sidebar>
  )
}
