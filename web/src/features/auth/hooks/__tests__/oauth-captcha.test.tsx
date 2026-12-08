/* Copyright (C) 2023-2026 QuantumNous. AGPL-3.0-or-later. */
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import {
  HumanVerification,
  useHumanVerification,
} from '@/components/human-verification'
import { STATUS_QUERY_KEY } from '@/lib/status-query'
import { useAuthStore } from '@/stores/auth-store'

import { createOAuthAuthorization, logout } from '../../api'
import { useOAuthLogin } from '../use-oauth-login'

vi.mock('../../api', () => ({
  createOAuthAuthorization: vi.fn(),
  logout: vi.fn(),
}))

let solve: ((token: string) => void) | undefined
const initialAuth = useAuthStore.getState().auth
beforeEach(() => {
  window.turnstile = {
    render: (_element, options) => {
      solve = (value) => {
        if (typeof options.callback === 'function') options.callback(value)
      }
    },
  }
  vi.spyOn(window, 'open').mockReturnValue(null)
  vi.mocked(logout).mockResolvedValue({ success: true, message: '' })
  vi.mocked(createOAuthAuthorization).mockResolvedValue({
    state: 'fixture-state',
    authorizationUrl: 'https://oauth.example/authorize',
  })
})
afterEach(() => {
  vi.restoreAllMocks()
  vi.clearAllMocks()
  delete window.turnstile
  solve = undefined
  useAuthStore.setState({ auth: initialAuth })
})

function Harness() {
  const verification = useHumanVerification('login')
  const oauth = useOAuthLogin(
    { github_client_id: 'fixture-client' },
    undefined,
    undefined,
    verification
  )
  return (
    <>
      <button type='button' onClick={() => void oauth.handleGitHubLogin()}>
        OAuth
      </button>
      <HumanVerification verification={verification} />
    </>
  )
}
function renderHarness() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  client.setQueryData(STATUS_QUERY_KEY, {
    turnstile_check: true,
    turnstile_site_key: 'fixture-site',
  })
  return render(
    <QueryClientProvider client={client}>
      <Harness />
    </QueryClientProvider>
  )
}

it('keeps the current session when no OAuth login captcha proof exists', async () => {
  renderHarness()
  await userEvent.setup().click(screen.getByRole('button', { name: 'OAuth' }))
  expect(createOAuthAuthorization).not.toHaveBeenCalled()
  expect(logout).not.toHaveBeenCalled()
})

it('passes a single login proof before signing out and redirects after state issuance', async () => {
  const calls: string[] = []
  vi.mocked(createOAuthAuthorization).mockImplementation(async () => {
    calls.push('state')
    return {
      state: 'fixture-state',
      authorizationUrl: 'https://oauth.example/authorize',
    }
  })
  vi.mocked(logout).mockImplementation(async () => {
    calls.push('logout')
    return { success: true, message: '' }
  })
  renderHarness()
  act(() => solve?.('fixture-proof'))
  await userEvent.setup().click(screen.getByRole('button', { name: 'OAuth' }))
  await waitFor(() =>
    expect(window.open).toHaveBeenCalledWith(
      'https://oauth.example/authorize',
      '_self'
    )
  )
  expect(calls).toEqual(['state', 'logout'])
  expect(vi.mocked(createOAuthAuthorization).mock.calls[0][6]?.headers).toEqual(
    { 'X-Turnstile-Token': 'fixture-proof' }
  )
})

it('keeps the current session when provider verification rejects the OAuth request', async () => {
  vi.mocked(createOAuthAuthorization).mockRejectedValue(
    new Error('fixture rejection')
  )
  renderHarness()
  act(() => solve?.('fixture-proof'))
  await userEvent.setup().click(screen.getByRole('button', { name: 'OAuth' }))
  await waitFor(() => expect(createOAuthAuthorization).toHaveBeenCalledOnce())
  expect(logout).not.toHaveBeenCalled()
  expect(window.open).not.toHaveBeenCalled()
})

it('aborts an unmounted OAuth request and ignores its late state response', async () => {
  let resolveState:
    | ((value: { state: string; authorizationUrl: string }) => void)
    | undefined
  vi.mocked(createOAuthAuthorization).mockImplementation(
    () =>
      new Promise((resolve) => {
        resolveState = resolve
      })
  )
  const view = renderHarness()
  act(() => solve?.('fixture-proof'))
  await userEvent.setup().click(screen.getByRole('button', { name: 'OAuth' }))
  const signal = vi.mocked(createOAuthAuthorization).mock.calls[0][3]
  expect(signal?.aborted).toBe(false)
  view.unmount()
  expect(signal?.aborted).toBe(true)
  await act(async () =>
    resolveState?.({
      state: 'late-state',
      authorizationUrl: 'https://oauth.example/late',
    })
  )
  expect(logout).not.toHaveBeenCalled()
  expect(window.open).not.toHaveBeenCalled()
})

it('does not redirect when the login page closes during sign-out', async () => {
  let resolveLogout:
    | ((value: { success: boolean; message: string }) => void)
    | undefined
  vi.mocked(logout).mockImplementation(
    () =>
      new Promise((resolve) => {
        resolveLogout = resolve
      })
  )
  const view = renderHarness()
  act(() => solve?.('fixture-proof'))
  await userEvent.setup().click(screen.getByRole('button', { name: 'OAuth' }))
  await waitFor(() => expect(logout).toHaveBeenCalledOnce())
  view.unmount()
  await act(async () => resolveLogout?.({ success: true, message: '' }))
  expect(window.open).not.toHaveBeenCalled()
})

it.each(['state', 'logout'])(
  'preserves a replacement session during pending OAuth %s',
  async (stage) => {
    let resolveState:
      | ((value: { state: string; authorizationUrl: string }) => void)
      | undefined
    let resolveLogout:
      | ((value: { success: boolean; message: string }) => void)
      | undefined
    if (stage === 'state') {
      vi.mocked(createOAuthAuthorization).mockImplementation(
        () =>
          new Promise((resolve) => {
            resolveState = resolve
          })
      )
    } else {
      vi.mocked(logout).mockImplementation(
        () =>
          new Promise((resolve) => {
            resolveLogout = resolve
          })
      )
    }
    renderHarness()
    act(() => solve?.('fixture-proof'))
    await userEvent.setup().click(screen.getByRole('button', { name: 'OAuth' }))
    act(() =>
      useAuthStore
        .getState()
        .auth.setUser({ id: 42, username: 'new-session', role: 1 })
    )
    await act(async () => {
      resolveState?.({
        state: 'late-state',
        authorizationUrl: 'https://oauth.example/late',
      })
      resolveLogout?.({ success: true, message: '' })
    })
    if (stage === 'state') expect(logout).not.toHaveBeenCalled()
    else expect(logout).toHaveBeenCalledExactlyOnceWith(false)
    expect(window.open).not.toHaveBeenCalled()
    expect(useAuthStore.getState().auth.user?.id).toBe(42)
  }
)
