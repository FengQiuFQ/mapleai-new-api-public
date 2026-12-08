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

import {
  parseLogOther,
  renderLogContent,
} from '@/features/usage-logs/lib/format'
import { formatTimestampToDate } from '@/lib/format'

import { useRecentTopups } from '../hooks'

/** The account's latest top-ups. Renders nothing when there is none to list. */
export function RecentTopups() {
  const { t } = useTranslation()
  const logs = useRecentTopups()
  if (logs.length === 0) return null

  return (
    <div className='space-y-2 border-t pt-4'>
      <h4
        id='wallet-recent-topups'
        className='text-muted-foreground text-xs font-medium tracking-wide uppercase'
      >
        {t('Recent top-ups')}
      </h4>
      <ul aria-labelledby='wallet-recent-topups' className='divide-y'>
        {logs.map((log) => (
          <li
            key={log.id}
            className='flex items-baseline justify-between gap-4 py-2 text-sm'
          >
            <span className='min-w-0 [overflow-wrap:anywhere]'>
              {renderLogContent(parseLogOther(log.other), t) ?? log.content}
            </span>
            <time className='text-muted-foreground shrink-0 text-xs tabular-nums'>
              {formatTimestampToDate(log.created_at)}
            </time>
          </li>
        ))}
      </ul>
    </div>
  )
}
