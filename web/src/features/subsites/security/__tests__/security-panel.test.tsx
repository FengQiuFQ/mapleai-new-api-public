import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { SubsiteSecurityPanel } from '..'
import type { SubsiteAction } from '../../api'
import { securitySecretUpdate } from '../secret-update'

const configuration = {
  revision: 4,
  captcha: {
    mode: 'custom',
    provider: 'turnstile',
    site_key: 'public-site-key',
    secret_configured: true,
    region: 'cn',
  },
  smtp: {
    mode: 'inherit_platform',
    provider: 'resend',
    host: '',
    port: 587,
    username: '',
    from_email: '',
    from_name: '',
    start_tls: true,
    ssl: false,
    email_verification_enabled: true,
    password_configured: false,
  },
  oauth: {},
  admin_disabled_captcha: false,
  admin_disabled_smtp: false,
  admin_disabled_oauth: false,
}

function renderPanel(
  onAction = vi.fn<(action: SubsiteAction) => Promise<boolean>>(
    async () => true
  )
) {
  const read = vi
    .spyOn(api, 'get')
    .mockResolvedValue({ data: { success: true, data: configuration } })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  const view = render(
    <QueryClientProvider client={client}>
      <SubsiteSecurityPanel siteId={7} onAction={onAction} />
    </QueryClientProvider>
  )
  return { ...view, client, read, onAction }
}

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  useAuthStore.getState().auth.reset()
})

it('preserves an existing credential unless replacement or clearing is explicit', () => {
  expect(
    securitySecretUpdate(
      { secret_action: 'keep', new_secret: 'unused' },
      'password'
    )
  ).toEqual({})
  expect(
    securitySecretUpdate(
      { secret_action: 'replace', new_secret: 'replacement' },
      'password'
    )
  ).toEqual({ password: 'replacement' })
  expect(
    securitySecretUpdate({ secret_action: 'clear', new_secret: '' }, 'password')
  ).toEqual({ password: '' })
})

it('edits tenant captcha with write-only credentials and keeps them out of query and mutation caches', async () => {
  const user = userEvent.setup()
  const view = renderPanel()
  await user.click(
    (await screen.findAllByRole('button', { name: 'Configure' }))[0]
  )
  await user.selectOptions(screen.getByLabelText('Provider'), 'tencent')
  await user.type(screen.getByLabelText('Tencent Captcha app ID'), '123456789')
  await user.type(
    screen.getByLabelText('Tencent app secret key'),
    'fixture-private-app-secret'
  )
  await user.type(
    screen.getByLabelText('Tencent Cloud secret ID'),
    'fixture-private-cloud-id'
  )
  await user.type(
    screen.getByLabelText('Tencent Cloud secret key'),
    'fixture-private-cloud-key'
  )
  await user.click(screen.getByRole('button', { name: 'Save changes' }))
  await waitFor(() => expect(view.onAction).toHaveBeenCalledOnce())
  expect(view.onAction.mock.calls[0][0]).toMatchObject({
    body: {
      revision: 4,
      captcha: {
        provider: 'tencent',
        app_id: '123456789',
        external_secrets: {
          tencent_app_secret_key: 'fixture-private-app-secret',
          tencent_cloud_secret_id: 'fixture-private-cloud-id',
          tencent_cloud_secret_key: 'fixture-private-cloud-key',
        },
      },
    },
    authorization: { subsite_id: 7, action: 'security_update', revision: 4 },
  })
  expect(view.client.getMutationCache().getAll()).toHaveLength(0)
  expect(
    JSON.stringify(
      view.client
        .getQueryCache()
        .getAll()
        .map((query) => query.state.data)
    )
  ).not.toContain('fixture-private')
})

it('retires a late security save after unmount without refetching or reopening its form', async () => {
  let settle!: (value: boolean) => void
  const onAction = vi.fn<(action: SubsiteAction) => Promise<boolean>>(
    () =>
      new Promise<boolean>((resolve) => {
        settle = resolve
      })
  )
  const user = userEvent.setup()
  const view = renderPanel(onAction)
  await user.click(
    (await screen.findAllByRole('button', { name: 'Configure' }))[0]
  )
  await user.click(screen.getByRole('button', { name: 'Save changes' }))
  await waitFor(() => expect(onAction).toHaveBeenCalledOnce())
  const readsBefore = view.read.mock.calls.length
  view.unmount()
  settle(true)
  await Promise.resolve()
  expect(view.read).toHaveBeenCalledTimes(readsBefore)
})
