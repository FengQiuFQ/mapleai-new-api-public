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
import { z } from 'zod'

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

export const DEFAULT_TOKEN_ADMISSION_POLICY: TokenAdmissionPolicy = {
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

export interface TokenSecretEnvelope {
  version: 1
  kdf: { algo: 'PBKDF2-SHA256'; iterations: 310000 | 600000; salt: string }
  sealed: string
}

export type TokenSecretAction = 'read' | 'seal' | 'delete' | 'rotate' | 'claim'

export type TokenVerificationMode = 'auto' | 'on' | 'off'

export interface TokenVerificationState {
  mode: TokenVerificationMode
  version: number
  factors: {
    password: boolean
    two_fa: boolean
    passkey: boolean
    two_fa_locked: boolean
  }
  required: boolean
  configurable: boolean
}

// ============================================================================
// API Key Schema & Types
// ============================================================================

export const apiKeySchema = z.object({
  id: z.number(),
  name: z.string(),
  key: z.string(),
  status: z.number(), // 1: enabled, 2: disabled, 3: expired, 4: exhausted
  remain_quota: z.number(),
  used_quota: z.number(),
  unlimited_quota: z.boolean(),
  expired_time: z.number(), // -1 for never expires
  created_time: z.number(),
  accessed_time: z.number(),
  group: z.string().nullish().default(''),
  group_display: z
    .object({
      label: z.string(),
      desc: z.string().optional(),
      platform: z.string().optional(),
      free_fast_enabled: z.boolean().optional(),
      free_fast_start_time: z.string().optional(),
      free_fast_end_time: z.string().optional(),
    })
    .nullish(),
  auto_groups: z.array(z.string()).nullish().default(null),
  cross_group_retry: z
    .preprocess((v) => {
      if (v === 1) return true
      if (v === 0) return false
      return v
    }, z.boolean())
    .optional()
    .default(false),
  model_limits_enabled: z.boolean(),
  model_limits: z.string().nullish().default(''),
  allow_ips: z.string().nullish().default(''),
  allow_user_quota_query: z.boolean().optional().default(false),
  team_id: z.number().optional(),
  has_sealed_secret: z.boolean().optional(),
  seal_auth_factor: z.string().optional(),
  legacy_key_available: z.boolean().optional(),
  credential_version: z.number().optional(),
  created_from_replay: z.boolean().optional(),
  admission: z
    .object({
      concurrency_limit: z.number(),
      queue_max_waiting: z.number(),
      queue_timeout_seconds: z.number(),
      requests_per_minute: z.number(),
      quota_5h: z.number(),
      quota_1d: z.number(),
      quota_7d: z.number(),
      ip_blacklist: z.string(),
      auto_block_datacenter_ips: z.boolean(),
    })
    .optional(),
})

export type ApiKey = z.infer<typeof apiKeySchema>

// ============================================================================
// API Request/Response Types
// ============================================================================

export interface ApiResponse<T = unknown> {
  success: boolean
  message?: string
  data?: T
}

export interface GetApiKeysParams {
  p?: number
  size?: number
  status?: string
  group?: string
}

export interface GetApiKeysResponse {
  success: boolean
  message?: string
  data?: {
    items: ApiKey[]
    total: number
    page: number
    page_size: number
  }
}

export interface SearchApiKeysParams {
  keyword?: string
  token?: string
  p?: number
  size?: number
  status?: string
  group?: string
}

export interface ApiKeyFormData {
  name: string
  remain_quota: number
  expired_time: number
  unlimited_quota: boolean
  model_limits_enabled: boolean
  model_limits: string
  allow_ips: string
  allow_user_quota_query: boolean
  group: string
  auto_groups: string[]
  cross_group_retry: boolean
  admission?: TokenAdmissionPolicy
  request_id?: string
  custom_key?: string
}

export interface TokenAutoGroupsConfig {
  groups: string[]
  max_count: number
}

// ============================================================================
// Dialog Types
// ============================================================================

export type ApiKeysDialogType =
  | 'create'
  | 'update'
  | 'delete'
  | 'batch-delete'
  | 'cc-switch'
  | 'connect'
