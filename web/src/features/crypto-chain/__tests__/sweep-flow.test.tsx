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
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { CryptoChainAdminSection } from '../crypto-chain-admin-section'
import {
  allocatedAddress,
  completeChainVerification,
  mockChainAPI,
  renderChainUI,
  sweepFixture,
} from './fixtures'

beforeEach(() =>
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'fixture-root', role: ROLE.SUPER_ADMIN })
)
afterEach(() => {
  vi.restoreAllMocks()
  useAuthStore.getState().auth.setUser(null)
})

it('requires separate proofs for a dry run and an actual sweep', async () => {
  const { post } = mockChainAPI({
    addresses: [allocatedAddress],
    operation: (request) =>
      request.action === 'sweep'
        ? {
            ...sweepFixture,
            id: request.dry_run ? 0 : 21,
            state: request.dry_run ? 'dry_run' : 'broadcast',
          }
        : { ...sweepFixture, id: 21, state: 'swept' },
  })
  renderChainUI(<CryptoChainAdminSection />)
  await userEvent.click(
    await screen.findByRole('button', { name: 'Preview sweep' })
  )
  await userEvent.click(
    within(screen.getByRole('dialog')).getByRole('button', {
      name: 'Preview sweep',
    })
  )
  await completeChainVerification()
  const execute = await screen.findByRole('button', {
    name: 'Verify and execute sweep',
  })
  expect(screen.getByText(sweepFixture.raw)).toBeVisible()
  expect(
    post.mock.calls.filter(
      (call) => call[0] === '/api/admin/crypto-chain/operation'
    )
  ).toHaveLength(1)
  await userEvent.click(execute)
  await completeChainVerification()
  await waitFor(() =>
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  )
  const requests = post.mock.calls.filter(
    (call) => call[0] === '/api/admin/crypto-chain/operation'
  )
  expect(requests).toHaveLength(2)
  expect(requests[0]?.[1]).toMatchObject({
    action: 'sweep',
    address_id: 7,
    token: 'native',
    dry_run: true,
  })
  expect(requests[1]?.[1]).toMatchObject({
    action: 'sweep',
    address_id: 7,
    token: 'native',
    dry_run: false,
  })
  const authorizations = post.mock.calls.filter(
    (call) => call[0] === '/api/verify'
  )
  expect(authorizations).toHaveLength(2)
  expect(authorizations[0]?.[1]).toMatchObject({
    context: { digest: 'preview-digest' },
  })
  expect(authorizations[1]?.[1]).toMatchObject({
    context: { digest: 'execution-digest' },
  })
})

it('recovers the same persisted job after an uncertain sweep instead of resubmitting a new sweep', async () => {
  const mock = mockChainAPI({
    addresses: [allocatedAddress],
    operation: (request) => {
      if (request.action === 'sweep' && request.dry_run) return sweepFixture
      if (request.action === 'sweep') {
        mock.state.sweeps = [
          {
            ...sweepFixture,
            id: 21,
            state: 'signed',
            version: 2,
            tx_hash: '0xfixture-signed-transaction',
          },
        ]
        throw new Error('fixture broadcast outcome unknown')
      }
      return { ...sweepFixture, id: 21, state: 'broadcast', version: 3 }
    },
  })
  renderChainUI(<CryptoChainAdminSection />)
  await userEvent.click(
    await screen.findByRole('button', { name: 'Preview sweep' })
  )
  await userEvent.click(
    within(screen.getByRole('dialog')).getByRole('button', {
      name: 'Preview sweep',
    })
  )
  await completeChainVerification()
  await userEvent.click(
    await screen.findByRole('button', { name: 'Verify and execute sweep' })
  )
  await completeChainVerification()
  await userEvent.click(
    await screen.findByRole('button', { name: 'Resume original sweep' })
  )
  await userEvent.click(
    screen.getByRole('button', { name: 'Verify and continue' })
  )
  await completeChainVerification()
  await waitFor(() =>
    expect(
      mock.post.mock.calls.filter(
        (call) => call[0] === '/api/admin/crypto-chain/operation'
      )
    ).toHaveLength(3)
  )
  const requests = mock.post.mock.calls.filter(
    (call) => call[0] === '/api/admin/crypto-chain/operation'
  )
  expect(requests[2]?.[1]).toEqual({
    action: 'reconcile',
    resource: 'sweep:21',
    revision: 2,
    job_id: 21,
  })
  expect(
    requests.filter(
      (call) =>
        (call[1] as { action: string; dry_run?: boolean }).action === 'sweep'
    )
  ).toHaveLength(2)
})

it('does not expose an automatic recovery action for a manual-review sweep', async () => {
  mockChainAPI({
    sweeps: [{ ...sweepFixture, id: 21, state: 'manual_review' }],
  })
  renderChainUI(<CryptoChainAdminSection />)
  expect(await screen.findByText('Manual review required')).toBeVisible()
  expect(
    screen.queryByRole('button', { name: 'Resume original sweep' })
  ).not.toBeInTheDocument()
})

it('can revoke an unsigned prepared job with a fresh proof while the vault is locked', async () => {
  const { snapshotFixture } = await import('./fixtures')
  const snapshot = structuredClone(snapshotFixture)
  snapshot.vault.unlocked = false
  const { post } = mockChainAPI({
    snapshot,
    sweeps: [
      {
        ...sweepFixture,
        id: 21,
        state: 'prepared',
        version: 2,
        can_revoke: true,
      },
    ],
  })
  renderChainUI(<CryptoChainAdminSection />)
  await userEvent.click(
    await screen.findByRole('button', { name: 'Cancel unsigned sweep' })
  )
  await userEvent.click(
    screen.getByRole('button', { name: 'Verify and continue' })
  )
  await completeChainVerification()
  await waitFor(() =>
    expect(post).toHaveBeenLastCalledWith(
      '/api/admin/crypto-chain/operation',
      { action: 'revoke', resource: 'sweep:21', revision: 2, job_id: 21 },
      expect.objectContaining({
        singleUseAuthorization: true,
        headers: { 'X-Security-Proof': 'fixture-one-use-proof' },
      })
    )
  )
})
