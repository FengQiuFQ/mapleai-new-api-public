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
import {
  getDisplayMultiplier,
  formatDisplayMultiplier,
} from '@/features/home/lib/real-multiplier'
import { toIntlLocale } from '@/i18n/languages'
import type { FreeFastSchedule } from '@/lib/free-fast'
import { translateServerText } from '@/lib/server-error-message'
import { useSystemConfigStore } from '@/stores/system-config-store'

export interface GroupCardProps extends FreeFastSchedule {
  group: string
  ratio: number
  platform?: string
  /** English source text from the server, or the administrator's own words. */
  description?: string
}

export function GroupCard(props: GroupCardProps) {
  const { t, i18n } = useTranslation()
  useSystemConfigStore((state) => state.config.currency)
  const provider = { vendor_name: props.platform }

  return (
    <section
      aria-label={props.group}
      className='bg-card flex flex-wrap items-center gap-x-3 gap-y-1 rounded-xl border px-4 py-3'
    >
      <h2 className='text-sm font-semibold'>{props.group}</h2>
      <GroupMultiplierBadge
        ratio={getDisplayMultiplier(provider, props.ratio)}
        label={formatDisplayMultiplier(
          provider,
          props.ratio,
          toIntlLocale(i18n.resolvedLanguage || i18n.language)
        )}
      />
      <GroupFreeFastBadge {...props} />
      {props.description && (
        <p className='text-muted-foreground min-w-0 text-sm'>
          {translateServerText(t, props.description)}
        </p>
      )}
    </section>
  )
}
