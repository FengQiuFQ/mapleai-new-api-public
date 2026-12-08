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
import type { ApiRequestConfig } from '@/lib/http-client'
import { getServerErrorSources } from '@/lib/server-error-message'

/** Header that carries the single-use Cap verification token. */
export const CAP_TOKEN_HEADER = 'X-Cap-Token'
export const TURNSTILE_TOKEN_HEADER = 'X-Turnstile-Token'

/** Used when a cached `/api/status` predates the `cap_api_endpoint` field. */
export const DEFAULT_CAP_API_ENDPOINT = '/api/cap/'

/** Actions a Cap token can be solved for; the server binds each token to one. */
export type HumanVerificationScope =
  | 'login'
  | 'register'
  | 'email'
  | 'reset'
  | 'checkin'

/** Stable codes of a request rejected by Turnstile or Cap. */
export type HumanCheckCode =
  | 'HUMAN_CHECK_REQUIRED'
  | 'HUMAN_CHECK_FAILED'
  | 'HUMAN_CHECK_UNAVAILABLE'

const humanCheckCodes: ReadonlySet<string> = new Set([
  'HUMAN_CHECK_REQUIRED',
  'HUMAN_CHECK_FAILED',
  'HUMAN_CHECK_UNAVAILABLE',
])

export interface HumanVerificationTokens {
  turnstile: string
  cap: string
  external?: string
  randstr?: string
}

/** Request parts that carry the verification tokens of one submission. */
export interface HumanVerificationRequest {
  params: Record<string, never>
  headers: {
    [CAP_TOKEN_HEADER]?: string
    [TURNSTILE_TOKEN_HEADER]?: string
    'X-Captcha-Token'?: string
    'X-Captcha-Randstr'?: string
  }
}

export function buildHumanVerificationRequest(
  tokens: HumanVerificationTokens
): HumanVerificationRequest {
  return {
    params: {},
    headers: {
      ...(tokens.turnstile
        ? { [TURNSTILE_TOKEN_HEADER]: tokens.turnstile }
        : {}),
      ...(tokens.cap ? { [CAP_TOKEN_HEADER]: tokens.cap } : {}),
      ...(tokens.external ? { 'X-Captcha-Token': tokens.external } : {}),
      ...(tokens.randstr ? { 'X-Captcha-Randstr': tokens.randstr } : {}),
    },
  }
}

/**
 * Merge verification tokens into request headers. GET de-duplication
 * ignores headers, so it is turned off: two submissions with different
 * single-use tokens must never collapse into one request.
 */
export function withHumanVerification(
  config: ApiRequestConfig,
  verification?: HumanVerificationRequest
): ApiRequestConfig {
  if (!verification) return config
  return {
    ...config,
    params: { ...config.params, ...verification.params },
    headers: { ...config.headers, ...verification.headers },
    disableDuplicate: true,
  }
}

/** The human-check code of a failed response or error, if it has one. */
export function getHumanCheckCode(value: unknown): HumanCheckCode | null {
  for (const source of getServerErrorSources(value)) {
    if (typeof source.code === 'string' && humanCheckCodes.has(source.code)) {
      return source.code as HumanCheckCode
    }
  }
  return null
}
