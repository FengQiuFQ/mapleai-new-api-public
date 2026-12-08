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
import type { ReactNode, Ref } from 'react'

type WalletSectionProps = {
  /** id given to the heading; the section is labelled by it */
  headingId: string
  title: string
  description?: string
  /** The section element, for a caller that scrolls to it and focuses it */
  ref?: Ref<HTMLElement>
  children: ReactNode
}

/** One section of the billing page: a heading, one muted line, its content. */
export function WalletSection(props: WalletSectionProps) {
  return (
    <section
      ref={props.ref}
      tabIndex={-1}
      aria-labelledby={props.headingId}
      className='scroll-mt-4 space-y-3 outline-none'
    >
      <div>
        <h3 id={props.headingId} className='text-base font-semibold'>
          {props.title}
        </h3>
        {props.description != null && (
          <p className='text-muted-foreground mt-0.5 text-sm'>
            {props.description}
          </p>
        )}
      </div>
      {props.children}
    </section>
  )
}
