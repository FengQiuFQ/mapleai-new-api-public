import type { VerificationOperation } from '@/features/auth/secure-verification'
import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'
import {
  DEFAULT_ADMISSION_POLICY,
  type TokenAdmissionPolicy,
} from '@/lib/token-admission'

export type Team = {
  id: number
  subsite_id: number
  name: string
  description: string
  owner_id: number
  status: string
  quota: number
  reserved_quota: number
  used_quota: number
  max_members: number
  max_keys: number
  allow_member_keys: boolean
  daily_limit: number
  monthly_limit: number
  my_role?: TeamMember['role']
  my_quota_limit?: number
  my_used_quota?: number
  member_count?: number
}
export type TeamMember = {
  id: number
  user_id: number
  username?: string
  display_name?: string
  role: 'owner' | 'admin' | 'member'
  status: string
  quota_limit: number
  used_quota: number
  reserved_quota: number
}
export type TeamInvitation = {
  id: number
  team_id: number
  team_name?: string
  invitee_id: number
  role: string
  status: string
  used_count: number
  max_uses: number
  expires_time: number
  token?: string
}
export type TeamKey = {
  id: number
  name: string
  key: string
  user_id: number
  status: number
  expired_time: number
  remain_quota: number
  unlimited_quota: boolean
  group: string
  auto_groups: string[] | null
  cross_group_retry: boolean
  model_limits_enabled: boolean
  model_limits: string
  allow_ips: string | null
  admission: TokenAdmissionPolicy
}
export type TeamWalletEntry = {
  id: number
  action: string
  amount: number
  actor_id: number
  ref_id: string
  team_quota_after: number
  created_time: number
}
export type TeamUsage = {
  items: {
    id: number
    user_id: number
    request_id: string
    actual: number
    input_tokens: number
    output_tokens: number
    completed_time: number
  }[]
  summary: {
    requests: number
    quota: number
    input_tokens: number
    output_tokens: number
    cache_tokens: number
  }
}
export type TeamKeyGrant = Extract<
  VerificationOperation,
  { scope: 'team.key' }
>['context']['grant']

export async function teamRead<T>(path = '', signal?: AbortSignal): Promise<T> {
  const response = await api.get<{
    success: boolean
    message?: string
    data: T
  }>(`/api/team${path}`, { signal })
  return requireServerSuccess(response.data).data
}
export async function teamWrite<T>(
  method: 'post' | 'patch' | 'put' | 'delete',
  path: string,
  body?: unknown,
  proof?: string,
  signal?: AbortSignal
): Promise<T> {
  const response = await api.request<{
    success: boolean
    message?: string
    data: T
  }>({
    method,
    url: `/api/team${path}`,
    data: body,
    signal,
    headers: proof ? { 'X-Security-Proof': proof } : undefined,
    singleUseAuthorization: true,
  })
  return requireServerSuccess(response.data).data
}

export const defaultTeamKeyGrant: TeamKeyGrant = {
  name: '',
  status: 1,
  expired_time: -1,
  remain_quota: 0,
  unlimited_quota: false,
  group: '',
  auto_groups: [],
  cross_group_retry: false,
  model_limits_enabled: false,
  model_limits: '',
  allow_ips: '',
  admission: DEFAULT_ADMISSION_POLICY,
}

export const TEAM_ROLE_LABELS = {
  owner: 'Owner',
  admin: 'Admin',
  member: 'Member',
} as const
export const TEAM_STATUS_LABELS: Record<string, string> = {
  active: 'Active',
  disabled: 'Disabled',
  suspended: 'Suspended',
  pending: 'Pending',
  accepted: 'Accepted',
  declined: 'Declined',
  revoked: 'Revoked',
  expired: 'Expired',
}
