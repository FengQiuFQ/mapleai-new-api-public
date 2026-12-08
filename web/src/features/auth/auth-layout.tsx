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
import { Link } from '@tanstack/react-router'
import { useTranslation } from 'react-i18next'

import { MapleLeaves } from '@/components/maple'
import { Skeleton } from '@/components/ui/skeleton'
import { useStatus } from '@/hooks/use-status'
import { useSystemConfig } from '@/hooks/use-system-config'

import { TermsFooter } from './components/terms-footer'

type AuthLayoutProps = {
  /** The page's card. */
  children: React.ReactNode
  /** One line under the card, usually the link to the other auth page. */
  footer?: React.ReactNode
}

/**
 * Shared frame of the sign-in family of pages: brand on top, the page's card
 * in the middle, then the switch line, legal links and copyright below it.
 */
export function AuthLayout(props: AuthLayoutProps) {
  const { t } = useTranslation()
  const config = useSystemConfig()
  const { status } = useStatus()

  return (
    <div className='bg-background relative flex min-h-svh items-center justify-center px-4 py-10'>
      <MapleLeaves />

      <div className='relative w-full max-w-md'>
        <header className='mb-8 flex flex-col items-center text-center'>
          <Link
            to='/'
            className='focus-visible:ring-ring/50 flex flex-col items-center gap-4 rounded-lg transition-opacity outline-none hover:opacity-80 focus-visible:ring-3'
          >
            {config.loading ? (
              <Skeleton className='size-12 rounded-xl' />
            ) : (
              <img
                src={config.logo}
                alt={t('Logo')}
                className='size-12 rounded-xl object-contain'
              />
            )}
            {config.loading ? (
              <Skeleton className='h-8 w-32' />
            ) : (
              <h1 className='text-2xl leading-8 font-semibold tracking-tight'>
                {config.systemName}
              </h1>
            )}
          </Link>
          <p className='text-muted-foreground mt-2 text-sm'>
            {t('One key for every frontier model')}
          </p>
        </header>

        {props.children}

        {props.footer != null && <div className='mt-6'>{props.footer}</div>}

        <TermsFooter status={status} className='mt-8' />
      </div>
    </div>
  )
}
