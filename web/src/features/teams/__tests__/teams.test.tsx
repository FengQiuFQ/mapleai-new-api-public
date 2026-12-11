import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  act,
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'
import {
  useSystemConfigStore,
  DEFAULT_CURRENCY_CONFIG,
} from '@/stores/system-config-store'

import { Teams } from '../index'

const verification = vi.hoisted(() => ({
  cancel: vi.fn(),
  requestVerification: vi.fn(async () => ({
    proof_token: 'team-operation-proof',
  })),
}))

vi.mock('@/features/auth/secure-verification', async (importOriginal) => ({
  ...(await importOriginal<
    typeof import('@/features/auth/secure-verification')
  >()),
  useSecureVerification: () => ({
    ...verification,
    isActive: false,
    dialogProps: {},
  }),
  SecureVerificationDialog: () => null,
}))

const baseTeam = {
  id: 7,
  subsite_id: 0,
  name: 'Research',
  description: '',
  owner_id: 1,
  status: 'active',
  quota: 500,
  reserved_quota: 0,
  used_quota: 90,
  max_members: 20,
  max_keys: 50,
  allow_member_keys: true,
  daily_limit: 0,
  monthly_limit: 0,
}

function renderTeams(
  role: 'owner' | 'admin' | 'member' = 'owner',
  overrides: Record<string, unknown> = {}
) {
  vi.spyOn(api, 'get').mockImplementation(async (url: string) => {
    const responses: Record<string, unknown> = {
      '/api/team': [baseTeam],
      '/api/user/self/groups': {
        research: { label: 'Research', desc: 'Research models', ratio: 1 },
      },
      '/api/team/7/members': [
        {
          id: 1,
          user_id: 1,
          role,
          status: 'active',
          quota_limit: 0,
          used_quota: 90,
          reserved_quota: 0,
        },
      ],
      '/api/team/7/keys': [],
      '/api/team/7/wallet/ledger': [],
      '/api/team/7/invitations': [],
      '/api/team/invitations/mine': [],
      '/api/team/7/usage': {
        items: [],
        summary: {
          requests: 0,
          quota: 0,
          input_tokens: 0,
          output_tokens: 0,
          cache_tokens: 0,
        },
      },
      ...overrides,
    }
    if (url.includes('/wallet/ledger?ref_id=')) {
      return { data: { success: true, data: [] } }
    }
    if (!(url in responses)) throw new Error(`Unexpected GET ${url}`)
    return { data: { success: true, data: responses[url] } }
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  const view = render(
    <QueryClientProvider client={client}>
      <Teams />
    </QueryClientProvider>
  )
  return { ...view, client }
}

async function openWorkspace() {
  await userEvent.click(
    await screen.findByRole('button', { name: 'Open Research workspace' })
  )
}

beforeEach(() => {
  window.sessionStorage.clear()
  useSystemConfigStore.getState().setConfig({
    currency: { ...DEFAULT_CURRENCY_CONFIG, displayInCurrency: false },
  })
  verification.requestVerification.mockResolvedValue({
    proof_token: 'team-operation-proof',
  })
  const auth = useAuthStore.getState().auth
  useAuthStore.setState({
    auth: {
      ...auth,
      user: { id: 1, username: 'alice', role: 1 },
      session: {
        sid: `team-session-${crypto.randomUUID()}`,
        current: true,
        login_method: 'password',
        ip: '',
        user_agent: '',
        created_at: 1,
        last_active_at: 1,
        expires_at: 9999999999,
      },
    },
  })
})

it.each(['session', 'role', 'subsite'] as const)(
  'retires a pending team proof on a %s change',
  async (change) => {
    let resolveProof!: (value: { proof_token: string }) => void
    verification.requestVerification.mockReturnValueOnce(
      new Promise((resolve) => {
        resolveProof = resolve
      })
    )
    const user = userEvent.setup()
    const write = vi.spyOn(api, 'request')
    renderTeams()
    await openWorkspace()
    await user.click(await screen.findByRole('tab', { name: 'API keys' }))
    await user.click(screen.getByRole('button', { name: 'Create API key' }))
    await user.type(screen.getByLabelText('Name'), 'Retired key')
    await user.click(screen.getByRole('button', { name: 'Create API key' }))
    await waitFor(() =>
      expect(verification.requestVerification).toHaveBeenCalled()
    )
    await act(async () => {
      const auth = useAuthStore.getState().auth
      if (!auth.user || !auth.session) {
        throw new Error('Missing fixture identity')
      }
      useAuthStore.setState({
        auth: {
          ...auth,
          session: {
            ...auth.session,
            sid: change === 'session' ? 'next-session' : auth.session.sid,
          },
          user: {
            ...auth.user,
            role: change === 'role' ? 10 : auth.user.role,
            subsite_id: change === 'subsite' ? 2 : auth.user.subsite_id,
          },
        },
      })
      resolveProof({ proof_token: 'retired-proof' })
    })
    expect(write).not.toHaveBeenCalled()
    expect(verification.cancel).toHaveBeenCalled()
  }
)

it('keeps a one-time team key out of mutation and query caches', async () => {
  const user = userEvent.setup()
  vi.spyOn(api, 'request').mockResolvedValue({
    data: { success: true, data: { key: 'once-only-fixture-key' } },
  })
  const view = renderTeams()
  await openWorkspace()
  await user.click(await screen.findByRole('tab', { name: 'API keys' }))
  await user.click(screen.getByRole('button', { name: 'Create API key' }))
  await user.type(screen.getByLabelText('Name'), 'One-time key')
  await user.click(screen.getByRole('button', { name: 'Create API key' }))
  await screen.findByText('sk-once-only-fixture-key')
  expect(view.client.getMutationCache().getAll()).toEqual([])
  expect(
    JSON.stringify(
      view.client
        .getQueryCache()
        .getAll()
        .map((query) => query.state.data)
    )
  ).not.toContain('once-only-fixture-key')
  await act(async () => {
    const auth = useAuthStore.getState().auth
    if (!auth.session) throw new Error('Missing fixture session')
    useAuthStore.setState({
      auth: { ...auth, session: { ...auth.session, sid: 'next-session' } },
    })
  })
  expect(screen.queryByText('sk-once-only-fixture-key')).not.toBeInTheDocument()
})

it('coordinates an unknown team transfer by its original reference without another write', async () => {
  const user = userEvent.setup()
  const write = vi
    .spyOn(api, 'request')
    .mockRejectedValue(new Error('Fixture lost response'))
  renderTeams()
  await openWorkspace()
  await user.click(await screen.findByRole('tab', { name: 'Team wallet' }))
  await user.type(screen.getByLabelText('Amount'), '75')
  await user.click(screen.getByRole('button', { name: 'Deposit' }))
  const dialog = await screen.findByRole('alertdialog')
  await user.click(within(dialog).getByRole('button', { name: 'Continue' }))
  await screen.findByText(
    'The transfer result is unknown. Refresh its status before another submission.'
  )
  await waitFor(() =>
    expect(within(dialog).getByRole('button', { name: 'Cancel' })).toBeEnabled()
  )
  await user.click(within(dialog).getByRole('button', { name: 'Cancel' }))
  expect(screen.getByRole('button', { name: 'Deposit' })).toBeDisabled()
  const [request] = write.mock.calls[0]
  const refID = (request.data as { ref_id: string }).ref_id
  await waitFor(() =>
    expect(api.get).toHaveBeenCalledWith(
      `/api/team/7/wallet/ledger?ref_id=${refID}`,
      expect.objectContaining({ signal: expect.any(AbortSignal) })
    )
  )
  expect(write).toHaveBeenCalledTimes(1)
})
afterEach(() => {
  cleanup()
  useSystemConfigStore
    .getState()
    .setConfig({ currency: DEFAULT_CURRENCY_CONFIG })
  vi.restoreAllMocks()
  verification.requestVerification.mockClear()
  useAuthStore.getState().auth.reset()
})

it('opening an existing team reads real state without creating a team or transferring funds', async () => {
  const write = vi.spyOn(api, 'request')
  renderTeams()
  await openWorkspace()
  expect(await screen.findByText('Research')).toBeInTheDocument()
  await screen.findByRole('tab', { name: 'Team wallet' })
  expect(write).not.toHaveBeenCalled()
  expect(verification.requestVerification).not.toHaveBeenCalled()
})

it('editing a team key binds and preserves all routing and restriction fields', async () => {
  const user = userEvent.setup()
  const write = vi
    .spyOn(api, 'request')
    .mockResolvedValue({ data: { success: true, data: true } })
  const key = {
    id: 90,
    user_id: 1,
    key: 'sk-masked',
    name: 'Scoped automation',
    status: 2,
    expired_time: 1900000000,
    remain_quota: 700,
    unlimited_quota: false,
    group: 'auto',
    auto_groups: ['research', 'backup'],
    cross_group_retry: true,
    model_limits_enabled: true,
    model_limits: 'model-a,model-b',
    allow_ips: '127.0.0.1',
    admission: {
      concurrency_limit: 3,
      queue_max_waiting: 4,
      queue_timeout_seconds: 5,
      requests_per_minute: 90,
      quota_5h: 1234567,
      quota_1d: 2345678,
      quota_7d: 3456789,
      ip_blacklist: '192.0.2.10',
      auto_block_datacenter_ips: true,
    },
  }
  renderTeams('owner', { '/api/team/7/keys': [key] })
  await openWorkspace()
  await user.click(await screen.findByRole('tab', { name: 'API keys' }))
  await user.click(screen.getByRole('button', { name: 'Edit' }))
  await user.clear(screen.getByLabelText('Name'))
  await user.type(screen.getByLabelText('Name'), 'Renamed automation')
  await user.click(screen.getByRole('button', { name: 'Save changes' }))
  const { id: _id, user_id: _userID, key: _secret, ...grant } = key
  grant.name = 'Renamed automation'
  await waitFor(() =>
    expect(write).toHaveBeenCalledWith(
      expect.objectContaining({
        method: 'put',
        url: '/api/team/7/keys/90',
        data: grant,
        headers: { 'X-Security-Proof': 'team-operation-proof' },
        singleUseAuthorization: true,
      })
    )
  )
  expect(verification.requestVerification).toHaveBeenCalledWith({
    scope: 'team.key',
    context: { team_id: 7, action: 'update', token_id: 90, grant },
  })
})

it('owner settings submit the real team policy and limits together', async () => {
  const user = userEvent.setup()
  const write = vi
    .spyOn(api, 'request')
    .mockResolvedValue({ data: { success: true, data: baseTeam } })
  renderTeams()
  await openWorkspace()
  await user.click(await screen.findByRole('tab', { name: 'Settings' }))
  await user.clear(screen.getByLabelText('Team name'))
  await user.type(screen.getByLabelText('Team name'), 'Applied research')
  await user.clear(screen.getByLabelText('Member limit'))
  await user.type(screen.getByLabelText('Member limit'), '12')
  await user.selectOptions(
    screen.getByLabelText('Members can create API keys'),
    'disabled'
  )
  await user.click(screen.getByRole('button', { name: 'Save changes' }))
  await waitFor(() =>
    expect(write).toHaveBeenCalledWith(
      expect.objectContaining({
        method: 'patch',
        url: '/api/team/7',
        data: {
          name: 'Applied research',
          description: '',
          max_members: 12,
          max_keys: 50,
          daily_limit: 0,
          monthly_limit: 0,
          allow_member_keys: false,
          status: 'active',
        },
      })
    )
  )
})

it('a team admin receives controls only for regular members', async () => {
  renderTeams('admin', {
    '/api/team/7/members': [
      {
        id: 1,
        user_id: 1,
        role: 'admin',
        status: 'active',
        quota_limit: 0,
        used_quota: 0,
        reserved_quota: 0,
      },
      {
        id: 2,
        user_id: 2,
        role: 'admin',
        status: 'active',
        quota_limit: 0,
        used_quota: 0,
        reserved_quota: 0,
      },
      {
        id: 3,
        user_id: 3,
        role: 'member',
        status: 'active',
        quota_limit: 0,
        used_quota: 0,
        reserved_quota: 0,
      },
    ],
  })
  await openWorkspace()
  await screen.findByRole('tab', { name: 'Team wallet' })
  expect(screen.getAllByRole('button', { name: 'Suspend' })).toHaveLength(1)
  expect(screen.getAllByRole('button', { name: 'Remove' })).toHaveLength(1)
  expect(
    screen.getAllByRole('spinbutton', { name: 'Quota limit' })
  ).toHaveLength(1)
})

it('a member sees their team and usage while owner wallet and settings controls remain absent', async () => {
  renderTeams('member')
  await openWorkspace()
  await screen.findByRole('tab', { name: 'Usage' })
  expect(
    screen.queryByRole('tab', { name: 'Team wallet' })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('tab', { name: 'Settings' })
  ).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Leave team' })).toBeInTheDocument()
})

it('a deposit waits for explicit confirmation and verification before any wallet write', async () => {
  const user = userEvent.setup()
  const write = vi.spyOn(api, 'request')
  renderTeams()
  await openWorkspace()
  await user.click(await screen.findByRole('tab', { name: 'Team wallet' }))
  await user.type(screen.getByLabelText('Amount'), '75')
  await user.click(screen.getByRole('button', { name: 'Deposit' }))
  const dialog = await screen.findByRole('alertdialog')
  expect(within(dialog).getByText('Confirm team operation')).toBeInTheDocument()
  expect(write).not.toHaveBeenCalled()
  await user.click(within(dialog).getByRole('button', { name: 'Cancel' }))
  await waitFor(() =>
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
  )
  expect(write).not.toHaveBeenCalled()
})

it('creating a team submits the entered name and renders only committed server state', async () => {
  const user = userEvent.setup()
  const write = vi.spyOn(api, 'request').mockResolvedValue({
    data: { success: true, data: { ...baseTeam, id: 8, name: 'Applied' } },
  })
  renderTeams()
  await user.click(await screen.findByRole('button', { name: 'Create team' }))
  const dialog = await screen.findByRole('dialog')
  await user.type(within(dialog).getByLabelText('Name'), 'Applied')
  await user.click(within(dialog).getByRole('button', { name: 'Create team' }))
  await waitFor(() =>
    expect(write).toHaveBeenCalledWith(
      expect.objectContaining({
        method: 'post',
        url: '/api/team',
        data: {
          name: 'Applied',
          description: '',
          max_members: 20,
          max_keys: 50,
          allow_member_keys: true,
        },
      })
    )
  )
})

it('lists teams before opening a workspace and returns to the list without writes', async () => {
  const user = userEvent.setup()
  const write = vi.spyOn(api, 'request')
  renderTeams()
  await screen.findByText('Research')
  expect(screen.queryByRole('tab', { name: 'Members' })).not.toBeInTheDocument()
  await user.click(
    screen.getByRole('button', { name: 'Open Research workspace' })
  )
  await screen.findByRole('tab', { name: 'Members' })
  await user.click(screen.getByRole('button', { name: 'All teams' }))
  await screen.findByRole('button', { name: 'Open Research workspace' })
  expect(screen.queryByRole('tab', { name: 'Members' })).not.toBeInTheDocument()
  expect(write).not.toHaveBeenCalled()
})

it('shows an empty team state and opens joining only in its dialog', async () => {
  const user = userEvent.setup()
  renderTeams('owner', { '/api/team': [] })
  await screen.findByText('No teams yet')
  expect(
    screen.queryByRole('combobox', { name: 'Team' })
  ).not.toBeInTheDocument()
  expect(screen.queryByLabelText('Invitation token')).not.toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Join team' }))
  const dialog = await screen.findByRole('dialog', { name: 'Join team' })
  expect(within(dialog).getByLabelText('Invitation token')).toBeVisible()
  const tokenField = within(dialog).getByLabelText('Invitation token')
  expect(tokenField.tagName).toBe('TEXTAREA')
  expect(tokenField).toHaveAttribute('rows', '3')
  expect(tokenField).toHaveClass('break-all', 'resize-none')
  expect(
    within(dialog).getByRole('button', { name: 'Join team' })
  ).toBeDisabled()
  await user.click(within(dialog).getByLabelText('Invitation token'))
  await user.paste('a'.repeat(64))
  expect(
    within(dialog).getByRole('button', { name: 'Join team' })
  ).toBeEnabled()
  await user.click(within(dialog).getByRole('button', { name: 'Cancel' }))
  await waitFor(() =>
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  )
  await user.click(screen.getByRole('button', { name: 'Join team' }))
  expect(await screen.findByLabelText('Invitation token')).toHaveValue('')
})

it('shows a named pending invitation and accepts it explicitly', async () => {
  const user = userEvent.setup()
  const write = vi
    .spyOn(api, 'request')
    .mockResolvedValue({ data: { success: true, data: true } })
  renderTeams('owner', {
    '/api/team': [],
    '/api/team/invitations/mine': [
      {
        id: 41,
        team_id: 19,
        team_name: 'Design group',
        invitee_id: 1,
        role: 'member',
        status: 'pending',
        used_count: 0,
        max_uses: 1,
        expires_time: 1900000000,
      },
    ],
  })
  await screen.findByText('Design group')
  expect(write).not.toHaveBeenCalled()
  await user.click(screen.getByRole('button', { name: 'Accept' }))
  await waitFor(() =>
    expect(write).toHaveBeenCalledWith(
      expect.objectContaining({
        method: 'post',
        url: '/api/team/invitations/41/accept',
      })
    )
  )
})

it('creates a reusable invitation using the selected lifetime and use limit', async () => {
  const user = userEvent.setup()
  const write = vi.spyOn(api, 'request').mockResolvedValue({
    data: { success: true, data: { token: 'a'.repeat(64) } },
  })
  const view = renderTeams()
  await openWorkspace()
  await user.click(await screen.findByRole('tab', { name: 'Invitations' }))
  await user.clear(screen.getByLabelText('Maximum uses'))
  await user.type(screen.getByLabelText('Maximum uses'), '5')
  await user.clear(screen.getByLabelText('Valid for (hours)'))
  await user.type(screen.getByLabelText('Valid for (hours)'), '24')
  await user.click(screen.getByRole('button', { name: 'Create invitation' }))
  await screen.findByText('a'.repeat(64))
  expect(write).toHaveBeenCalledWith(
    expect.objectContaining({
      method: 'post',
      url: '/api/team/7/invitations',
      data: { invitee_id: 0, role: 'member', max_uses: 5, ttl_hours: 24 },
    })
  )
  expect(
    JSON.stringify(
      view.client
        .getQueryCache()
        .getAll()
        .map((query) => query.state.data)
    )
  ).not.toContain('a'.repeat(64))
})

it.each([
  { display: 'USD' as const, rate: 1, amount: '1' },
  { display: 'CNY' as const, rate: 6.8, amount: '6.8' },
])(
  'converts a $display team deposit from its displayed currency into exact quota and proof',
  async ({ display, rate, amount }) => {
    useSystemConfigStore.getState().setConfig({
      currency: {
        ...DEFAULT_CURRENCY_CONFIG,
        quotaDisplayType: display,
        usdExchangeRate: rate,
      },
    })
    const user = userEvent.setup()
    const write = vi
      .spyOn(api, 'request')
      .mockResolvedValue({ data: { success: true, data: true } })
    renderTeams()
    await openWorkspace()
    await user.click(await screen.findByRole('tab', { name: 'Team wallet' }))
    await user.type(screen.getByLabelText('Amount'), amount)
    await user.click(screen.getByRole('button', { name: 'Deposit' }))
    const dialog = await screen.findByRole('alertdialog')
    await user.click(within(dialog).getByRole('button', { name: 'Continue' }))
    await waitFor(() =>
      expect(write).toHaveBeenCalledWith(
        expect.objectContaining({
          data: expect.objectContaining({ amount: 500000 }),
          headers: { 'X-Security-Proof': 'team-operation-proof' },
        })
      )
    )
    expect(verification.requestVerification).toHaveBeenCalledWith(
      expect.objectContaining({
        scope: 'team.wallet',
        context: expect.objectContaining({
          amount: 500000,
          action: 'deposit',
          team_id: 7,
        }),
      })
    )
  }
)
