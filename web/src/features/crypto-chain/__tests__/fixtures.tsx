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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactNode } from 'react'
import { vi } from 'vitest'

import { api } from '@/lib/api'

import type {
  CryptoChainAddress,
  CryptoChainDeposit,
  CryptoChainOperation,
  CryptoChainOperationResult,
  CryptoChainSnapshot,
  CryptoChainSweep,
} from '../types'

export const allocatedAddress: CryptoChainAddress = {
  id: 7,
  user_id: 2,
  address: '0x1111111111111111111111111111111111111111',
  active: true,
  created_at: 1700000000,
}
export const snapshotFixture: CryptoChainSnapshot = {
  config: {
    enabled: true,
    revision: 3,
    chains: [
      {
        name: 'ethereum',
        chain_id: 1,
        rpc: ['configured'],
        confirmations: 12,
        reorg_window: 64,
        start_block: 100,
        max_range: 1000,
        assets: [
          {
            token: 'native',
            symbol: 'ETH',
            decimals: 18,
            usd_per_unit: '2000',
            minimum: '0.001',
            maximum: '100',
          },
        ],
        sweep_to: '0x2222222222222222222222222222222222222222',
        max_gas_price_wei: '100000000000',
        max_gas_units: 21000,
        auto_sweep: false,
        max_daily_gas_wei: '100000000000000000',
        instant_credit: false,
        instant_credit_usd_max: '',
      },
    ],
  },
  vault: {
    revision: 4,
    initialized: true,
    unlocked: true,
    hot_address: '0x3333333333333333333333333333333333333333',
  },
  address: null,
}
export const depositFixture: CryptoChainDeposit = {
  id: 9,
  chain: 'ethereum',
  tx_hash: '0xfixture-transaction',
  log_index: -1,
  from: '0x4444444444444444444444444444444444444444',
  to: allocatedAddress.address,
  token: 'native',
  raw: '1000000000000000001',
  decimals: 18,
  block_number: 123,
  block_hash: '0xfixture-block',
  user_id: 2,
  state: 'credited',
  credit_usd: '2000',
  credit_quota: 1000000000,
  debt_quota: 0,
  provisional: false,
  reason: '',
  version: 2,
  created_at: 1700000000,
  updated_at: 1700000000,
}
export const sweepFixture: CryptoChainSweep = {
  id: 0,
  chain: 'ethereum',
  chain_id: 1,
  kind: 'deposit',
  parent_id: 0,
  source: allocatedAddress.address,
  destination: snapshotFixture.config.chains[0].sweep_to,
  token: 'native',
  raw: '999999999999999999',
  nonce: 4,
  gas_price: '10000000000',
  gas_limit: 21000,
  gas_spent: '0',
  tx_hash: '',
  state: 'dry_run',
  version: 0,
  config_revision: 3,
  vault_revision: 4,
  reason: '',
  created_at: 1700000000,
  updated_at: 1700000000,
}

export function renderChainUI(element: ReactNode) {
  const client = new QueryClient({
    defaultOptions: {
      queries: { retry: false, gcTime: 0 },
      mutations: { retry: false, gcTime: 0 },
    },
  })
  const view = render(
    <QueryClientProvider client={client}>{element}</QueryClientProvider>
  )
  return { ...view, client }
}

export function mockChainAPI(options?: {
  snapshot?: CryptoChainSnapshot
  deposits?: CryptoChainDeposit[]
  addresses?: CryptoChainAddress[]
  sweeps?: CryptoChainSweep[]
  operation?: (
    request: CryptoChainOperation
  ) => CryptoChainOperationResult | Promise<CryptoChainOperationResult>
}) {
  const state = {
    snapshot: structuredClone(options?.snapshot ?? snapshotFixture),
    deposits: structuredClone(options?.deposits ?? []),
    addresses: structuredClone(options?.addresses ?? []),
    sweeps: structuredClone(options?.sweeps ?? []),
  }
  const get = vi.spyOn(api, 'get').mockImplementation(async (url) => {
    let data: unknown
    if (
      url === '/api/user/crypto-chain/options' ||
      url === '/api/admin/crypto-chain/config'
    ) {
      data = state.snapshot
    } else if (url.endsWith('/crypto-chain/deposits')) data = state.deposits
    else if (url.endsWith('/crypto-chain/addresses')) data = state.addresses
    else if (url.endsWith('/crypto-chain/sweeps')) data = state.sweeps
    else if (url.includes('/crypto-chain/shared-orders')) {
      data = {
        items: [],
        total: 0,
        server_time: Math.floor(Date.now() / 1000),
        summary: {},
      }
    } else if (url.startsWith('/api/verify')) {
      data = {
        scope: 'crypto.wallet.manage',
        methods: [{ method: '2fa', available: true }],
        oauth_providers: [],
        password_encryption_enabled: false,
      }
    } else throw new Error(`Unexpected fixture GET ${url}`)
    return { data: { success: true, data } }
  })
  const post = vi
    .spyOn(api, 'post')
    .mockImplementation(async (url, body: unknown) => {
      let data: unknown
      if (url === '/api/user/crypto-chain/address') {
        state.snapshot.address = allocatedAddress
        data = allocatedAddress
      } else if (url === '/api/admin/crypto-chain/prepare') {
        const request = body as CryptoChainOperation
        data = {
          scope: 'crypto.wallet.manage',
          context: {
            action: request.action,
            resource: request.resource,
            revision: request.revision,
            digest:
              request.action === 'sweep' && request.dry_run
                ? 'preview-digest'
                : 'execution-digest',
          },
        }
      } else if (url === '/api/verify') {
        data = {
          proof_token: 'fixture-one-use-proof',
          method: '2fa',
          scope: 'crypto.wallet.manage',
          expires_at: Math.floor(Date.now() / 1000) + 60,
        }
      } else if (url === '/api/admin/crypto-chain/operation') {
        data = await (options?.operation?.(body as CryptoChainOperation) ??
          state.snapshot)
      } else throw new Error(`Unexpected fixture POST ${url}`)
      return { data: { success: true, data } }
    })
  return { state, get, post }
}

export async function completeChainVerification() {
  await userEvent.type(
    await screen.findByLabelText('Authenticator code or backup code'),
    '123456'
  )
  await userEvent.click(screen.getByRole('button', { name: 'Verify' }))
}
