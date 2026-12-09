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
import { Zap } from 'lucide-react'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { getFreeFastWindow, type FreeFastSchedule } from '@/lib/free-fast'
import { cn } from '@/lib/utils'

/** Render from the logged service tier or the request's captured free Fast policy. */
export function FastBadge(props: { free?: boolean }) {
  const { t } = useTranslation()

  return (
    <Badge
      variant='outline'
      data-slot='fast-badge'
      className='border-primary/25 bg-primary/10 text-primary h-5 gap-1 rounded-md px-1.5 text-[11px]'
    >
      <Zap aria-hidden='true' />
      {props.free ? t('Fast · Free') : 'Fast'}
    </Badge>
  )
}

/** Availability notice only; historical requests must use FastBadge and server evidence. */
export function GroupFreeFastBadge(props: FreeFastSchedule) {
  const { t } = useTranslation()
  const [now, setNow] = useState(Date.now)
  const enabled = props.free_fast_enabled === true
  const start = props.free_fast_start_time ?? '14:00'
  const end = props.free_fast_end_time ?? '17:00'
  const window = getFreeFastWindow(props, now)

  useEffect(() => {
    if (!enabled) return
    let timer: ReturnType<typeof setTimeout>
    const refresh = () => {
      clearTimeout(timer)
      const current = Date.now()
      setNow(current)
      const next = getFreeFastWindow(
        {
          free_fast_enabled: enabled,
          free_fast_start_time: start,
          free_fast_end_time: end,
        },
        current
      )
      if (next) timer = setTimeout(refresh, next.nextChangeMs)
    }
    const onVisible = () => {
      if (document.visibilityState === 'visible') refresh()
    }
    refresh()
    document.addEventListener('visibilitychange', onVisible)
    return () => {
      clearTimeout(timer)
      document.removeEventListener('visibilitychange', onVisible)
    }
  }, [enabled, start, end])

  if (!window) return null
  return (
    <Badge
      variant='outline'
      data-slot='free-fast-availability'
      title={t('Free Fast daily: {{start}}–{{end}} (UTC+8)', { start, end })}
      className={cn(
        'h-auto min-h-5 max-w-full gap-1 rounded-md px-1.5 text-[11px] wrap-anywhere whitespace-normal',
        window.active
          ? 'border-primary/25 bg-primary/10 text-primary'
          : 'border-border bg-muted/50 text-muted-foreground'
      )}
    >
      <Zap aria-hidden='true' className='shrink-0' />
      {window.active
        ? t('Free Fast')
        : t('Peak-time free Fast (outside hours)')}
    </Badge>
  )
}
