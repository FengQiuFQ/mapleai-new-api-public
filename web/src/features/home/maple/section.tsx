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
import { useId, type ReactNode } from 'react'

import { cn } from '@/lib/utils'

type LandingSectionProps = {
  /** Short label above the heading, already translated. */
  eyebrow: string
  title: ReactNode
  description?: ReactNode
  /** Sits at the right end of the heading row. */
  action?: ReactNode
  /** Puts the heading beside the content on wide screens instead of above it. */
  split?: boolean
  children: ReactNode
}

/**
 * One section of the landing page below the hero: a hairline on top, a label,
 * a heading with one line of support, then the content. Every section shares
 * this frame — and the header's left edge — so the page reads as one column
 * of evenly spaced blocks.
 */
export function LandingSection(props: LandingSectionProps) {
  const headingId = useId()

  return (
    <section aria-labelledby={headingId} className='maple-defer border-t'>
      <div
        className={cn(
          'mx-auto max-w-7xl px-6 py-20 md:px-8 md:py-24',
          props.split &&
            'lg:grid lg:grid-cols-[minmax(0,1fr)_minmax(0,2fr)] lg:gap-x-16'
        )}
      >
        <header
          className={cn(
            'flex flex-wrap items-end justify-between gap-x-10 gap-y-5',
            props.split && 'lg:sticky lg:top-24 lg:self-start'
          )}
        >
          <div className='max-w-2xl'>
            <p className='text-muted-foreground flex items-center gap-3 text-xs font-medium tracking-[0.14em] uppercase'>
              <span aria-hidden='true' className='bg-primary h-px w-6' />
              {props.eyebrow}
            </p>
            <h2
              id={headingId}
              className='mt-4 text-2xl font-semibold tracking-tight text-balance wrap-anywhere break-keep md:text-[2rem] md:leading-[1.2]'
            >
              {props.title}
            </h2>
            {props.description && (
              <p className='text-muted-foreground mt-3 text-[15px] leading-relaxed text-pretty'>
                {props.description}
              </p>
            )}
          </div>
          {props.action}
        </header>
        <div className={cn('mt-10 md:mt-12', props.split && 'lg:mt-0')}>
          {props.children}
        </div>
      </div>
    </section>
  )
}
