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

import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { cn } from '@/lib/utils'

type AuthCardProps = {
  title?: ReactNode
  /** One sentence under the title. */
  description?: ReactNode
  className?: string
  children?: ReactNode
}

/**
 * The single card every sign-in / sign-up style page is built around:
 * a centred title, one sentence, then the page's own content.
 */
export function AuthCard(props: AuthCardProps) {
  return (
    // A form card stays put: opt out of the global hover lift for cards.
    <Card data-card-hover='false' className={cn('gap-6 py-6', props.className)}>
      {props.title != null && (
        <CardHeader className='gap-2 px-6 text-center'>
          <CardTitle
            role='heading'
            aria-level={2}
            className='text-xl font-semibold tracking-tight'
          >
            {props.title}
          </CardTitle>
          {props.description != null && (
            <CardDescription>{props.description}</CardDescription>
          )}
        </CardHeader>
      )}

      {props.children != null && (
        <CardContent className='px-6'>{props.children}</CardContent>
      )}
    </Card>
  )
}
