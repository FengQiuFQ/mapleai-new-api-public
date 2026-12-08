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

import { Button } from '@/components/ui/button'
import {
  Popover,
  PopoverContent,
  PopoverTitle,
  PopoverTrigger,
} from '@/components/ui/popover'

import type { ApiKey } from '../types'

/**
 * The limits that scope a key, as two quiet lines: which models it may call
 * and which addresses may use it.
 */
export function ApiKeyOverviewCell(props: { apiKey: ApiKey }) {
  const { t } = useTranslation()
  const models = props.apiKey.model_limits_enabled
    ? (props.apiKey.model_limits || '').split(',').filter(Boolean)
    : []
  const ips = (props.apiKey.allow_ips || '')
    .split('\n')
    .map((ip) => ip.trim())
    .filter(Boolean)

  return (
    <dl
      data-table-text='secondary'
      className='text-muted-foreground grid min-w-0 grid-cols-[auto_minmax(0,1fr)] items-center gap-x-2 gap-y-0.5 text-xs font-normal'
    >
      <dt>{t('Models')}</dt>
      <dd className='min-w-0'>
        <RestrictionValue
          items={models}
          title={t('Models')}
          label={t('{{count}} models', { count: models.length })}
          emptyLabel={t('Unlimited')}
        />
      </dd>
      <dt>{t('IP')}</dt>
      <dd className='min-w-0'>
        <RestrictionValue
          items={ips}
          title={t('IP Restriction')}
          label={t('{{count}} IP(s)', { count: ips.length })}
          emptyLabel={t('No restriction')}
        />
      </dd>
    </dl>
  )
}

/** A restriction summary; the full list opens on click or tap. */
function RestrictionValue(props: {
  items: string[]
  title: string
  label: string
  emptyLabel: string
}) {
  if (!props.items.length) {
    return <span className='block truncate'>{props.emptyLabel}</span>
  }

  return (
    <Popover>
      <PopoverTrigger
        render={
          <Button
            variant='ghost'
            size='xs'
            aria-label={`${props.title}: ${props.label}`}
            className='text-foreground h-auto max-w-full justify-start rounded-sm p-0 font-normal underline decoration-dotted underline-offset-2 hover:bg-transparent aria-expanded:bg-transparent'
          />
        }
      >
        <span className='truncate'>{props.label}</span>
      </PopoverTrigger>
      <PopoverContent align='start' className='max-w-[calc(100vw-2rem)]'>
        <PopoverTitle>{props.title}</PopoverTitle>
        <div className='max-h-[200px] space-y-1 overflow-y-auto text-xs'>
          {props.items.map((item) => (
            <div key={item} className='font-mono break-all'>
              {item}
            </div>
          ))}
        </div>
      </PopoverContent>
    </Popover>
  )
}
