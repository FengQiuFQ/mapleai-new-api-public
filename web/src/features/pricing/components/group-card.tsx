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
import { useTranslation } from 'react-i18next'

import { GroupFreeFastBadge } from '@/components/fast-badge'
import { GroupMultiplierBadge } from '@/components/group-badge'
import type { FreeFastSchedule } from '@/lib/free-fast'
import { translateServerText } from '@/lib/server-error-message'

export interface GroupCardProps extends FreeFastSchedule {
  group: string
  ratio: number
  /** English source text from the server, or the administrator's own words. */
  description?: string
}

export function GroupCard(props: GroupCardProps) {
  const { t } = useTranslation()

  return (
    <section
      aria-label={props.group}
      className='bg-card flex flex-wrap items-center gap-x-3 gap-y-1 rounded-xl border px-4 py-3'
    >
      <h2 className='text-sm font-semibold'>{props.group}</h2>
      <GroupMultiplierBadge ratio={props.ratio} />
      <GroupFreeFastBadge {...props} />
      {props.description && (
        <p className='text-muted-foreground min-w-0 text-sm'>
          {translateServerText(t, props.description)}
        </p>
      )}
    </section>
  )
}
