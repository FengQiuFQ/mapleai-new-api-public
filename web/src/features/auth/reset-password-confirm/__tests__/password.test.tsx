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
import { toast } from 'sonner'
import { expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { ResetPasswordConfirm } from '..'
import { renderAuthPage } from '../../__tests__/fixtures'

it('validates the chosen password before submitting and never displays it after success', async () => {
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValue({ data: { success: true, data: '' } })
  const success = vi.spyOn(toast, 'success')
  renderAuthPage(
    <ResetPasswordConfirm
      email='person@example.com'
      token='local-reset-token'
    />
  )
  const user = userEvent.setup()
  const password = await screen.findByLabelText('New password')
  const confirmation = screen.getByLabelText('Confirm password')
  const submit = screen.getByRole('button', {
    name: 'auth.resetPasswordConfirm.confirm',
  })

  await user.type(password, 'short')
  await user.type(confirmation, 'short')
  await user.click(submit)
  expect(post).not.toHaveBeenCalled()
  expect(screen.getByRole('alert')).toHaveTextContent(
    'Password must contain between 8 and 128 characters.'
  )

  await user.clear(password)
  await user.clear(confirmation)
  await user.type(password, 'ChosenPassword-2026!')
  await user.type(confirmation, 'DifferentPassword-2026!')
  await user.click(submit)
  expect(post).not.toHaveBeenCalled()
  expect(screen.getByRole('alert')).toHaveTextContent("Passwords don't match.")

  await user.clear(confirmation)
  await user.type(confirmation, 'ChosenPassword-2026!')
  await user.click(submit)
  expect(post).toHaveBeenCalledWith(
    '/api/user/reset',
    {
      email: 'person@example.com',
      token: 'local-reset-token',
      password: 'ChosenPassword-2026!',
    },
    { skipBusinessError: true }
  )
  expect(
    await screen.findByRole('button', {
      name: 'auth.resetPasswordConfirm.backToLogin',
    })
  ).toBeEnabled()
  expect(screen.queryByLabelText('New password')).not.toBeInTheDocument()
  expect(
    screen.queryByDisplayValue('ChosenPassword-2026!')
  ).not.toBeInTheDocument()
  expect(screen.queryByText('ChosenPassword-2026!')).not.toBeInTheDocument()
  expect(success).toHaveBeenCalledWith(
    'Password reset successfully. Please sign in with your new password.'
  )
})

it('keeps an incomplete reset link disabled without requesting a password reset', async () => {
  const post = vi.spyOn(api, 'post')
  renderAuthPage(<ResetPasswordConfirm email='person@example.com' />)
  expect(await screen.findByLabelText('New password')).toBeDisabled()
  expect(
    screen.getByRole('button', { name: 'auth.resetPasswordConfirm.confirm' })
  ).toBeDisabled()
  expect(post).not.toHaveBeenCalled()
})
