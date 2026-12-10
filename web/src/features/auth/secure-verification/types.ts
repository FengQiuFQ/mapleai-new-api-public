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
import type { AuthBundle } from '@/stores/auth-store'

export type VerificationMethod =
  | '2fa'
  | 'passkey'
  | 'password'
  | 'oauth'
  | 'session'
export type SecurityProofScope =
  | 'app.device.authorize'
  | 'app.token.create.approve'
  | 'admin.email-blacklist.manage'
  | 'gemini.cache.reconcile'
  | 'channel.key.read'
  | 'passkey.register'
  | 'passkey.delete'
  | '2fa.setup'
  | '2fa.disable'
  | '2fa.backup_codes.regenerate'
  | 'access_token.generate'
  | 'access_token.update'
  | 'access_token.revoke'
  | 'account.binding.bind'
  | 'account.binding.unbind'
  | 'account.password.set'
  | 'account.password.change'
  | 'account.delete'
  | 'admin.user.create'
  | 'admin.user.update'
  | 'admin.user.delete'
  | 'admin.user.manage'
  | 'admin.user.passkey.reset'
  | 'admin.user.2fa.disable'
  | 'admin.user.binding.clear'
  | 'team.wallet'
  | 'team.ownership'
  | 'team.key'
  | 'admin.registration-invitation.manage'
  | 'crypto.wallet.manage'
  | 'crypto.merchant.manage'
  | 'payment.event.replay'
  | 'payment.refund.request'
  | 'payment.refund.approve'
  | 'payment.refund.reject'
  | 'payment.refund.reconcile'
  | 'payment.refund.config'
  | 'token.secret.manage'
  | 'token.create'
  | 'token.create.preference'
  | 'ops.capture'
  | 'ops.small'
  | 'gemini.cache.reconcile'
  | 'backup.manage'
  | 'invoice.manage'
  | 'subsite.manage'

/** ManageUser actions that change a user's status or role and need step-up. */
export type AdminUserManageAction = 'disable' | 'enable' | 'promote' | 'demote'

export type VerificationOperation =
  | { scope: 'app.device.authorize'; context: { request_id: string } }
  | {
      scope: 'app.token.create.approve'
      context: {
        request_id: string
        operation: Extract<VerificationOperation, { scope: 'token.create' }>
      }
    }
  | {
      scope: 'ops.small'
      context: {
        action: 'configure' | 'clear' | 'detail' | 'export'
        record_id: number
        digest: string
      }
    }
  | {
      scope: 'gemini.cache.reconcile'
      context: {
        submission_id: number
        expected_version: number
        digest: string
      }
    }
  | {
      scope: 'token.create'
      context: {
        action: 'create' | 'rotate'
        digest: string
        preference_version: number
        token_ids: number[]
        credential_versions: number[]
      }
    }
  | {
      scope: 'token.create.preference'
      context: { mode: 'auto' | 'on' | 'off'; expected_version: number }
    }
  | {
      scope: 'invoice.manage'
      context: {
        action:
          | 'configure'
          | 'approve'
          | 'reject'
          | 'cancel'
          | 'sync'
          | 'webhook_save'
          | 'webhook_test'
        invoice_id: number
        version: number
        digest: string
      }
    }
  | {
      scope: 'backup.manage'
      context: {
        action:
          | 's3_config'
          | 'github_config'
          | 'schedule'
          | 'test_s3'
          | 'test_github'
          | 'create'
          | 'delete'
          | 'download'
          | 'restore'
        record_id: string
        revision: number
        digest: string
      }
    }
  | {
      scope: 'token.secret.manage'
      context: {
        token_id: number
        action: 'read' | 'seal' | 'delete' | 'rotate' | 'claim'
        credential_version: number
        digest: string
      }
    }
  | {
      scope: 'ops.capture'
      context: {
        action:
          | 'configure'
          | 'create'
          | 'stop'
          | 'delete'
          | 'content'
          | 'export'
        task_id: string
        record_id: string
        part: string
        offset: number
        digest: string
      }
    }
  | {
      scope: 'crypto.merchant.manage'
      context: {
        action: 'configure' | 'retry' | 'close_review'
        order_id: string
        digest: string
      }
    }
  | {
      scope: 'payment.event.replay'
      context: { event_id: number; version: number }
    }
  | {
      scope: 'payment.refund.request'
      context: {
        source_kind: string
        source_id: string
        amount: string
        reason: string
        idempotency_key: string
        force: boolean
        deduct: boolean
      }
    }
  | {
      scope: 'payment.refund.approve' | 'payment.refund.reconcile'
      context: { refund_id: number; version: number }
    }
  | {
      scope: 'payment.refund.reject'
      context: { refund_id: number; version: number; reason: string }
    }
  | {
      scope: 'payment.refund.config'
      context: {
        version: number
        stripe_enabled: boolean
        epay_enabled: boolean
        allow_user_refund: boolean
        allow_subsite_refund: boolean
      }
    }
  | {
      scope: 'admin.email-blacklist.manage'
      context:
        | { action: 'policy'; emails: string[] }
        | { action: 'disable'; user_ids: number[] }
    }
  | {
      scope: 'subsite.manage'
      context: {
        subsite_id: number
        action:
          | 'create'
          | 'review'
          | 'lifecycle'
          | 'policy'
          | 'distribution'
          | 'transfer'
          | 'commission'
          | 'redeem_issue'
          | 'redeem_revoke'
          | 'bonus_clawback'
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
          | 'usage_export'
          | 'fulfillment_retry'
        target_id: number
        revision: number
        digest: string
      }
    }
  | {
      scope: 'team.wallet'
      context: {
        team_id: number
        action: 'deposit' | 'withdraw'
        amount: number
        ref_id: string
        note: string
      }
    }
  | {
      scope: 'team.ownership'
      context: {
        team_id: number
        action: 'transfer' | 'dissolve'
        target_id: number
      }
    }
  | {
      scope: 'team.key'
      context: {
        team_id: number
        action: 'create' | 'update'
        token_id: number
        grant: {
          name: string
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
          admission?: {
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
        }
      }
    }
  | {
      scope: 'admin.registration-invitation.manage'
      context:
        | {
            action: 'generate'
            name: string
            count: number
            expires_at: number
          }
        | {
            action: 'update'
            invitation_id: number
            expected_version: number
            name: string
            status: 'active' | 'revoked'
            expires_at: number
          }
        | { action: 'delete'; invitation_id: number; expected_version: number }
        | { action: 'policy'; required: boolean }
    }
  | {
      scope: 'crypto.wallet.manage'
      context: {
        action:
          | 'configure'
          | 'wallet_import'
          | 'wallet_unlock'
          | 'wallet_lock'
          | 'wallet_rotate'
          | 'sweep'
          | 'reconcile'
          | 'revoke'
          | 'shared_confirm'
          | 'shared_cancel'
        resource: string
        revision: number
        digest: string
      }
    }
  | { scope: 'channel.key.read'; context: { channel_id: number } }
  | {
      scope: 'account.binding.bind'
      context: { provider: string; email?: string; code?: string }
    }
  | { scope: 'account.binding.unbind'; context: { provider_id: number } }
  | { scope: 'passkey.delete'; context?: { credential_id: number } }
  | { scope: 'admin.user.create'; context: { role: number } }
  | {
      scope:
        | 'admin.user.update'
        | 'admin.user.delete'
        | 'admin.user.passkey.reset'
      context: { user_id: number }
    }
  | {
      scope: 'admin.user.2fa.disable'
      context: { user_id: number; reason: string }
    }
  | {
      scope: 'admin.user.manage'
      context: { user_id: number; action: AdminUserManageAction }
    }
  | {
      scope: 'admin.user.binding.clear'
      context:
        | { user_id: number; binding_type: string }
        | { user_id: number; provider_id: number }
    }
  | {
      scope: 'access_token.generate'
      context: { scopes: string[]; expires_at: number }
    }
  | {
      scope: 'access_token.update'
      context: { token_id: number; scopes: string[] }
    }
  | {
      scope: 'access_token.revoke'
      context: { token_id: number } | { legacy: true }
    }
  | {
      scope: Exclude<
        SecurityProofScope,
        | 'app.token.create.approve'
        | 'gemini.cache.reconcile'
        | 'channel.key.read'
        | 'passkey.delete'
        | 'account.binding.bind'
        | 'account.binding.unbind'
        | 'access_token.generate'
        | 'access_token.update'
        | 'access_token.revoke'
        | `admin.user.${string}`
        | 'team.wallet'
        | 'team.ownership'
        | 'team.key'
        | 'admin.registration-invitation.manage'
        | 'crypto.wallet.manage'
        | 'crypto.merchant.manage'
        | 'payment.event.replay'
        | `payment.refund.${string}`
        | 'token.secret.manage'
        | 'token.create'
        | 'token.create.preference'
        | 'ops.capture'
        | 'ops.small'
        | 'backup.manage'
        | 'invoice.manage'
        | 'subsite.manage'
      >
      context?: Record<string, never>
    }

export interface SecurityProof {
  proof_token: string
  expires_at: number
  method: VerificationMethod
  scope: SecurityProofScope
}

export interface VerificationRequirements {
  scope: SecurityProofScope | 'auth.login'
  methods: { method: VerificationMethod; available: boolean; reason?: string }[]
  oauth_providers: { slug: string; name: string }[]
  password_encryption_enabled: boolean
}

export type VerificationInput =
  | { method: '2fa'; code: string }
  | { method: 'password'; password: string }
  | { method: 'passkey'; rpID?: string }
  | { method: 'oauth'; provider: string }
  | { method: 'session' }

export type RequestVerificationOptions = VerificationOperation & {
  requiredMethod?: VerificationMethod
  title?: string
  description?: string
}

export interface LoginChallenge {
  require_verification: true
  flow_token: string
  expires_at: number
  methods: VerificationRequirements['methods']
}

export interface RequestLoginVerificationOptions {
  scope: 'auth.login'
  challenge: LoginChallenge
  title?: string
  description?: string
}

export type VerificationRequest =
  | RequestVerificationOptions
  | RequestLoginVerificationOptions
export type LoginResult = AuthBundle | LoginChallenge

export type SecureVerificationState =
  | { phase: 'idle' }
  | { phase: 'loading'; request: VerificationRequest }
  | { phase: 'error'; request: VerificationRequest; error: string }
  | {
      phase: 'ready' | 'verifying'
      request: VerificationRequest
      requirements: VerificationRequirements
      input: VerificationInput | null
      error?: string
    }
