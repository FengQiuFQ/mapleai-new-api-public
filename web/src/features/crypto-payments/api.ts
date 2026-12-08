import type { VerificationOperation } from '@/features/auth/secure-verification/types'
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
  CryptoPaymentOptions,
  CryptoPaymentOrder,
  CryptoPaymentConfigResponse,
} from './types'

interface Response<T> {
  success: boolean
  data: T
  message?: string
}

export const CRYPTO_PAYMENT_QUERY_KEY = ['crypto-payments'] as const

export async function getCryptoPaymentOptions(
  signal?: AbortSignal
): Promise<CryptoPaymentOptions> {
  const response = await api.get<Response<CryptoPaymentOptions>>(
    '/api/user/crypto-payment/options',
    { signal }
  )
  return requireServerSuccess(response.data).data
}

export async function getCryptoPaymentOrders(
  admin: boolean,
  signal?: AbortSignal
): Promise<CryptoPaymentOrder[]> {
  const response = await api.get<Response<CryptoPaymentOrder[]>>(
    `/api/${admin ? 'admin' : 'user'}/crypto-payment/orders`,
    { signal }
  )
  return requireServerSuccess(response.data).data
}

export async function getCryptoPaymentOrder(
  id: string,
  signal?: AbortSignal
): Promise<CryptoPaymentOrder> {
  const response = await api.get<Response<CryptoPaymentOrder>>(
    `/api/user/crypto-payment/orders/${encodeURIComponent(id)}`,
    { signal }
  )
  return requireServerSuccess(response.data).data
}

export async function createCryptoPayment(
  amount: string,
  requestId: string
): Promise<CryptoPaymentOrder> {
  const response = await api.post<Response<CryptoPaymentOrder>>(
    '/api/user/crypto-payment/orders',
    { amount, request_id: requestId }
  )
  return requireServerSuccess(response.data).data
}

export async function cancelCryptoPayment(
  id: string
): Promise<CryptoPaymentOrder> {
  const response = await api.post<Response<CryptoPaymentOrder>>(
    `/api/user/crypto-payment/orders/${encodeURIComponent(id)}/cancel`
  )
  return requireServerSuccess(response.data).data
}

export async function getCryptoPaymentConfig(
  signal?: AbortSignal
): Promise<CryptoPaymentConfigResponse> {
  const response = await api.get<Response<CryptoPaymentConfigResponse>>(
    '/api/admin/crypto-payment/config',
    { signal }
  )
  return requireServerSuccess(response.data).data
}

export type CryptoMerchantAction = 'configure' | 'retry' | 'close_review'

export function prepareCryptoMerchantOperation(
  action: CryptoMerchantAction,
  orderId: string,
  body: string,
  signal: AbortSignal
): Promise<VerificationOperation> {
  return authResult(
    api.post('/api/admin/crypto-payment/prepare', body, {
      ...authRequestOptions,
      params: { action, order_id: orderId },
      headers: { 'Content-Type': 'application/json' },
      signal,
      singleUseAuthorization: true,
    }),
    'Failed to prepare payment operation'
  )
}

export function performCryptoMerchantOperation<T>(
  action: CryptoMerchantAction,
  orderId: string,
  body: string,
  proof: string,
  signal: AbortSignal
): Promise<T> {
  const options = {
    ...authRequestOptions,
    headers: { 'Content-Type': 'application/json', 'X-Security-Proof': proof },
    signal,
    singleUseAuthorization: true,
  }
  const request =
    action === 'configure'
      ? api.put('/api/admin/crypto-payment/config', body, options)
      : api.post(
          `/api/admin/crypto-payment/orders/${encodeURIComponent(orderId)}/${action === 'retry' ? 'retry' : 'close-review'}`,
          body,
          options
        )
  return authResult(request, 'Payment operation failed')
}
