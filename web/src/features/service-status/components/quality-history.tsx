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
import { Check, ScanSearch, TriangleAlert } from 'lucide-react'
import { memo } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  Popover,
  PopoverContent,
  PopoverDescription,
  PopoverTitle,
  PopoverTrigger,
} from '@/components/ui/popover'
import { toIntlLocale } from '@/i18n/languages'
import dayjs from '@/lib/dayjs'
import { formatNumber } from '@/lib/format'
import { cn } from '@/lib/utils'

import type { ServiceQualityEvent } from '../types'

export const QualityHistory = memo(function QualityHistory(props: {
  enabled?: boolean
  events?: ServiceQualityEvent[]
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  if (!props.enabled) return null
  const events = (props.events ?? []).filter(
    (event) => event.status !== 'inconclusive'
  )
  const degraded = events.filter((event) => event.status === 'degraded').length
  const includeDate = events.some(
    (event) => !dayjs.unix(event.checked_at).isSame(dayjs(), 'day')
  )
  return (
    <section
      className='row-start-5 mt-4 self-start border-t pt-3'
      aria-label={t('Real-time model integrity monitoring')}
    >
      <div className='text-muted-foreground mb-2 flex items-center justify-between gap-2 text-xs'>
        <span>
          {t('Real-time model integrity monitoring · {{count}}', {
            count: events.length,
          })}
        </span>
        {degraded > 0 && (
          <span className='text-destructive tabular-nums'>
            {t('{{count}} mismatches', { count: degraded })}
          </span>
        )}
      </div>
      {events.length === 0 ? (
        <p className='text-muted-foreground text-xs'>
          {t('No completed model identification results yet')}
        </p>
      ) : (
        <ol className='flex max-h-16 flex-wrap gap-1.5 overflow-y-auto overscroll-contain'>
          {events.map((event) => {
            let label = t('Model identification')
            let Icon = ScanSearch
            if (event.status === 'healthy') {
              label = t('Model matches')
              Icon = Check
            } else if (event.status === 'degraded') {
              label = t('Mismatch')
              Icon = TriangleAlert
            }
            const checkedAt = dayjs
              .unix(event.checked_at)
              .format(includeDate ? 'MM-DD HH:mm' : 'HH:mm')
            return (
              <li key={event.event_id}>
                <Popover>
                  <PopoverTrigger
                    render={
                      <Button
                        variant='outline'
                        size='sm'
                        className={cn(
                          'h-6 gap-1 rounded-md px-1.5 text-[11px] tabular-nums',
                          event.status === 'degraded' &&
                            'text-destructive border-destructive/30'
                        )}
                        aria-label={`${checkedAt} · ${label}`}
                      />
                    }
                  >
                    <Icon
                      className={cn(
                        'size-3',
                        event.status === 'healthy' && 'text-(--service-healthy)'
                      )}
                      aria-hidden='true'
                    />
                    <span>{checkedAt}</span>
                    {event.status === 'observed' && event.candidate_model && (
                      <span className='max-w-28 truncate'>
                        {event.candidate_model}
                      </span>
                    )}
                  </PopoverTrigger>
                  <PopoverContent
                    side='top'
                    className='w-72 max-w-[calc(100vw-2rem)]'
                    collisionPadding={16}
                  >
                    <PopoverTitle>{label}</PopoverTitle>
                    <PopoverDescription>
                      {dayjs
                        .unix(event.checked_at)
                        .format('YYYY-MM-DD HH:mm:ss')}
                    </PopoverDescription>
                    <dl className='grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-2 text-xs'>
                      <dt className='text-muted-foreground'>
                        {t('Tested model')}
                      </dt>
                      <dd className='text-right break-all'>
                        {event.tested_model || '—'}
                      </dd>
                      <dt className='text-muted-foreground'>
                        {t('Identified model')}
                      </dt>
                      <dd className='text-right break-all'>
                        {event.candidate_model || '—'}
                      </dd>
                      {event.method && (
                        <>
                          <dt className='text-muted-foreground'>
                            {t('Detection method')}
                          </dt>
                          <dd className='text-right'>
                            {event.method === 'numeric'
                              ? t('Numeric fingerprint')
                              : t('Behavioral fingerprint')}
                          </dd>
                        </>
                      )}
                      {event.confidence != null && (
                        <>
                          <dt className='text-muted-foreground'>
                            {event.method === 'behavioral'
                              ? t('Matching similarity')
                              : t('Attribution confidence')}
                          </dt>
                          <dd className='text-right tabular-nums'>
                            {formatNumber(event.confidence * 100, locale)}%
                          </dd>
                        </>
                      )}
                      <dt className='text-muted-foreground'>
                        {t('Valid samples')}
                      </dt>
                      <dd className='text-right tabular-nums'>
                        {formatNumber(event.used_samples ?? 0, locale)}
                      </dd>
                      {event.behavior_model && (
                        <>
                          <dt className='text-muted-foreground'>
                            {t('Behavioral reference')}
                          </dt>
                          <dd className='text-right break-all'>
                            {event.behavior_model}
                          </dd>
                        </>
                      )}
                    </dl>
                  </PopoverContent>
                </Popover>
              </li>
            )
          })}
        </ol>
      )}
    </section>
  )
})
