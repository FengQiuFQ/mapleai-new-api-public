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

import { CopyButton } from '@/components/copy-button'
import { Button } from '@/components/ui/button'
import {
  Popover,
  PopoverContent,
  PopoverTitle,
  PopoverTrigger,
} from '@/components/ui/popover'
import { resolveSiteOrigin } from '@/features/connect/lib/site-origin'
import { useApiInfo } from '@/features/dashboard/hooks/use-status-data'
import { useStatus } from '@/hooks/use-status'

/**
 * Where to send requests: one chip with the site's own `/v1` endpoint, sized
 * to sit in the filter row, and the extra addresses the operator has
 * published one click away.
 */
export function ApiEndpointChips() {
  const { t } = useTranslation()
  const { status } = useStatus()
  const { items } = useApiInfo()
  const endpoint = `${resolveSiteOrigin(
    status?.server_address,
    window.location.origin
  )}/v1`
  const otherAddresses = items.filter((address) => address.url !== endpoint)

  return (
    <div className='flex max-w-full min-w-0 items-center gap-1.5'>
      <div className='bg-muted/40 flex h-7 max-w-72 min-w-0 items-center gap-2 rounded-md border py-0.5 pr-0.5 pl-2.5 text-xs'>
        <span className='text-muted-foreground shrink-0'>
          {t('API endpoint')}
        </span>
        <code className='min-w-0 truncate font-mono select-text'>
          {endpoint}
        </code>
        <CopyButton
          value={endpoint}
          className='size-6'
          iconClassName='size-3.5'
          tooltip={t('Copy API URL')}
          aria-label={`${t('Copy API URL')}: ${endpoint}`}
        />
      </div>
      {otherAddresses.length > 0 && (
        <Popover>
          <PopoverTrigger
            render={
              <Button
                variant='outline'
                size='sm'
                className='h-7 px-2 text-xs tabular-nums'
                aria-label={t('More API addresses')}
              />
            }
          >
            +{otherAddresses.length}
          </PopoverTrigger>
          <PopoverContent
            align='end'
            className='max-h-[min(28rem,var(--available-height))] w-96 max-w-[calc(100vw-2rem)] overflow-y-auto'
          >
            <PopoverTitle>{t('More API addresses')}</PopoverTitle>
            <ul className='flex flex-col gap-2'>
              {otherAddresses.map((address) => (
                <li
                  key={address.url}
                  className='bg-muted/40 flex items-start gap-2 rounded-md border p-2 text-xs'
                >
                  <div className='min-w-0 flex-1 space-y-0.5'>
                    <p className='font-medium break-words'>{address.route}</p>
                    <code className='block font-mono break-all select-text'>
                      {address.url}
                    </code>
                    {address.description && (
                      <p className='text-muted-foreground break-words'>
                        {address.description}
                      </p>
                    )}
                  </div>
                  <CopyButton
                    value={address.url}
                    className='size-6 shrink-0'
                    iconClassName='size-3.5'
                    tooltip={t('Copy API URL')}
                    aria-label={`${t('Copy API URL')}: ${address.url}`}
                  />
                </li>
              ))}
            </ul>
          </PopoverContent>
        </Popover>
      )}
    </div>
  )
}
