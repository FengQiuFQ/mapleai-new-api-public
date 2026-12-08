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
import { act, fireEvent, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { CryptoChainAdminSection } from '../crypto-chain-admin-section'
import {
  completeChainVerification,
  mockChainAPI,
  renderChainUI,
  snapshotFixture,
} from './fixtures'

beforeEach(() =>
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'fixture-root', role: ROLE.SUPER_ADMIN })
)
afterEach(() => {
  vi.restoreAllMocks()
  useAuthStore.getState().auth.setUser(null)
  localStorage.clear()
  sessionStorage.clear()
})

it.each(['unmount', 'account-change'] as const)(
  'discards a late prepare after %s without starting hidden verification',
  async (reason) => {
    const { post, get } = mockChainAPI()
    const original = post.getMockImplementation()
    if (!original) throw new Error('Missing fixture transport')
    let release: (() => void) | undefined
    const prepared = new Promise<void>((resolve) => {
      release = resolve
    })
    post.mockImplementation(async (...args) => {
      if (args[0] === '/api/admin/crypto-chain/prepare') await prepared
      return original(...args)
    })
    const view = renderChainUI(<CryptoChainAdminSection />)
    await userEvent.click(
      await screen.findByRole('button', { name: 'Save chain configuration' })
    )
    await waitFor(() => expect(post).toHaveBeenCalled())
    if (reason === 'unmount') {
      view.unmount()
    } else {
      act(() =>
        useAuthStore.getState().auth.setUser({
          id: 9,
          username: 'other-root',
          role: ROLE.SUPER_ADMIN,
        })
      )
    }
    await act(async () => {
      release?.()
      await prepared
    })
    expect(get.mock.calls.some(([url]) => url.startsWith('/api/verify'))).toBe(
      false
    )
    expect(
      post.mock.calls.some(
        ([url]) => url === '/api/admin/crypto-chain/operation'
      )
    ).toBe(false)
    expect(
      screen.queryByLabelText('Authenticator code or backup code')
    ).not.toBeInTheDocument()
    expect(view.client.getMutationCache().getAll()).toEqual([])
  }
)

it('discards a late verification result after switching accounts', async () => {
  const { post } = mockChainAPI()
  const original = post.getMockImplementation()
  if (!original) throw new Error('Missing fixture transport')
  let release: (() => void) | undefined
  const verified = new Promise<void>((resolve) => {
    release = resolve
  })
  post.mockImplementation(async (...args) => {
    if (args[0] === '/api/verify') await verified
    return original(...args)
  })
  renderChainUI(<CryptoChainAdminSection />)
  await userEvent.click(
    await screen.findByRole('button', { name: 'Save chain configuration' })
  )
  await completeChainVerification()
  act(() =>
    useAuthStore
      .getState()
      .auth.setUser({ id: 9, username: 'other-root', role: ROLE.SUPER_ADMIN })
  )
  await act(async () => {
    release?.()
    await verified
  })
  expect(
    post.mock.calls.some(([url]) => url === '/api/admin/crypto-chain/operation')
  ).toBe(false)
})

it('does not request wallet administration data for an ordinary administrator', () => {
  useAuthStore
    .getState()
    .auth.setUser({ id: 2, username: 'fixture-admin', role: ROLE.ADMIN })
  const { get } = mockChainAPI()
  renderChainUI(<CryptoChainAdminSection />)
  expect(
    screen.getByText('Only super administrators can manage chain wallets.')
  ).toBeVisible()
  expect(get).not.toHaveBeenCalled()
})

it('saves structured chain configuration only after prepare and a new security proof', async () => {
  const { post } = mockChainAPI()
  const { client } = renderChainUI(<CryptoChainAdminSection />)
  await userEvent.click(
    await screen.findByRole('button', { name: 'Save chain configuration' })
  )
  expect(post.mock.calls.map((call) => call[0])).toEqual([
    '/api/admin/crypto-chain/prepare',
  ])
  await completeChainVerification()
  await waitFor(() =>
    expect(post.mock.calls.map((call) => call[0])).toEqual([
      '/api/admin/crypto-chain/prepare',
      '/api/verify',
      '/api/admin/crypto-chain/operation',
    ])
  )
  expect(post).toHaveBeenLastCalledWith(
    '/api/admin/crypto-chain/operation',
    expect.objectContaining({
      action: 'configure',
      revision: 3,
      config: expect.objectContaining({
        chains: [
          expect.objectContaining({
            rpc: [],
            max_daily_gas_wei: '100000000000000000',
          }),
        ],
      }),
    }),
    expect.objectContaining({
      singleUseAuthorization: true,
      headers: { 'X-Security-Proof': 'fixture-one-use-proof' },
    })
  )
  expect(client.getMutationCache().getAll()).toEqual([])
})

it('blocks invalid gas limits before requesting authorization', async () => {
  const { post } = mockChainAPI()
  renderChainUI(<CryptoChainAdminSection />)
  fireEvent.change(await screen.findByLabelText('Daily gas budget (wei)'), {
    target: { value: '' },
  })
  await userEvent.click(
    screen.getByRole('button', { name: 'Save chain configuration' })
  )
  expect(
    await screen.findByText('Enter a positive integer in wei')
  ).toBeVisible()
  expect(post).not.toHaveBeenCalled()
})

it('keeps wallet mnemonic drafts after cancelling security verification without caching them', async () => {
  const snapshot = structuredClone(snapshotFixture)
  snapshot.vault = { revision: 0, initialized: false, unlocked: false }
  const { post } = mockChainAPI({ snapshot })
  const { client } = renderChainUI(<CryptoChainAdminSection />)
  await userEvent.click(
    await screen.findByRole('button', { name: 'Import wallets' })
  )
  await userEvent.type(
    screen.getByLabelText('Deposit wallet mnemonic'),
    'deposit fixture mnemonic'
  )
  await userEvent.type(
    screen.getByLabelText('Gas wallet mnemonic'),
    'hot fixture mnemonic'
  )
  await userEvent.click(
    screen.getByRole('button', { name: 'Verify and continue' })
  )
  await screen.findByLabelText('Authenticator code or backup code')
  await userEvent.click(screen.getByRole('button', { name: 'Cancel' }))
  expect(await screen.findByLabelText('Deposit wallet mnemonic')).toHaveValue(
    'deposit fixture mnemonic'
  )
  expect(screen.getByLabelText('Gas wallet mnemonic')).toHaveValue(
    'hot fixture mnemonic'
  )
  expect(
    post.mock.calls.some(
      (call) => call[0] === '/api/admin/crypto-chain/operation'
    )
  ).toBe(false)
  const cached = JSON.stringify(
    client
      .getQueryCache()
      .getAll()
      .map((query) => query.state.data)
  )
  expect(cached).not.toContain('fixture mnemonic')
  expect(client.getMutationCache().getAll()).toEqual([])
})

it('displays recovery shares once and clears them on close without persisting secrets', async () => {
  const snapshot = structuredClone(snapshotFixture)
  snapshot.vault = { revision: 0, initialized: false, unlocked: false }
  const { post } = mockChainAPI({
    snapshot,
    operation: () => ({
      recovery_shares: ['fixture-share-alpha', 'fixture-share-beta'],
    }),
  })
  const { client } = renderChainUI(<CryptoChainAdminSection />)
  await userEvent.click(
    await screen.findByRole('button', { name: 'Import wallets' })
  )
  await userEvent.type(
    screen.getByLabelText('Deposit wallet mnemonic'),
    'deposit fixture mnemonic'
  )
  await userEvent.type(
    screen.getByLabelText('Gas wallet mnemonic'),
    'hot fixture mnemonic'
  )
  await userEvent.click(
    screen.getByRole('button', { name: 'Verify and continue' })
  )
  await completeChainVerification()
  expect(await screen.findByText('fixture-share-alpha')).toBeVisible()
  expect(screen.getByText('fixture-share-beta')).toBeVisible()
  expect(post).toHaveBeenLastCalledWith(
    '/api/admin/crypto-chain/operation',
    expect.objectContaining({ action: 'wallet_import', revision: 0 }),
    expect.objectContaining({ singleUseAuthorization: true })
  )
  await userEvent.click(
    screen.getByRole('button', { name: 'I saved the recovery shares' })
  )
  await waitFor(() =>
    expect(screen.queryByText('fixture-share-alpha')).not.toBeInTheDocument()
  )
  const cached = JSON.stringify(
    client
      .getQueryCache()
      .getAll()
      .map((query) => query.state.data)
  )
  expect(cached).not.toContain('fixture-share')
  expect(cached).not.toContain('fixture mnemonic')
  expect(client.getMutationCache().getAll()).toEqual([])
  expect(localStorage.length).toBe(0)
  expect(sessionStorage.length).toBe(0)
})

it('refuses a stale vault revision before preparing an operation', async () => {
  const snapshot = structuredClone(snapshotFixture)
  snapshot.vault.unlocked = false
  const mock = mockChainAPI({ snapshot })
  renderChainUI(<CryptoChainAdminSection />)
  await userEvent.click(
    await screen.findByRole('button', { name: 'Unlock vault' })
  )
  await userEvent.type(
    screen.getByLabelText('Recovery share'),
    'fixture-share-alpha'
  )
  mock.state.snapshot = {
    ...mock.state.snapshot,
    vault: { ...mock.state.snapshot.vault, revision: 5 },
  }
  await userEvent.click(
    screen.getByRole('button', { name: 'Verify and continue' })
  )
  await waitFor(() =>
    expect(
      mock.get.mock.calls.filter(
        (call) => call[0] === '/api/admin/crypto-chain/config'
      ).length
    ).toBeGreaterThan(1)
  )
  await waitFor(() =>
    expect(
      screen.getByRole('button', { name: 'Verify and continue' })
    ).toBeEnabled()
  )
  expect(mock.post).not.toHaveBeenCalled()
})
