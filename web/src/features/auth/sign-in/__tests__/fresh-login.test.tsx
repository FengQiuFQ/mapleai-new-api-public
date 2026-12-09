/* Copyright (C) 2023-2026 QuantumNous. AGPL-3.0-or-later. */
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { act, cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { AxiosError, type InternalAxiosRequestConfig } from 'axios'
import { toast } from 'sonner'
import { afterEach, expect, it, vi } from 'vitest'

import { applyAuthBundle, clearAuthentication } from '@/lib/auth-session'
import { api } from '@/lib/http-client'
import { STATUS_QUERY_KEY } from '@/lib/status-query'
import { useAuthStore, type AuthBundle } from '@/stores/auth-store'

import { OtpForm } from '../../otp/components/otp-form'
import { UserAuthForm } from '../components/user-auth-form'

const originalAdapter = api.defaults.adapter
const bundle: AuthBundle = {
  access_token: 'new-login-access',
  token_type: 'Bearer',
  access_expires_at: 2_000_000_000,
  user: { id: 2, username: 'current-user', role: 1 },
  session: {
    sid: 'new-login-session',
    current: true,
    login_method: 'password',
    ip: '',
    user_agent: '',
    created_at: 1,
    last_active_at: 1,
    expires_at: 2_000_000_000,
  },
}

afterEach(() => {
  cleanup()
  api.defaults.adapter = originalAdapter
  useAuthStore.getState().auth.reset()
  vi.restoreAllMocks()
})

function renderSignIn() {
  vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  client.setQueryData(STATUS_QUERY_KEY, {})
  const root = createRootRoute()
  const signIn = createRoute({
    getParentRoute: () => root,
    path: '/sign-in',
    component: () => <UserAuthForm redirectTo='/dashboard' />,
  })
  const dashboard = createRoute({
    getParentRoute: () => root,
    path: '/dashboard',
    component: () => <div>Signed-in destination</div>,
  })
  const otp = createRoute({
    getParentRoute: () => root,
    path: '/otp',
    component: OtpForm,
  })
  const router = createRouter({
    routeTree: root.addChildren([signIn, dashboard, otp]),
    history: createMemoryHistory({ initialEntries: ['/sign-in'] }),
  })
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  return router
}

it.each([
  { mfa: false, rejectFirst: true },
  { mfa: true, rejectFirst: true },
  { mfa: false, rejectFirst: false },
])(
  'finishes explicit login from an expired session (MFA: $mfa, rejected first: $rejectFirst)',
  async ({ mfa, rejectFirst }) => {
    applyAuthBundle(
      {
        ...bundle,
        access_token: 'expired-access',
        access_expires_at: 1,
        session: { ...bundle.session, sid: 'expired-session' },
      },
      false
    )
    const notify = vi.spyOn(toast, 'error').mockReturnValue('error')
    const loginRequests: Array<{ authorization: unknown; body: unknown }> = []
    api.defaults.adapter = async (config: InternalAxiosRequestConfig) => {
      if (config.url === '/api/user/login') {
        loginRequests.push({
          authorization: config.headers.get('Authorization'),
          body: JSON.parse(config.data),
        })
        if (rejectFirst && loginRequests.length === 1) {
          throw new AxiosError(
            'HTTP 401',
            'ERR_BAD_REQUEST',
            config,
            undefined,
            {
              data: {
                success: false,
                code: 'AUTH_INVALID_CREDENTIALS',
                message:
                  'Username or password is incorrect, or user has been banned',
              },
              status: 401,
              statusText: 'Unauthorized',
              headers: {},
              config,
            }
          )
        }
        return {
          data: {
            success: true,
            data: mfa
              ? {
                  require_verification: true,
                  flow_token: 'fresh-mfa-flow',
                  expires_at: Math.floor(Date.now() / 1000) + 300,
                  methods: [{ method: '2fa', available: true }],
                }
              : bundle,
          },
          status: 200,
          statusText: 'OK',
          headers: {},
          config,
        }
      }
      if (config.url === '/api/user/login/verify') {
        return {
          data: { success: true, data: bundle },
          status: 200,
          statusText: 'OK',
          headers: {},
          config,
        }
      }
      throw new Error('Unexpected endpoint')
    }
    const router = renderSignIn()
    const user = userEvent.setup()
    await user.type(
      await screen.findByLabelText('Username or Email'),
      'current-user'
    )
    if (rejectFirst) {
      await user.type(screen.getByLabelText('Password'), 'incorrect-password')
      await user.click(screen.getByRole('button', { name: 'Sign in' }))
      await waitFor(() =>
        expect(screen.getByRole('button', { name: 'Sign in' })).toBeEnabled()
      )
      expect(useAuthStore.getState().auth.session).toBeNull()
      expect(loginRequests[0]).toEqual({
        authorization: undefined,
        body: { username: 'current-user', password: 'incorrect-password' },
      })
      expect(notify.mock.calls.map(([message]) => message)).not.toContain(
        'Session expired!'
      )
      await user.clear(screen.getByLabelText('Password'))
    }
    await user.type(screen.getByLabelText('Password'), 'correct-password')
    await user.click(screen.getByRole('button', { name: 'Sign in' }))
    if (mfa) {
      const code = await screen.findByLabelText(
        'Authenticator code or backup code'
      )
      expect(useAuthStore.getState().auth.user).toBeNull()
      await user.type(code, '123456')
      await user.click(screen.getByRole('button', { name: 'Verify' }))
    }
    await waitFor(() =>
      expect(router.state.location.pathname).toBe('/dashboard')
    )
    expect(useAuthStore.getState().auth.session?.sid).toBe(bundle.session.sid)
    expect(loginRequests.at(-1)).toEqual({
      authorization: undefined,
      body: { username: 'current-user', password: 'correct-password' },
    })
  }
)

it.each(['sign out', 'another login'])(
  'ignores a pending credential response after %s supersedes it',
  async (change) => {
    let finish!: () => void
    let submitted!: () => void
    const dispatched = new Promise<void>((resolve) => {
      submitted = resolve
    })
    api.defaults.adapter = (config) =>
      new Promise((resolve) => {
        finish = () =>
          resolve({
            data: { success: true, data: bundle },
            status: 200,
            statusText: 'OK',
            headers: {},
            config,
          })
        submitted()
      })
    const router = renderSignIn()
    const user = userEvent.setup()
    await user.type(
      await screen.findByLabelText('Username or Email'),
      'current-user'
    )
    await user.type(screen.getByLabelText('Password'), 'correct-password')
    await user.click(screen.getByRole('button', { name: 'Sign in' }))
    await dispatched
    await act(async () => {
      if (change === 'sign out') {
        clearAuthentication(false)
      } else {
        applyAuthBundle(
          { ...bundle, session: { ...bundle.session, sid: 'another-session' } },
          false
        )
      }
      finish()
    })
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Sign in' })).toBeEnabled()
    )
    expect(router.state.location.pathname).toBe('/sign-in')
    expect(useAuthStore.getState().auth.session?.sid).toBe(
      change === 'sign out' ? undefined : 'another-session'
    )
  }
)
