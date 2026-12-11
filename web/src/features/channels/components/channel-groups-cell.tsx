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
import { BadgeListCell } from '@/components/data-table'
import { GroupBadge } from '@/components/group-badge'

import { useChannelGroupCatalog } from '../hooks/use-channel-group-catalog'
import { parseGroupsList } from '../lib'
import { useChannels } from './channels-provider'
import { GroupCatalogManager } from './group-catalog-manager'

export function ChannelGroupsCell(props: { group: string; card?: boolean }) {
  const { sensitiveVisible } = useChannels()
  const catalog = useChannelGroupCatalog()
  const groups = parseGroupsList(props.group)
  const items = groups.map((value) => {
    const display = catalog.data?.data.groups.find((row) => row.value === value)
    if (!sensitiveVisible || !display) {
      return (
        <GroupBadge
          key={value}
          group={value}
          label={sensitiveVisible ? value : '••••'}
          size='sm'
        />
      )
    }
    return (
      <GroupCatalogManager
        key={value}
        initialGroup={value}
        groupLabel={display.label}
        compact
      />
    )
  })
  if (props.card) {
    return <div className='-ml-1.5 flex min-w-0 flex-wrap gap-1'>{items}</div>
  }
  return <BadgeListCell items={items} max={items.length} />
}
