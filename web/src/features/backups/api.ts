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
import type { VerificationOperation } from '@/features/auth/secure-verification/types'
import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

export const BACKUP_QUERY_KEY = ['admin-backups'] as const
export type BackupAction =
  | 's3_config'
  | 'github_config'
  | 'schedule'
  | 'test_s3'
  | 'test_github'
  | 'create'
  | 'delete'
  | 'download'
  | 'restore'
export interface BackupS3 {
  endpoint: string
  region: string
  bucket: string
  access_key_id: string
  secret_access_key?: string
  prefix: string
  force_path_style: boolean
}
export interface BackupGitHub {
  repository: string
  token?: string
  token_configured?: boolean
  tag_prefix: string
  api_base_url: string
}
export interface BackupSchedule {
  enabled: boolean
  cron_expr: string
  retain_days: number
  retain_count: number
  disable_cleanup: boolean
  storage_provider: 's3' | 'github'
  critical_only: boolean
  age_recipients: string[]
  max_rate_mbps: number
}
export interface BackupConfiguration {
  enabled: boolean
  restore_allowed: boolean
  restore_disabled_reason?: string
  encryption_key_configured: boolean
  database_engine: string
  s3?: BackupS3
  s3_configured?: boolean
  github?: BackupGitHub
  github_configured?: boolean
  schedule?: BackupSchedule
}
export interface BackupRecord {
  id: string
  status: string
  backup_type: string
  file_name: string
  size_bytes: number
  started_at: string
  finished_at?: string
  progress?: string
  encrypted: boolean
  scope?: string
  sha256: string
  storage_provider?: string
  restore_status?: string
  error_message?: string
  restore_error?: string
}
export interface BackupDownload {
  url?: string
  parts?: { index: number; size_bytes: number; url: string }[]
}
interface Response<T> {
  success: boolean
  message?: string
  data: T
}
const endpoint = '/api/admin/backups'
export async function getBackupConfiguration(signal?: AbortSignal) {
  return requireServerSuccess(
    (
      await api.get<Response<BackupConfiguration>>(`${endpoint}/config`, {
        signal,
      })
    ).data
  ).data
}
export async function listBackups(signal?: AbortSignal) {
  return (
    requireServerSuccess(
      (
        await api.get<Response<BackupRecord[]>>(`${endpoint}/records`, {
          signal,
        })
      ).data
    ).data ?? []
  )
}
export async function prepareBackupOperation(
  action: BackupAction,
  id: string,
  raw: string,
  signal: AbortSignal
) {
  return requireServerSuccess(
    (
      await api.post<
        Response<Extract<VerificationOperation, { scope: 'backup.manage' }>>
      >(`${endpoint}/prepare`, raw, {
        params: { action, record_id: id },
        signal,
        headers: { 'Content-Type': 'application/json' },
      })
    ).data
  ).data
}
export async function executeBackupOperation<T>(
  action: BackupAction,
  id: string,
  revision: number,
  raw: string,
  proof: string,
  signal: AbortSignal
) {
  return requireServerSuccess(
    (
      await api.post<Response<T>>(`${endpoint}/execute/${action}`, raw, {
        params: { record_id: id, revision },
        headers: {
          'Content-Type': 'application/json',
          'X-Security-Proof': proof,
        },
        singleUseAuthorization: true,
        signal,
      })
    ).data
  ).data
}
