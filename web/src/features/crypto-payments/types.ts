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
export type CryptoPaymentStatus =
  | 'creating'
  | 'pending'
  | 'paid'
  | 'completed'
  | 'expired'
  | 'cancelled'
  | 'manual_review'

export interface CryptoPaymentOptions {
  enabled: boolean
  currency: string
  token: string
  network: string
  minimum: string
  maximum: string
  credit_usd_per_unit: string
  order_ttl_minutes: number
}

export interface CryptoPaymentOrder {
  id: string
  user_id: number
  amount: string
  currency: string
  token: string
  network: string
  credit_usd: string
  credit_quota: number
  status: CryptoPaymentStatus
  payment_url: string
  provider_trade_no: string
  created_at: number
  expires_at: number
  recovery_attempts: number
  last_error?: string
}

export interface CryptoPaymentConfig extends CryptoPaymentOptions {
  merchant_id: string
  api_base: string
  notify_url: string
  return_url: string
}

export interface CryptoPaymentConfigResponse {
  configuration: CryptoPaymentConfig
  secret_configured: boolean
  valid: boolean
}

export interface CryptoPaymentConfigRequest {
  configuration: CryptoPaymentConfig
  secret: string
  clear_secret: boolean
}
