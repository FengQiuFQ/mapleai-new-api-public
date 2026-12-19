/* Copyright (C) 2023-2026 QuantumNous. AGPL-3.0-or-later. */
import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { loginFormSchema, registerFormSchema } from '../constants'
import { UserAuthForm } from '../sign-in/components/user-auth-form'
import { SignUpForm } from '../sign-up/components/sign-up-form'
import { renderAuthPage } from './fixtures'

beforeEach(() => {
  Object.defineProperty(document, 'elementFromPoint', {
    configurable: true,
    value: vi.fn(() => null),
  })
})

afterEach(() => vi.restoreAllMocks())

it.each(['中文', '帳戶', 'user中2026', 'user\u{20000}'])(
  '%s is rejected by both web username forms',
  (username) => {
    const values = {
      username,
      password: 'CorrectHorse-2026!',
      confirmPassword: 'CorrectHorse-2026!',
    }
    for (const schema of [loginFormSchema, registerFormSchema]) {
      const result = schema.safeParse(values)
      expect(result.success).toBe(false)
      if (!result.success) {
        expect(result.error.issues).toContainEqual(
          expect.objectContaining({
            path: ['username'],
            message: 'Username must not contain Chinese characters',
          })
        )
      }
    }
  }
)

it.each([
  'maple-user_2026',
  'hello@upstream.example',
  'ユーザー',
  'utilisateur-é',
])('%s keeps its existing web validation', (username) => {
  const values = {
    username,
    password: 'CorrectHorse-2026!',
    confirmPassword: 'CorrectHorse-2026!',
  }
  expect(loginFormSchema.safeParse(values).success).toBe(true)
  expect(registerFormSchema.safeParse(values).success).toBe(true)
})

it('shows the Chinese username error on sign-in without submitting credentials', async () => {
  const post = vi.spyOn(api, 'post')
  renderAuthPage(<UserAuthForm />)
  const user = userEvent.setup()
  const username = await screen.findByLabelText('Username or Email')
  await user.type(username, 'maple中文')
  await user.type(screen.getByLabelText('Password'), 'CorrectHorse-2026!')
  await user.click(screen.getByRole('button', { name: 'Sign in' }))
  expect(
    await screen.findByText('Username must not contain Chinese characters')
  ).toBeVisible()
  expect(username).toHaveAttribute('aria-invalid', 'true')
  expect(post).not.toHaveBeenCalled()
})

it('keeps registration on account information until the Chinese username is corrected', async () => {
  renderAuthPage(<SignUpForm />, { email_verification: true })
  const user = userEvent.setup()
  const username = await screen.findByLabelText('Username')
  await user.type(username, 'maple中文')
  await user.type(screen.getByLabelText('Password'), 'CorrectHorse-2026!')
  await user.type(
    screen.getByLabelText('Confirm password'),
    'CorrectHorse-2026!'
  )
  await user.click(screen.getByRole('button', { name: 'Continue' }))
  expect(
    await screen.findByText('Username must not contain Chinese characters')
  ).toBeVisible()
  expect(screen.getByLabelText('Verification code')).not.toBeVisible()
  await user.clear(username)
  await user.type(username, 'maple-user')
  await user.click(screen.getByRole('button', { name: 'Continue' }))
  await waitFor(() =>
    expect(screen.getByLabelText('Verification code')).toBeVisible()
  )
})
