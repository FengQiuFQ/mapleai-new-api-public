import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { UsersMutateDrawer } from '../users-mutate-drawer'
import { UsersPrimaryButtons } from '../users-primary-buttons'
import { UsersProvider } from '../users-provider'

const target = {
  id: 41,
  username: 'account',
  display_name: 'Existing',
  group: 'default',
  role: 1,
  status: 1,
  quota: 300,
  used_quota: 0,
  request_count: 0,
}
const channel = {
  models: ['gpt-6.3-astra', 'gpt-6.2-sol'],
  group: 'stable-route',
  label: 'Pro',
  ratio: 0.24,
  base: 0.24,
}
const catalog = {
  revision: 'prices1',
  channels: [channel],
  groups: { VIP: { 'stable-route': 0.22 }, staff: {}, default: {} },
  access: {
    VIP: { routes: ['stable-route'], models: null as string[] | null },
  },
  counts: { VIP: 1 },
}

function setup(
  rates: Record<string, number> = {},
  groups = false,
  client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  }),
  groupCatalog: typeof catalog = catalog
) {
  useAuthStore.getState().auth.setUser({ id: 1, role: 100, username: 'admin' })
  vi.spyOn(api, 'get').mockImplementation(async (url, config) => {
    if (url === '/api/user/pricing-groups') {
      return { data: { success: true, data: groupCatalog } }
    }
    if (url === '/api/group/?type=user') {
      return { data: { success: true, data: ['default', 'staff', 'VIP'] } }
    }
    if (url === '/api/authz/catalog') {
      return { data: { success: true, data: { resources: [], roles: [] } } }
    }
    const previewGroup = (
      config?.params as { routing_group?: string } | undefined
    )?.routing_group
    let regularRatio = 0.24
    if (previewGroup === 'staff') regularRatio = 0.18
    if (previewGroup === 'VIP') regularRatio = 0.22
    return {
      data: {
        success: true,
        data: target,
        personal_pricing: {
          revision: 'user1',
          membership: 'default',
          price_groups: { ...catalog.groups, default: {}, staff: {} },
          groups: [
            {
              ...channel,
              ratio: regularRatio,
            },
          ],
          rates,
        },
      },
    }
  })
  const put = vi
    .spyOn(api, 'put')
    .mockResolvedValue({ data: { success: true, data: catalog } })
  render(
    <QueryClientProvider client={client}>
      <UsersProvider>
        {groups ? (
          <UsersPrimaryButtons />
        ) : (
          <UsersMutateDrawer currentRow={target} open onOpenChange={() => {}} />
        )}
      </UsersProvider>
    </QueryClientProvider>
  )
  return put
}

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  useAuthStore.getState().auth.reset()
})

it('assigns one user group for access and pricing without replacing credentials', async () => {
  const put = setup()
  const user = userEvent.setup()
  await user.click(await screen.findByRole('combobox', { name: 'User Group' }))
  await user.click(await screen.findByRole('option', { name: 'VIP' }))
  expect(await screen.findByText('0.22x', { selector: 'strong' })).toBeVisible()
  expect(screen.getByText('0.24x', { selector: 'del' })).toBeVisible()
  await user.click(screen.getByRole('button', { name: 'Save changes' }))
  await waitFor(() =>
    expect(put).toHaveBeenCalledWith(
      '/api/user/',
      {
        id: 41,
        username: 'account',
        display_name: 'Existing',
        group: 'VIP',
        personal_pricing: { revision: 'user1', membership: 'VIP', rates: [] },
      },
      {}
    )
  )
})

it('rejects a non-discount and saves only the valid route and multiplier', async () => {
  const put = setup()
  const user = userEvent.setup()
  await user.click(await screen.findByRole('button', { name: 'Add group' }))
  await user.click(screen.getByRole('combobox', { name: 'Select a group' }))
  await user.click(await screen.findByRole('option', { name: 'Pro' }))
  const input = screen.getByRole('spinbutton', {
    name: 'Discounted multiplier',
  })
  fireEvent.change(input, { target: { value: '0.24' } })
  await user.click(screen.getByRole('button', { name: 'Save changes' }))
  expect(await screen.findByRole('alert')).toHaveTextContent(
    /positive multiplier/
  )
  expect(input).toHaveAttribute('aria-invalid', 'true')
  expect(input.getAttribute('aria-describedby')).toContain(
    screen.getByRole('alert').id
  )
  expect(put).not.toHaveBeenCalled()
  fireEvent.change(input, { target: { value: '0.21' } })
  await user.click(screen.getByRole('button', { name: 'Save changes' }))
  await waitFor(() =>
    expect(put).toHaveBeenCalledWith(
      '/api/user/',
      {
        id: 41,
        personal_pricing: {
          revision: 'user1',
          membership: 'default',
          rates: [{ group: 'stable-route', ratio: 0.21 }],
        },
      },
      {}
    )
  )
})

it('preserves a personal draft across route preview and can remove it', async () => {
  const put = setup({ 'stable-route': 0.2 })
  const user = userEvent.setup()
  expect(await screen.findByText('0.2x', { selector: 'strong' })).toBeVisible()
  await user.click(screen.getByRole('combobox', { name: 'User Group' }))
  await user.click(await screen.findByRole('option', { name: 'staff' }))
  expect(await screen.findByText('0.18x', { selector: 'strong' })).toBeVisible()
  expect(
    screen.getByRole('spinbutton', { name: 'Discounted multiplier' })
  ).toHaveValue(0.2)
  await user.click(screen.getByRole('button', { name: 'Remove group' }))
  await user.click(screen.getByRole('button', { name: 'Save changes' }))
  await waitFor(() =>
    expect(put).toHaveBeenCalledWith(
      '/api/user/',
      expect.objectContaining({
        id: 41,
        group: 'staff',
        personal_pricing: { revision: 'user1', membership: 'staff', rates: [] },
      }),
      {}
    )
  )
})

it('creates a separate customer group, and protects groups with members', async () => {
  const put = setup({}, true)
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'User Group' }))
  expect(
    await screen.findByRole('button', { name: 'Delete group' })
  ).toBeDisabled()
  await user.click(screen.getByRole('button', { name: 'Add user group' }))
  await user.type(screen.getByLabelText('User group name'), 'Partner')
  await user.click(screen.getByRole('switch', { name: 'Allow access: Pro' }))
  fireEvent.change(
    screen.getByRole('spinbutton', { name: 'Discounted multiplier: Pro' }),
    { target: { value: '0.21' } }
  )
  await user.click(screen.getByRole('button', { name: 'Save changes' }))
  await waitFor(() =>
    expect(put).toHaveBeenCalledWith('/api/user/pricing-groups', {
      name: 'Partner',
      action: 'create',
      revision: 'prices1',
      rates: [{ group: 'stable-route', ratio: 0.21 }],
      access: { routes: ['stable-route'], models: null },
    })
  )
})

it('opens with the refreshed price revision instead of a cached draft', async () => {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity } },
  })
  client.setQueryData(['admin-pricing-groups'], catalog)
  const put = setup({}, true, client, {
    ...catalog,
    revision: 'prices2',
    groups: { ...catalog.groups, VIP: { 'stable-route': 0.19 } },
  })
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'User Group' }))
  const input = await screen.findByRole('spinbutton', {
    name: 'Discounted multiplier: Pro',
  })
  expect(input).toHaveValue(0.19)
  await user.click(screen.getByRole('button', { name: 'Save changes' }))
  await waitFor(() =>
    expect(put).toHaveBeenCalledWith(
      '/api/user/pricing-groups',
      expect.objectContaining({ revision: 'prices2' })
    )
  )
})

it('allows removal and undo but not editing a retired route', async () => {
  const vip = { ...catalog.groups.VIP, retired: 0.16 }
  const put = setup({}, true, undefined, {
    ...catalog,
    groups: { ...catalog.groups, VIP: vip },
  })
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'User Group' }))
  const remove = await screen.findByRole('button', {
    name: 'Remove group: retired',
  })
  expect(screen.getAllByRole('spinbutton')).toHaveLength(1)
  await user.click(remove)
  await user.click(screen.getByRole('button', { name: 'Undo: retired' }))
  await user.click(
    screen.getByRole('button', { name: 'Remove group: retired' })
  )
  await user.click(screen.getByRole('button', { name: 'Save changes' }))
  await waitFor(() =>
    expect(put).toHaveBeenCalledWith(
      '/api/user/pricing-groups',
      expect.objectContaining({
        rates: [{ group: 'stable-route', ratio: 0.22 }],
      })
    )
  )
})

it('keeps the original price revision when the list refreshes during editing', async () => {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  const put = setup({}, true, client)
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'User Group' }))
  const input = await screen.findByRole('spinbutton', {
    name: 'Discounted multiplier: Pro',
  })
  fireEvent.change(input, { target: { value: '0.21' } })
  act(() => {
    client.setQueryData(['admin-pricing-groups'], {
      ...catalog,
      revision: 'prices2',
      groups: { ...catalog.groups, VIP: { 'stable-route': 0.19 } },
    })
  })
  expect(input).toHaveValue(0.21)
  await user.click(screen.getByRole('button', { name: 'Save changes' }))
  await waitFor(() =>
    expect(put).toHaveBeenCalledWith('/api/user/pricing-groups', {
      name: 'VIP',
      action: 'update',
      revision: 'prices1',
      rates: [{ group: 'stable-route', ratio: 0.21 }],
      access: { routes: ['stable-route'], models: null },
    })
  )
})

it('does not expose main-site pricing group management to a tenant administrator', () => {
  setup({}, true)
  act(() => {
    useAuthStore.getState().auth.setUser({
      id: 2,
      role: 10,
      username: 'tenant-admin',
      subsite_id: 7,
    })
  })
  expect(
    screen.queryByRole('button', { name: 'User Group' })
  ).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Add User' })).toBeVisible()
})

it('stores explicit model access separately from inherited all-model access', async () => {
  const put = setup({}, true)
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'User Group' }))
  await user.click(
    await screen.findByRole('switch', {
      name: 'All models in allowed channels',
    })
  )
  await user.click(
    screen.getByRole('combobox', { name: 'Select allowed models' })
  )
  await user.click(await screen.findByRole('option', { name: 'gpt-6.3-astra' }))
  await user.keyboard('{Escape}')
  await user.click(screen.getByRole('button', { name: 'Save changes' }))
  await waitFor(() =>
    expect(put).toHaveBeenCalledWith(
      '/api/user/pricing-groups',
      expect.objectContaining({
        name: 'VIP',
        access: { routes: ['stable-route'], models: ['gpt-6.3-astra'] },
      })
    )
  )
})
