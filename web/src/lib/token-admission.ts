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
export interface TokenAdmissionPolicy {
  concurrency_limit: number
  queue_max_waiting: number
  queue_timeout_seconds: number
  requests_per_minute: number
  quota_5h: number
  quota_1d: number
  quota_7d: number
  ip_blacklist: string
  auto_block_datacenter_ips: boolean
}
export const DEFAULT_ADMISSION_POLICY: TokenAdmissionPolicy = {
  concurrency_limit: 0,
  queue_max_waiting: 0,
  queue_timeout_seconds: 0,
  requests_per_minute: 0,
  quota_5h: 0,
  quota_1d: 0,
  quota_7d: 0,
  ip_blacklist: '',
  auto_block_datacenter_ips: false,
}
