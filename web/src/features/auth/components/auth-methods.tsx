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

/** The line that separates the primary form from the other ways to continue. */
export function AuthMethodsLabel() {
  const { t } = useTranslation()

  return (
    <div className='text-muted-foreground flex items-center gap-3 text-xs'>
      <span aria-hidden='true' className='bg-border h-px flex-1' />
      <span>{t('Or continue with')}</span>
      <span aria-hidden='true' className='bg-border h-px flex-1' />
    </div>
  )
}

type AuthMethodButtonProps = {
  /** Single-colour icon, pinned to the leading edge. */
  icon?: ReactNode
  disabled?: boolean
  onClick: () => void
  children: ReactNode
}

/**
 * One alternative way to continue (Passkey or a third-party provider):
 * full-width, outlined, icon at the leading edge and the label centred.
 */
export function AuthMethodButton(props: AuthMethodButtonProps) {
  return (
    <Button
      type='button'
      variant='outline'
      disabled={props.disabled}
      onClick={props.onClick}
      className='relative h-11 w-full justify-center rounded-lg px-11'
    >
      {props.icon != null && (
        <span
          aria-hidden='true'
          className='absolute start-4 top-1/2 flex size-4 -translate-y-1/2 items-center justify-center [&>svg]:size-4'
        >
          {props.icon}
        </span>
      )}
      <span className='truncate'>{props.children}</span>
    </Button>
  )
}
