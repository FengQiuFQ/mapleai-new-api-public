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
import { ChevronRight } from 'lucide-react'
import type { ReactNode } from 'react'

import { Button } from '@/components/ui/button'
import { IconBadge } from '@/components/ui/icon-badge'
import { cn } from '@/lib/utils'

type TopupMethodButtonProps = {
  icon: ReactNode
  /** Already translated */
  name: string
  /** Already translated, one short line */
  hint: string
  /**
   * Whether the form of this method is open. Leave unset for a method that
   * jumps to its own section instead of opening a form in the card.
   */
  expanded?: boolean
  /** id of the form this method opens */
  controls?: string
  onSelect: () => void
}

/** One way to top up: icon tile, name, one muted line and an arrow. */
export function TopupMethodButton(props: TopupMethodButtonProps) {
  return (
    <Button
      type='button'
      variant='outline'
      aria-expanded={props.expanded}
      aria-controls={props.expanded ? props.controls : undefined}
      onClick={props.onSelect}
      className='h-auto min-w-52 flex-1 justify-start gap-3 px-3 py-2.5 text-left whitespace-normal'
    >
      <IconBadge size='md' className='bg-muted/40 rounded-md border'>
        {props.icon}
      </IconBadge>
      <span className='min-w-0 flex-1'>
        <span className='block truncate'>{props.name}</span>
        <span className='text-muted-foreground block truncate text-xs font-normal'>
          {props.hint}
        </span>
      </span>
      <ChevronRight
        aria-hidden='true'
        className={cn(
          'text-muted-foreground transition-transform duration-150',
          props.expanded && 'rotate-90'
        )}
      />
    </Button>
  )
}
