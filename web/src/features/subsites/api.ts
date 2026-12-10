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
import { requireServerSuccess } from '@/lib/server-error-message'

export type Subsite = {
  id: number
  owner_user_id: number
  status: string
  revision: number
  site_name: string
  site_subtitle: string
  logo_url: string
  contact_url: string
  footer_text: string
  model_plaza_description: string
  show_main_announcements: boolean
  show_self_operated_monitor: boolean
  usage_ranking_public_enabled: boolean
  auto_approve_domains: boolean
  max_markup_ratio: number
  commission_freeze_days: number
  daily_transfer_limit: number
  rebate_mode: string
  admin_note: string
  group_auto_sync: boolean
  group_auto_sync_rule: {
    enabled: boolean
    visibility: string
    pricing_mode: string
    pricing_value: number
  }
  fulfillment?: SubsiteFulfillment | null
}
export type SubsiteFulfillment = {
  status: 'queued' | 'provisioning' | 'ready' | 'failed' | 'paused'
  domain: string
  public_url: string
  domain_status: string
  groups_initialized: boolean
  group_count: number
  email_status:
    | 'pending'
    | 'sending'
    | 'sent'
    | 'failed'
    | 'no_recipient'
    | 'disabled'
    | 'uncertain'
  email_sent_at?: string | null
  ready_at?: string | null
  attempts: number
  next_attempt_at?: string | null
  last_error: string
  updated_at: string
}
export type SubsiteDomain = {
  id: number
  domain: string
  verify_token: string
  status: string
  dns_verified_at: string | null
  cname_verified_at: string | null
  cert_status: string
  is_primary: boolean
  managed?: boolean
}
export type SubsiteGroup = {
  id: number
  route: string
  display_name: string
  description: string
  enabled: boolean
  rate_multiplier: number
  sort_order: number
}
export type SubsiteUser = {
  id: number
  username: string
  email: string
  status: number
  quota: number
  used_quota: number
}
export type SubsiteUserAccess = {
  restrict: boolean
  routes: string[]
  balance_disabled: boolean
  rates: { route: string; rate_multiplier: number }[]
}
export type SubsiteWallet = {
  frozen_commission: number
  available_commission: number
  total_earned: number
  total_withdrawn: number
  debt_balance: number
}
export type SubsiteRedeem = {
  id: number
  hint: string
  kind: 'balance' | 'bonus'
  quota: number
  status: string
  used_by: number
  expires_at: string
}
export type SubsiteAudit = {
  id: number
  action: string
  actor_user_id: number
  target_type: string
  target_id: string
  detail: string
  created_at: string
}
export type SubsiteApplication = {
  id: number
  user_id: number
  site_name: string
  reason: string
  status: string
  review_note: string
  subsite_id?: number
  qualification_type?: string
  fee_quota?: number
  fee_refunded_at?: string | null
  reviewed_at?: string | null
  fulfillment?: SubsiteFulfillment | null
}
export type SubsiteDistribution = {
  route: string
  enabled: boolean
  min_rate_multiplier: number
}
export type SubsiteCommission = {
  id: number
  reference: string
  user_id: number
  route: string
  billed_quota: number
  platform_cost: number
  spread_quota: number
  reversed_quota: number
  status: string
  thaw_at: string
}
export type SubsiteTransfer = {
  id: number
  reference: string
  kind: string
  user_id: number
  quota: number
  created_at: string
}
export type SubsiteActionName =
  | 'create'
  | 'review'
  | 'lifecycle'
  | 'policy'
  | 'distribution'
  | 'transfer'
  | 'commission'
  | 'redeem_issue'
  | 'redeem_revoke'
  | 'user_policy'
  | 'user_status'
  | 'user_rate'
  | 'domain_status'
  | 'domain_delete'
  | 'autosync'
  | 'refund_request'
  | 'refund_cancel'
  | 'reclaim'
  | 'channel_create'
  | 'channel_update'
  | 'channel_delete'
  | 'user_key_disable'
  | 'user_password_reset'
  | 'security_update'
  | 'bonus_clawback'
  | 'usage_export'
  | 'fulfillment_retry'

export type SubsiteAction = {
  method: 'post' | 'put' | 'delete'
  path: string
  body: unknown
  successMessage?: string
  authorization?: {
    subsite_id: number
    action: SubsiteActionName
    target_id: number
    revision: number
  }
}

export async function subsiteRead<T>(
  path: string,
  signal?: AbortSignal
): Promise<T> {
  const response = await api.get<{
    success: boolean
    message?: string
    data: T
  }>(`/api${path}`, { signal })
  return requireServerSuccess(response.data).data
}

// Hash precisely the bytes sent to the server; do not stringify again after
// verification, normalize date strings, or reorder the authorized payload.
export async function prepareSubsiteAction(
  body: unknown
): Promise<{ wire: string; digest: string }> {
  const wire = JSON.stringify(body)
  if (wire === undefined) throw new Error('Invalid subsite settings')
  const digest = await crypto.subtle.digest(
    'SHA-256',
    new TextEncoder().encode(wire)
  )
  return {
    wire,
    digest: Array.from(new Uint8Array(digest), (byte) =>
      byte.toString(16).padStart(2, '0')
    ).join(''),
  }
}

export async function subsiteWrite<T>(
  action: SubsiteAction,
  wire: string,
  proof?: string,
  signal?: AbortSignal
): Promise<T> {
  const response = await api.request<{
    success: boolean
    message?: string
    data: T
  }>({
    method: action.method,
    url: `/api${action.path}`,
    data: wire,
    signal,
    headers: {
      'Content-Type': 'application/json',
      ...(proof ? { 'X-Security-Proof': proof } : {}),
    },
    singleUseAuthorization: Boolean(proof),
  })
  return requireServerSuccess(response.data).data
}
