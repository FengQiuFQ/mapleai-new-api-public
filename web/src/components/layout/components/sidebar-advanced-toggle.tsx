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
import { ListFilter, ListPlus } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import {
  SidebarFooter,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
} from '@/components/ui/sidebar'
import { useSettingsNavStore } from '@/stores/settings-nav-store'

/**
 * Footer switch of a nested sidebar view that has advanced entries: shows
 * either the short list of everyday sections or every section.
 */
export function SidebarAdvancedToggle() {
  const { t } = useTranslation()
  const showAll = useSettingsNavStore((s) => s.showAll)
  const setShowAll = useSettingsNavStore((s) => s.setShowAll)
  const label = showAll
    ? t('Show essential settings only')
    : t('Show all settings')
  const Icon = showAll ? ListFilter : ListPlus

  return (
    <SidebarFooter className='border-sidebar-border border-t'>
      <SidebarMenu>
        <SidebarMenuItem>
          <SidebarMenuButton
            tooltip={label}
            aria-pressed={showAll}
            className='text-muted-foreground hover:text-foreground'
            onClick={() => setShowAll(!showAll)}
          >
            <Icon className='size-4 shrink-0' aria-hidden='true' />
            <span className='truncate'>{label}</span>
          </SidebarMenuButton>
        </SidebarMenuItem>
      </SidebarMenu>
    </SidebarFooter>
  )
}
