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

import type { PaymentAmountUnit } from './money'

export type RefundState =
  | 'pending_review'
  | 'submitting'
  | 'pending'
  | 'unknown'
  | 'completed'
  | 'failed'
  | 'rejected'
  | 'cancelled'
export interface PaymentRefund {
  id: number
  user_id: number
  source_kind: string
  source_id: string
  request_key: string
  display_amount: string
  currency: string
  reason: string
  state: RefundState
  version: number
  review_note: string
}
export interface RefundSource {
  kind: 'topup' | 'subscription'
  id: string
  refund_supported: boolean
  amount_unit: PaymentAmountUnit
  currency_exponent: number
  currency: string
  display_paid_amount: string
  display_refunded_amount: string
}
export interface RefundRequest {
  source_kind: string
  source_id: string
  amount: string
  reason: string
  idempotency_key: string
  force: boolean
  deduct: boolean
}
export interface RefundConfig {
  version: number
  stripe_enabled: boolean
  epay_enabled: boolean
  allow_user_refund: boolean
  allow_subsite_refund: boolean
}
export const REFUND_QUERY_KEY = ['payment-refunds'] as const

export function readRefunds<T>(path: string, signal?: AbortSignal): Promise<T> {
  return authResult(api.get(`/api/${path}`, { ...authRequestOptions, signal }))
}
export function writeRefund<T>(
  path: string,
  body: unknown,
  signal: AbortSignal,
  proof?: string
): Promise<T> {
  return authResult(
    api.post(`/api/${path}`, body, {
      ...authRequestOptions,
      signal,
      singleUseAuthorization: true,
      headers: proof ? { 'X-Security-Proof': proof } : undefined,
    })
  )
}

export function saveRefundConfig(
  body: RefundConfig,
  signal: AbortSignal,
  proof?: string
): Promise<RefundConfig> {
  return authResult(
    api.put('/api/admin/payment-refunds/config', body, {
      ...authRequestOptions,
      signal,
      singleUseAuthorization: true,
      headers: { 'X-Security-Proof': proof },
    })
  )
}
