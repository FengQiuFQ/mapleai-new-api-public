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
import { api } from '@/lib/api'
import { authRequestOptions, authResult } from '@/lib/secure-verification'
import { requireServerSuccess } from '@/lib/server-error-message'

import type {
  CryptoChainAddress,
  CryptoChainDeposit,
  CryptoChainOperation,
  CryptoChainOperationResult,
  CryptoChainPrepared,
  CryptoChainSnapshot,
  CryptoChainSweep,
  CryptoSharedOrder,
  CryptoSharedOrderList,
} from './types'

interface Response<T> {
  success: boolean
  data: T
  message?: string
}

export const CRYPTO_CHAIN_QUERY_KEY = ['crypto-chain'] as const

export async function getCryptoSharedOrders(
  admin = false,
  filter: {
    status?: string
    chain?: string
    search?: string
    limit?: number
    offset?: number
    active?: boolean
  } = {},
  signal?: AbortSignal
): Promise<CryptoSharedOrderList> {
  const { active, ...params } = filter
  const result = await api.get<Response<CryptoSharedOrderList>>(
    `/api/${admin ? 'admin' : 'user'}/crypto-chain/shared-orders${!admin && active ? '/active' : ''}`,
    { params, signal }
  )
  return requireServerSuccess(result.data).data
}

export async function getCryptoSharedOrder(
  id: number,
  signal?: AbortSignal,
  admin = false
) {
  const result = await api.get<
    Response<{ order: CryptoSharedOrder; server_time: number }>
  >(`/api/${admin ? 'admin' : 'user'}/crypto-chain/shared-orders/${id}`, {
    signal,
  })
  return requireServerSuccess(result.data).data
}

export async function createCryptoSharedOrder(request: {
  chain: string
  token: string
  amount: string
}) {
  const result = await api.post<
    Response<{ order: CryptoSharedOrder; server_time: number }>
  >('/api/user/crypto-chain/shared-orders', request, {
    singleUseAuthorization: true,
  })
  return requireServerSuccess(result.data).data
}

export async function cancelCryptoSharedOrder(id: number) {
  const result = await api.post<
    Response<{ order: CryptoSharedOrder; server_time: number }>
  >(
    `/api/user/crypto-chain/shared-orders/${id}/cancel`,
    {},
    { singleUseAuthorization: true }
  )
  return requireServerSuccess(result.data).data
}

export async function getCryptoChainSnapshot(
  admin = false,
  signal?: AbortSignal
): Promise<CryptoChainSnapshot> {
  const result = await api.get<Response<CryptoChainSnapshot>>(
    `/api/${admin ? 'admin' : 'user'}/crypto-chain/${admin ? 'config' : 'options'}`,
    { signal }
  )
  return requireServerSuccess(result.data).data
}

export async function getCryptoChainDeposits(
  admin = false,
  signal?: AbortSignal
): Promise<CryptoChainDeposit[]> {
  const result = await api.get<Response<CryptoChainDeposit[]>>(
    `/api/${admin ? 'admin' : 'user'}/crypto-chain/deposits`,
    { signal }
  )
  return requireServerSuccess(result.data).data ?? []
}

export async function getCryptoChainAddresses(
  signal?: AbortSignal
): Promise<CryptoChainAddress[]> {
  const result = await api.get<Response<CryptoChainAddress[]>>(
    '/api/admin/crypto-chain/addresses',
    { signal }
  )
  return requireServerSuccess(result.data).data ?? []
}

export async function getCryptoChainSweeps(
  signal?: AbortSignal
): Promise<CryptoChainSweep[]> {
  const result = await api.get<Response<CryptoChainSweep[]>>(
    '/api/admin/crypto-chain/sweeps',
    { signal }
  )
  return requireServerSuccess(result.data).data ?? []
}

export async function allocateCryptoChainAddress(): Promise<CryptoChainAddress> {
  const result = await api.post<Response<CryptoChainAddress>>(
    '/api/user/crypto-chain/address',
    {},
    { singleUseAuthorization: true }
  )
  return requireServerSuccess(result.data).data
}

export function prepareCryptoChainOperation(
  request: CryptoChainOperation,
  signal?: AbortSignal
): Promise<CryptoChainPrepared> {
  return authResult(
    api.post('/api/admin/crypto-chain/prepare', request, {
      ...authRequestOptions,
      signal,
      singleUseAuthorization: true,
    }),
    'Failed to prepare wallet operation'
  )
}

export function performCryptoChainOperation(
  request: CryptoChainOperation,
  proof: string
): Promise<CryptoChainOperationResult> {
  return authResult(
    api.post('/api/admin/crypto-chain/operation', request, {
      ...authRequestOptions,
      headers: { 'X-Security-Proof': proof },
      singleUseAuthorization: true,
    }),
    'Wallet operation failed'
  )
}
