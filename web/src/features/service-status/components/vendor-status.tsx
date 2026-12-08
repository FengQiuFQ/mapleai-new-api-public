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
import { useQuery } from '@tanstack/react-query'
import { ChevronDown, ExternalLink } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button, buttonVariants } from '@/components/ui/button'
import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'
import { cn } from '@/lib/utils'

interface OfficialVendor {
  id: string
  name: string
  category: string
  url: string
  status: 'operational' | 'degraded' | 'outage' | 'maintenance' | 'unknown'
  description?: string
  checked_at?: number
  stale: boolean
  link_only: boolean
}
interface VendorSnapshot {
  updated_at: number
  refreshing: boolean
  vendors: OfficialVendor[]
}

export function VendorStatus() {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const query = useQuery({
    queryKey: ['official-vendor-status'],
    queryFn: async ({ signal }) =>
      requireServerSuccess(
        (
          await api.get<{ success: boolean; data: VendorSnapshot }>(
            '/api/vendor-status',
            { signal }
          )
        ).data
      ).data,
    enabled: open,
    refetchInterval: 60_000,
    staleTime: 60_000,
    meta: { errorToast: false },
  })
  const labels = {
    operational: t('Healthy'),
    degraded: t('Degraded'),
    outage: t('Down'),
    maintenance: t('Maintenance'),
    unknown: t('Status unavailable'),
  }
  return (
    <section className='rounded-xl border'>
      <Button
        variant='ghost'
        className='h-auto min-h-12 w-full justify-between px-4 text-left'
        aria-expanded={open}
        aria-controls='official-vendor-status'
        onClick={() => setOpen((value) => !value)}
      >
        {t('Official vendor status')}
        <ChevronDown
          className={cn('size-4 transition-transform', open && 'rotate-180')}
        />
      </Button>
      {open && (
        <div id='official-vendor-status' className='space-y-4 border-t p-4'>
          <p className='text-muted-foreground text-xs leading-5'>
            {t(
              'Official status is independent of measured availability on this site. A listed vendor does not identify a configured upstream.'
            )}
          </p>
          {query.isError && (
            <div className='flex items-center gap-2 text-sm'>
              <span>{t('Status unavailable')}</span>
              <Button
                variant='outline'
                size='sm'
                onClick={() => void query.refetch()}
              >
                {t('Retry')}
              </Button>
            </div>
          )}
          {query.isLoading && (
            <p role='status' className='text-muted-foreground text-sm'>
              {t('Loading...')}
            </p>
          )}
          <ul className='grid gap-2 sm:grid-cols-2 xl:grid-cols-3'>
            {query.data?.vendors.map((vendor) => {
              let link: URL | undefined
              try {
                const parsed = new URL(vendor.url)
                if (
                  parsed.protocol === 'https:' &&
                  !parsed.username &&
                  !parsed.password
                ) {
                  link = parsed
                }
              } catch {
                /* No link for malformed server data. */
              }
              return (
                <li
                  key={vendor.id}
                  className='flex min-w-0 items-start justify-between gap-3 rounded-lg border p-3'
                >
                  <div className='min-w-0'>
                    <p className='truncate text-sm font-medium'>
                      {vendor.name}
                    </p>
                    <p
                      className={cn(
                        'mt-1 text-xs',
                        {
                          operational: 'text-success',
                          outage: 'text-destructive',
                          degraded: 'text-warning',
                          maintenance: 'text-muted-foreground',
                          unknown: 'text-muted-foreground',
                        }[vendor.status] ?? 'text-muted-foreground'
                      )}
                    >
                      {labels[vendor.status] ?? labels.unknown}
                      {vendor.stale ? ` · ${t('Stale')}` : ''}
                    </p>
                    {vendor.description && (
                      <p className='text-muted-foreground mt-1 line-clamp-2 text-xs'>
                        {vendor.description}
                      </p>
                    )}
                  </div>
                  {link && (
                    <a
                      className={buttonVariants({
                        variant: 'ghost',
                        size: 'icon',
                      })}
                      aria-label={`${t('View official status')}: ${vendor.name}`}
                      href={link.href}
                      target='_blank'
                      rel='noopener noreferrer'
                    >
                      <ExternalLink className='size-4' />
                    </a>
                  )}
                </li>
              )
            })}
          </ul>
        </div>
      )}
    </section>
  )
}
