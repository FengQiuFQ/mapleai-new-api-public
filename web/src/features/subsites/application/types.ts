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
import type { SubsiteApplication } from '../api'

export type SubsiteApplicationPolicy = {
  self_apply_enabled: boolean
  auto_approve: boolean
  min_total_recharged: number
  balance_fee: number
  auto_provision_enabled?: boolean
  managed_domain_suffix?: string
  opening_email_enabled?: boolean
  default_group_auto_sync_rule?: {
    enabled: boolean
    visibility: 'show' | 'hide'
    pricing_mode: 'floor' | 'percent' | 'fixed_delta'
    pricing_value: number
  }
  revision: number
}

export type SubsiteApplicationStatus = Omit<
  SubsiteApplicationPolicy,
  'revision'
> & {
  total_recharged: number
  spendable_balance: number
  qualification_mode: 'cumulative_recharge' | 'balance_fee'
  required_fee_quota: number
  can_apply: boolean
  block_reason: string
  policy_revision: number
  application: SubsiteApplication | null
}
