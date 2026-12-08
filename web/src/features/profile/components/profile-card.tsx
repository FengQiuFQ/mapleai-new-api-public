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
import type { ReactNode } from 'react'

import { TitledCard } from '@/components/ui/titled-card'
import { cn } from '@/lib/utils'

type ProfileCardProps = {
  /** Already translated */
  title: string
  /** Already translated, one sentence saying what the card is for */
  description: string
  /** A single control shown at the right edge of the header */
  action?: ReactNode
  contentClassName?: string
  children: ReactNode
}

/** The card of a profile tab: a title, one muted sentence, then its rows. */
export function ProfileCard(props: ProfileCardProps) {
  return (
    <TitledCard
      title={props.title}
      description={props.description}
      action={props.action}
      disableHoverEffect
      headerClassName='p-4 !pb-4 sm:p-5 sm:!pb-5'
      titleClassName='text-base font-semibold tracking-normal sm:text-base'
      descriptionClassName='text-sm sm:text-sm'
      contentClassName={cn('p-4 sm:p-5', props.contentClassName)}
    >
      {props.children}
    </TitledCard>
  )
}
