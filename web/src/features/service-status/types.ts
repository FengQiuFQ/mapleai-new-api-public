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
export const SERVICE_STATUS_RANGES = ['90m', '24h', '7d', '30d'] as const

export type ServiceStatusRange = (typeof SERVICE_STATUS_RANGES)[number]

export const DEFAULT_SERVICE_STATUS_RANGE: ServiceStatusRange = '90m'

/**
 * Counters of one period. `request_count` 0 means nothing was sampled, which
 * is not the same as 0% availability; averages are then null.
 */
export interface ServiceStatusStats {
  /** False marks a missing observation slot, not confirmed zero traffic. */
  aggregated?: boolean
  minimum_sample?: number
  p50_latency_ms?: number | null
  p50_ttft_ms?: number | null
  latency_sample_count?: number
  ttft_sample_count?: number
  request_count: number
  success_count: number
  avg_latency_ms: number | null
  /** Streamed responses only. */
  avg_ttft_ms: number | null
  /** Measured cache reads / total input. Absent historical usage remains null. */
  cache_rate?: number | null
  cache_read_tokens?: number
  cache_total_tokens?: number
  cache_filtered_read_tokens?: number
  cache_filtered_total_tokens?: number
  cache_user_count?: number
  cache_excluded_user_count?: number
}

export interface ServiceStatusBucket extends ServiceStatusStats {
  /** Unix seconds. */
  start: number
}

export interface ServiceStatusAvailability {
  request_count: number
  success_count: number
}

export interface ServiceStatusGroup extends ServiceStatusStats {
  group: string
  availability?: ServiceStatusAvailability
  current?: ServiceStatusStats
  last_probe_at?: number
  active_probe_enabled?: boolean
  quality_enabled?: boolean
  quality_status?: 'healthy' | 'suspect' | 'unknown'
  quality_history?: ServiceQualityEvent[]
  /** Oldest first; always covers the whole window. */
  buckets: ServiceStatusBucket[]
}

export interface ServiceQualityEvent {
  event_id: string
  checked_at: number
  status: 'healthy' | 'degraded' | 'inconclusive' | 'observed'
  reason?: string
  tested_model?: string
  candidate_model?: string
  method?: 'numeric' | 'behavioral'
  confidence?: number | null
  low_confidence?: boolean
  used_samples?: number
  behavior_model?: string
  behavior_similarity?: number | null
}

export interface ServiceStatusData {
  availability_window_start?: number
  availability_window_end?: number
  availability?: ServiceStatusAvailability
  anchor?: number
  coverage_start?: number | null
  data_through?: number | null
  coverage_kind?: 'observed_samples' | 'active_probes' | 'hybrid'
  probe_interval_seconds?: number
  quality_interval_seconds?: number
  range: ServiceStatusRange
  step_seconds: number
  bucket_seconds: number
  window_start: number
  window_end: number
  overall: ServiceStatusStats
  groups: ServiceStatusGroup[]
}

export interface ServiceStatusResponse {
  success: boolean
  message?: string
  data: ServiceStatusData
}
