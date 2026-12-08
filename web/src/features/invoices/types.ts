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
export type InvoiceStatus =
  | 'PENDING_REVIEW'
  | 'SUBMITTING'
  | 'QUEUED'
  | 'UNKNOWN'
  | 'PENDING'
  | 'COMPLETED'
  | 'REJECTED'
  | 'CANCELLED'

export interface InvoiceSource {
  kind: string
  id: string
  source_id: number
  reference: string
  amount_cny: string
  credited_quota: number
  created_at: number
  eligible: boolean
  reason?: string
  active_invoice_id: number
}

export interface InvoiceSelection {
  source_ids: string[]
  category: 'normal' | 'special'
  seller: 'default' | 'tech'
  tax_rate: string
}

export interface InvoiceSourcePage {
  items: InvoiceSource[]
  next_topup: number
  next_redeem: number
}

export interface InvoiceOptions {
  enabled: boolean
  upstream_rates: Record<string, string>
  tax_rates: Record<string, string[]>
  surcharge_percent: string
  cny_to_balance_rate: string
  default_item: string
  min_amount_cny: string
  processing_days: string
  user_balance: number
}

export interface InvoicePreview {
  invoice_amount_cny: string
  fee_amount_cny: string
  fee_quota: number
  remaining_quota: number
  sufficient_balance: boolean
  source_ids: string[]
}

export interface InvoiceApplication extends InvoiceSelection {
  idempotency_key: string
  buyer_name: string
  buyer_tax_id: string
  item_name: string
  specification: string
  unit: string
  remark: string
}

export interface InvoiceRecord {
  id: number
  invoice_no: string
  user_id: number
  user_email?: string
  version: number
  status: InvoiceStatus
  invoice_amount_cny: string
  fee_amount_cny: string
  fee_quota: number
  fee_refunded: boolean
  buyer_name: string
  buyer_tax_id?: string
  category: string
  seller: string
  tax_rate: string
  item_name: string
  specification?: string
  unit?: string
  remark?: string
  reject_reason?: string
  last_error?: string
  downloadable: boolean
  red_flush_status: string
  created_at: number
  sources?: InvoiceSource[]
}

export interface InvoiceConfig {
  enabled: boolean
  api_base_url: string
  api_key_configured: boolean
  webhook_secret_configured: boolean
  surcharge_percent: string
  cny_to_balance_rate: string
  default_item: string
  min_amount_cny: string
  version: number
}

export interface InvoiceConfigInput {
  configuration: Omit<
    InvoiceConfig,
    'api_key_configured' | 'webhook_secret_configured'
  >
  api_key: string
  clear_api_key: boolean
  webhook_secret: string
  clear_webhook_secret: boolean
}

export interface InvoiceUpstreamStatus {
  configured: boolean
  connected: boolean
  balance?: string
  currency?: string
  processing_days?: string
  rates?: Record<string, string>
  webhook_url?: string
  webhook_enabled: boolean
  error_message?: string
}

export type InvoiceAdminAction =
  | 'configure'
  | 'approve'
  | 'reject'
  | 'cancel'
  | 'sync'
  | 'webhook_save'
  | 'webhook_test'
