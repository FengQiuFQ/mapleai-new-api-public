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

type AuthSwitchProps = {
  /** Already translated question, e.g. "Don't have an account?". */
  prompt: string
  /** Already translated link text. */
  label: string
  to: '/sign-in' | '/sign-up'
}

/** The one line under the card that leads to the other auth page. */
export function AuthSwitch(props: AuthSwitchProps) {
  return (
    <p className='text-muted-foreground text-center text-sm'>
      {props.prompt}{' '}
      <Link
        to={props.to}
        className='text-foreground font-medium underline-offset-4 hover:underline'
      >
        {props.label}
      </Link>
    </p>
  )
}
