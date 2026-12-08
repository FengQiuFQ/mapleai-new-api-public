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
import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, it } from 'vitest'

import { renderAuthPage } from '../../__tests__/fixtures'
import { UserAuthForm } from '../components/user-auth-form'

function follows(earlier: Element, later: Element) {
  return Boolean(
    earlier.compareDocumentPosition(later) & Node.DOCUMENT_POSITION_FOLLOWING
  )
}

it('orders the card as fields, primary button, then the other sign-in methods', async () => {
  renderAuthPage(<UserAuthForm />, { passkey_login: true, github_oauth: true })

  const username = await screen.findByLabelText('Username or Email')
  const password = screen.getByLabelText('Password')
  const submit = screen.getByRole('button', { name: 'Sign in' })
  const label = screen.getByText('Or continue with')
  const passkey = screen.getByRole('button', { name: 'Sign in with Passkey' })
  const github = screen.getByRole('button', { name: 'Continue with GitHub' })

  expect(follows(username, password)).toBe(true)
  expect(follows(password, submit)).toBe(true)
  expect(follows(submit, label)).toBe(true)
  expect(follows(label, passkey)).toBe(true)
  expect(follows(passkey, github)).toBe(true)
})

it('shows no "Or continue with" section when password is the only sign-in method', async () => {
  renderAuthPage(<UserAuthForm />)

  expect(
    await screen.findByRole('button', { name: 'Sign in' })
  ).toBeInTheDocument()
  expect(screen.queryByText('Or continue with')).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: /^Continue with/ })
  ).not.toBeInTheDocument()
})

it('lists the other methods without a separator when password sign-in is disabled', async () => {
  renderAuthPage(<UserAuthForm />, {
    password_login_enabled: false,
    github_oauth: true,
  })

  expect(
    await screen.findByRole('button', { name: 'Continue with GitHub' })
  ).toBeInTheDocument()
  expect(screen.queryByText('Or continue with')).not.toBeInTheDocument()
  expect(screen.queryByLabelText('Username or Email')).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Sign in' })
  ).not.toBeInTheDocument()
})

it('renders 40px inputs under 13px labels', async () => {
  renderAuthPage(<UserAuthForm />)

  const username = await screen.findByLabelText('Username or Email')

  expect(username).toHaveClass('h-10')
  expect(screen.getByText('Username or Email')).toHaveClass('text-[13px]')
  expect(screen.getByRole('button', { name: 'Sign in' })).toHaveClass(
    'h-10',
    'w-full'
  )
})

it('keeps the other sign-in methods locked until the legal terms are accepted', async () => {
  renderAuthPage(<UserAuthForm />, {
    user_agreement_enabled: true,
    github_oauth: true,
  })
  const github = await screen.findByRole('button', {
    name: 'Continue with GitHub',
  })

  expect(github).toBeDisabled()

  await userEvent.setup().click(screen.getByRole('checkbox'))

  expect(github).toBeEnabled()
})
