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
import { ArrowRight } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { MapleLeaf } from '@/components/maple'
import { Button } from '@/components/ui/button'

/** The last word before the footer: one action, matched to the visitor. */
export function MapleClosing(props: { isAuthenticated: boolean }) {
  const { t } = useTranslation()

  return (
    <section className='maple-defer border-t'>
      <div className='mx-auto max-w-7xl px-6 py-20 md:px-8 md:py-24'>
        <div className='bg-card flex flex-col gap-8 rounded-xl border p-8 md:flex-row md:items-center md:justify-between md:p-10'>
          <div className='flex gap-5'>
            <MapleLeaf className='mt-1 size-8 shrink-0' />
            <div>
              <h2 className='text-xl font-semibold tracking-tight text-balance wrap-anywhere break-keep md:text-2xl'>
                {props.isAuthenticated
                  ? t('Your key is waiting in the console')
                  : t('Your first request is a minute away')}
              </h2>
              <p className='text-muted-foreground mt-2 max-w-xl text-sm leading-relaxed text-pretty'>
                {props.isAuthenticated
                  ? t(
                      'Pick a tool in the Connect hub. The configuration comes with your key already filled in.'
                    )
                  : t(
                      'Sign up, create a key, change one address. That is the whole setup.'
                    )}
              </p>
            </div>
          </div>
          <Button
            size='lg'
            className='group h-11 shrink-0 self-start px-5 text-sm md:self-center'
            render={
              <Link to={props.isAuthenticated ? '/connect' : '/sign-up'} />
            }
          >
            {props.isAuthenticated ? t('Connect a tool') : t('Get your key')}
            <ArrowRight className='transition-transform group-hover:translate-x-0.5' />
          </Button>
        </div>
      </div>
    </section>
  )
}
