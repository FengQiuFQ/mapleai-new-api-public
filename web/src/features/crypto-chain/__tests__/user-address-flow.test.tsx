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
import { act, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18next from 'i18next'
import { afterEach, expect, it, vi } from 'vitest'

import { useAuthStore } from '@/stores/auth-store'

import { CryptoChainWalletSection } from '../crypto-chain-wallet-section'
import {
  allocatedAddress,
  depositFixture,
  mockChainAPI,
  renderChainUI,
  snapshotFixture,
} from './fixtures'

afterEach(async () => {
  vi.restoreAllMocks()
  await i18next.changeLanguage('en')
})

it('retires the previous account deposit address before a new read completes', async () => {
  useAuthStore.getState().auth.setUser({ id: 1, username: 'first', role: 1 })
  const snapshot = structuredClone(snapshotFixture)
  snapshot.address = allocatedAddress
  const { get } = mockChainAPI({ snapshot })
  const view = renderChainUI(<CryptoChainWalletSection />)
  await screen.findByText(allocatedAddress.address)
  get.mockImplementation(() => new Promise(() => {}))
  act(() =>
    useAuthStore.getState().auth.setUser({ id: 2, username: 'next', role: 1 })
  )
  expect(screen.queryByText(allocatedAddress.address)).not.toBeInTheDocument()
  view.unmount()
  useAuthStore.getState().auth.setUser(null)
})

it('allocates an address only after the user requests one', async () => {
  const { post } = mockChainAPI()
  renderChainUI(<CryptoChainWalletSection />)
  const button = await screen.findByRole('button', {
    name: 'Get deposit address',
  })
  expect(post).not.toHaveBeenCalled()
  await userEvent.click(button)
  expect(await screen.findByText(allocatedAddress.address)).toBeVisible()
  expect(post).toHaveBeenCalledWith(
    '/api/user/crypto-chain/address',
    {},
    expect.objectContaining({ singleUseAuthorization: true })
  )
  expect(
    screen.queryByRole('button', { name: 'Get deposit address' })
  ).not.toBeInTheDocument()
})

it('keeps an existing deposit address visible while the vault is locked and deposits are paused', async () => {
  const snapshot = structuredClone(snapshotFixture)
  snapshot.config.enabled = false
  snapshot.vault.unlocked = false
  snapshot.address = allocatedAddress
  const { post } = mockChainAPI({ snapshot })
  renderChainUI(<CryptoChainWalletSection />)
  expect(await screen.findByText(allocatedAddress.address)).toBeVisible()
  expect(
    screen.getByText(
      'On-chain deposits are currently paused. Do not send new deposits.'
    )
  ).toBeVisible()
  expect(post).not.toHaveBeenCalled()
})

it('disables new address allocation while the vault is locked', async () => {
  const snapshot = structuredClone(snapshotFixture)
  snapshot.vault.unlocked = false
  const { post } = mockChainAPI({ snapshot })
  renderChainUI(<CryptoChainWalletSection />)
  expect(
    await screen.findByRole('button', { name: 'Get deposit address' })
  ).toBeDisabled()
  expect(post).not.toHaveBeenCalled()
})

it('renders the exact token amount and switches the selected network contract', async () => {
  const snapshot = structuredClone(snapshotFixture)
  snapshot.config.chains.push({
    ...structuredClone(snapshot.config.chains[0]),
    name: 'base',
    chain_id: 8453,
    assets: [
      {
        token: '0x5555555555555555555555555555555555555555',
        symbol: 'USDC',
        decimals: 6,
        usd_per_unit: '1',
        minimum: '1',
        maximum: '100',
      },
    ],
  })
  mockChainAPI({ snapshot, deposits: [depositFixture] })
  renderChainUI(<CryptoChainWalletSection />)
  expect(await screen.findByText('1.000000000000000001 ETH')).toBeVisible()
  await userEvent.selectOptions(screen.getByLabelText('Network'), 'base')
  expect(screen.getByLabelText('Asset')).toHaveValue(
    '0x5555555555555555555555555555555555555555'
  )
  expect(screen.getByText(/Token contract:/)).toHaveTextContent(
    '0x5555555555555555555555555555555555555555'
  )
})

it('shows a recoverable load error instead of presenting failed records as empty', async () => {
  const { get } = mockChainAPI()
  get.mockRejectedValueOnce(new Error('fixture network failure'))
  renderChainUI(<CryptoChainWalletSection />)
  expect(
    await screen.findByText('Failed to load on-chain deposits')
  ).toBeVisible()
  await userEvent.click(screen.getByRole('button', { name: /Retry/i }))
  expect(
    await screen.findByRole('button', { name: 'Get deposit address' })
  ).toBeEnabled()
})

it('omits the disabled feature only after a successful empty read', async () => {
  const snapshot = structuredClone(snapshotFixture)
  snapshot.config = { enabled: false, revision: 1, chains: [] }
  const { get, post } = mockChainAPI({ snapshot })
  const view = renderChainUI(<CryptoChainWalletSection />)
  await waitFor(() => expect(get).toHaveBeenCalledTimes(2))
  await waitFor(() => expect(view.container).toBeEmptyDOMElement())
  expect(post).not.toHaveBeenCalled()
})

it('updates confirmation counts for all seven interface languages after a language switch', async () => {
  const snapshot = structuredClone(snapshotFixture)
  snapshot.config.chains[0].confirmations = 1234
  snapshot.config.chains[0].reorg_window = 2000
  mockChainAPI({ snapshot })
  renderChainUI(<CryptoChainWalletSection />)
  await screen.findByRole('button', { name: 'Get deposit address' })
  for (const [language, expected] of [
    ['zhCN', '1,234'],
    ['zhTW', '1,234'],
    ['en', '1,234'],
    ['ja', '1,234'],
    ['ru', '1\u00a0234'],
    ['fr', '1\u202f234'],
    ['de', '1.234'],
  ]) {
    await act(async () => {
      await i18next.changeLanguage(language)
    })
    expect(screen.getByText(/Required confirmations:/).textContent).toBe(
      `Required confirmations: ${expected}`
    )
  }
})
