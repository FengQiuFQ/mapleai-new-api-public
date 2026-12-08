/* Copyright (C) 2023-2026 QuantumNous. AGPL-3.0-or-later. */
import { act, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { renderAuthPage } from '../../__tests__/fixtures'
import { UserAuthForm } from '../components/user-auth-form'

vi.mock('@/lib/passkey', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/passkey')>()),
  isPasskeySupported: async () => true,
}))

let solve: ((value: string) => void) | undefined
beforeEach(() => {
  window.turnstile = {
    render: (_element, options) => {
      solve = (value) => {
        if (typeof options.callback === 'function') options.callback(value)
      }
    },
  }
  const navigatorFixture = Object.create(navigator) as Navigator
  Object.defineProperty(navigatorFixture, 'credentials', {
    value: { get: vi.fn() },
  })
  vi.stubGlobal('navigator', navigatorFixture)
})
afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  delete window.turnstile
  solve = undefined
})

it('renders a login challenge when Passkey is the only sign-in method and consumes it once', async () => {
  const post = vi.spyOn(api, 'post').mockResolvedValue({
    data: {
      success: false,
      code: 'HUMAN_CHECK_FAILED',
      message: 'Human verification failed, please try again',
    },
  } as never)
  renderAuthPage(<UserAuthForm />, {
    password_login_enabled: false,
    passkey_login: true,
    turnstile_check: true,
    turnstile_site_key: 'site',
  })
  const button = await screen.findByRole('button', {
    name: 'Sign in with Passkey',
  })
  await waitFor(() => expect(button).toBeEnabled())
  await userEvent.setup().click(button)
  expect(post).not.toHaveBeenCalled()
  expect(solve).toBeTypeOf('function')
  act(() => solve?.('passkey-proof'))
  await userEvent.setup().click(button)
  await waitFor(() => expect(post).toHaveBeenCalledOnce())
  expect(post.mock.calls[0][0]).toBe('/api/user/passkey/login/begin')
  expect(post.mock.calls[0][2]?.headers).toEqual({
    'X-Turnstile-Token': 'passkey-proof',
  })
  await userEvent.setup().click(button)
  expect(post).toHaveBeenCalledOnce()
})

it('requires a fresh challenge inside the WeChat dialog before code submission', async () => {
  const get = vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: false,
      code: 'HUMAN_CHECK_FAILED',
      message: 'Human verification failed, please try again',
    },
  } as never)
  renderAuthPage(<UserAuthForm />, {
    wechat_login: true,
    turnstile_check: true,
    turnstile_site_key: 'site',
  })
  await userEvent
    .setup()
    .click(await screen.findByRole('button', { name: 'Continue with WeChat' }))
  await userEvent
    .setup()
    .type(await screen.findByLabelText('Verification code'), '123456')
  await userEvent.setup().click(screen.getByRole('button', { name: 'Confirm' }))
  expect(get).not.toHaveBeenCalled()
  act(() => solve?.('wechat-proof'))
  await userEvent.setup().click(screen.getByRole('button', { name: 'Confirm' }))
  await waitFor(() =>
    expect(
      get.mock.calls.filter(([url]) => url === '/api/oauth/wechat')
    ).toHaveLength(1)
  )
  const call = get.mock.calls.find(([url]) => url === '/api/oauth/wechat')
  expect(call?.[1]?.headers).toEqual({ 'X-Turnstile-Token': 'wechat-proof' })
})
