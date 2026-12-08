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
import { beforeEach, expect, it, vi } from 'vitest'

import { renderAuthPage } from '../../__tests__/fixtures'
import { SignUpForm } from '../components/sign-up-form'

beforeEach(() => {
  // input-otp probes the pointer position to detect password-manager badges.
  Object.defineProperty(document, 'elementFromPoint', {
    configurable: true,
    value: vi.fn(() => null),
  })
})

function follows(earlier: Element, later: Element) {
  return Boolean(
    earlier.compareDocumentPosition(later) & Node.DOCUMENT_POSITION_FOLLOWING
  )
}

it('orders the card as fields, consent, primary button, then third-party providers', async () => {
  renderAuthPage(<SignUpForm />, {
    privacy_policy_enabled: true,
    github_oauth: true,
  })

  const username = await screen.findByLabelText('Username')
  const confirmation = screen.getByLabelText('Confirm password')
  const consent = screen.getByRole('checkbox')
  const submit = screen.getByRole('button', { name: 'Create account' })
  const label = screen.getByText('Or continue with')
  const github = screen.getByRole('button', { name: 'Continue with GitHub' })

  expect(follows(username, confirmation)).toBe(true)
  expect(follows(confirmation, consent)).toBe(true)
  expect(follows(consent, submit)).toBe(true)
  expect(follows(submit, label)).toBe(true)
  expect(follows(label, github)).toBe(true)
})

it('asks for no email or code when email verification is off', async () => {
  renderAuthPage(<SignUpForm />)

  expect(await screen.findByLabelText('Username')).toBeInTheDocument()
  expect(screen.queryByLabelText('Verification code')).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Send code' })
  ).not.toBeInTheDocument()
})

it('labels the verification code field and unlocks sending once an email is typed', async () => {
  renderAuthPage(<SignUpForm />, { email_verification: true })
  const user = userEvent.setup()

  await user.type(await screen.findByLabelText('Username'), 'new-user')
  await user.type(screen.getByLabelText('Password'), 'CorrectHorse-2026!')
  await user.type(
    screen.getByLabelText('Confirm password'),
    'CorrectHorse-2026!'
  )
  await user.click(screen.getByRole('button', { name: 'Continue' }))
  const code = await screen.findByLabelText('Verification code')
  const send = screen.getByRole('button', { name: 'Send code' })

  expect(code).toHaveAttribute('inputmode', 'text')
  expect(code).toHaveAttribute('autocomplete', 'one-time-code')
  expect(send).toBeDisabled()

  await user.type(
    screen.getByLabelText('Email (required for verification)'),
    'new-user@upstream.example'
  )

  expect(send).toBeEnabled()
  await user.type(code, '8c291a')
  expect(code).toHaveValue('8c291a')
  await user.click(screen.getByRole('button', { name: 'Back' }))
  expect(screen.getByLabelText('Password')).toHaveValue('CorrectHorse-2026!')
  await user.click(screen.getByRole('button', { name: 'Continue' }))
  expect(screen.getByLabelText('Verification code')).toHaveValue('8c291a')
})

it('lets account fields advance before consent but keeps final registration and OAuth gated', async () => {
  renderAuthPage(<SignUpForm />, {
    email_verification: true,
    user_agreement_enabled: true,
    github_oauth: true,
  })
  const user = userEvent.setup()
  await user.type(await screen.findByLabelText('Username'), 'new-user')
  await user.type(screen.getByLabelText('Password'), 'CorrectHorse-2026!')
  await user.type(
    screen.getByLabelText('Confirm password'),
    'CorrectHorse-2026!'
  )
  expect(screen.getByRole('button', { name: 'Continue' })).toBeEnabled()
  await user.click(screen.getByRole('button', { name: 'Continue' }))
  expect(
    await screen.findByRole('button', { name: 'Create account' })
  ).toBeDisabled()
  expect(
    screen.getByRole('button', { name: 'Continue with GitHub' })
  ).toBeDisabled()
  await user.click(screen.getByRole('checkbox'))
  expect(screen.getByRole('button', { name: 'Create account' })).toBeEnabled()
  expect(
    screen.getByRole('button', { name: 'Continue with GitHub' })
  ).toBeEnabled()
})

it('keeps account creation and providers locked until the legal terms are accepted', async () => {
  renderAuthPage(<SignUpForm />, {
    user_agreement_enabled: true,
    github_oauth: true,
  })
  const submit = await screen.findByRole('button', { name: 'Create account' })
  const github = screen.getByRole('button', { name: 'Continue with GitHub' })

  expect(submit).toBeDisabled()
  expect(github).toBeDisabled()

  await userEvent.setup().click(screen.getByRole('checkbox'))

  expect(submit).toBeEnabled()
  expect(github).toBeEnabled()
})

it('hides third-party providers when registration through them is turned off', async () => {
  renderAuthPage(<SignUpForm />, {
    github_oauth: true,
    oauth_register_enabled: false,
  })

  expect(
    await screen.findByRole('button', { name: 'Create account' })
  ).toBeInTheDocument()
  expect(screen.queryByText('Or continue with')).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Continue with GitHub' })
  ).not.toBeInTheDocument()
})

it('asks for a distinct admission code before proceeding and keeps it when moving back', async () => {
  renderAuthPage(<SignUpForm />, {
    email_verification: true,
    registration_invitation_required: true,
    github_oauth: true,
  })
  const user = userEvent.setup()
  await user.type(await screen.findByLabelText('Username'), 'invited-user')
  await user.type(screen.getByLabelText('Password'), 'ChosenPassword-2026!')
  await user.type(
    screen.getByLabelText('Confirm password'),
    'ChosenPassword-2026!'
  )
  await user.click(screen.getByRole('button', { name: 'Continue' }))
  expect(screen.getByRole('alert')).toHaveTextContent(
    'Please enter a registration invitation code'
  )
  expect(
    screen.getByRole('button', { name: 'Continue with GitHub' })
  ).toBeDisabled()
  await user.type(
    screen.getByLabelText('Registration invitation code'),
    'mri_local_fixture'
  )
  expect(
    screen.getByRole('button', { name: 'Continue with GitHub' })
  ).toBeEnabled()
  await user.click(screen.getByRole('button', { name: 'Continue' }))
  expect(await screen.findByLabelText('Verification code')).toBeVisible()
  await user.click(screen.getByRole('button', { name: 'Back' }))
  expect(screen.getByLabelText('Registration invitation code')).toHaveValue(
    'mri_local_fixture'
  )
})
