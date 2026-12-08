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
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from '@/components/ui/tooltip'

type PaymentMethodButtonProps = {
  /** Name configured for the method, shown as is */
  name: string
  icon: ReactNode
  /** Smallest top-up this method takes; below it the button is disabled */
  minTopup: number
  topupAmount: number
  /** A payment is being prepared, so no method can be chosen */
  busy: boolean
  onSelect: () => void
}

/** A payment method of the online top-up form. */
export function PaymentMethodButton(props: PaymentMethodButtonProps) {
  const { t } = useTranslation()
  const belowMinimum = props.minTopup > props.topupAmount
  const disabledReason = belowMinimum
    ? t('Minimum topup amount: {{amount}}', { amount: props.minTopup })
    : undefined

  const button = (
    <Button
      variant='outline'
      onClick={props.onSelect}
      disabled={belowMinimum || props.busy}
      title={disabledReason}
      aria-label={
        disabledReason ? `${props.name}. ${disabledReason}` : props.name
      }
      className='min-h-14 min-w-0 justify-start gap-2 px-3 py-2 text-left'
    >
      {props.icon}
      <span className='flex min-w-0 flex-col items-start gap-0.5'>
        <span className='max-w-full truncate'>{props.name}</span>
        {belowMinimum && (
          <span className='text-muted-foreground max-w-full truncate text-[11px] leading-4 font-normal'>
            {`${t('Minimum:')} ${props.minTopup}`}
          </span>
        )}
      </span>
    </Button>
  )

  if (!belowMinimum) return button

  return (
    <TooltipProvider>
      <Tooltip>
        <TooltipTrigger render={button} />
        <TooltipContent>{disabledReason}</TooltipContent>
      </Tooltip>
    </TooltipProvider>
  )
}
