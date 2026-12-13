import axios from 'axios'

import type {
  VerificationMethod,
  VerificationOperation,
} from '@/features/auth/secure-verification/types'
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
import {
  AuthOperationError,
  authRequestOptions,
  authResult,
} from '@/lib/secure-verification'

import type {
  ApiKey,
  ApiResponse,
  GetApiKeysParams,
  GetApiKeysResponse,
  SearchApiKeysParams,
  ApiKeyFormData,
  TokenAutoGroupsConfig,
  TokenSecretAction,
  TokenVerificationMode,
  TokenVerificationState,
  TokenSecretEnvelope,
} from './types'

export interface PreparedTokenSecret {
  operation: VerificationOperation
  required_method?: VerificationMethod
}

export interface PreparedTokenIssuance {
  state: TokenVerificationState
  operation: VerificationOperation
}

export function getTokenVerification(): Promise<TokenVerificationState> {
  return authResult(api.get('/api/token/verification', authRequestOptions))
}

export function prepareTokenIssuance(
  action: 'create' | 'rotate',
  id: number,
  body: string,
  signal: AbortSignal
): Promise<PreparedTokenIssuance> {
  const path =
    action === 'create'
      ? '/api/token/prepare-create'
      : `/api/token/${id}/prepare-rotate`
  return authResult(
    api.post(path, body, {
      ...authRequestOptions,
      headers: { 'Content-Type': 'application/json' },
      signal,
      singleUseAuthorization: true,
    })
  )
}

export class TokenCreationError extends AuthOperationError {
  constructor(
    error: unknown,
    readonly outcomeUnknown: boolean
  ) {
    const failure = AuthOperationError.from(error)
    super(failure.message, failure.code, { cause: failure })
  }
}

export async function issueApiKey(
  body: string,
  proof: string | undefined,
  signal: AbortSignal
): Promise<ApiKey> {
  let rejected = false
  try {
    const response = await api.post('/api/token/', body, {
      ...authRequestOptions,
      headers: {
        'Content-Type': 'application/json',
        ...(proof ? { 'X-Security-Proof': proof } : {}),
      },
      signal,
      singleUseAuthorization: true,
    })
    rejected = response.data?.success === false
    if (rejected) return await authResult<ApiKey>(Promise.resolve(response))
    const data = response.data?.data as ApiKey | undefined
    if (
      response.data?.success !== true ||
      !data ||
      !Number.isInteger(data.id) ||
      data.id <= 0 ||
      typeof data.name !== 'string' ||
      typeof data.key !== 'string' ||
      !data.key
    ) {
      throw new AuthOperationError(
        'Creation returned no valid receipt. Retry to recover this request.'
      )
    }
    return data
  } catch (error) {
    const status = axios.isAxiosError(error)
      ? error.response?.status
      : undefined
    const explicitClientRejection =
      axios.isAxiosError(error) &&
      status !== undefined &&
      status >= 400 &&
      status < 500 &&
      error.response?.data?.success === false
    throw new TokenCreationError(error, !rejected && !explicitClientRejection)
  }
}

export function setTokenVerification(
  body: { mode: TokenVerificationMode; expected_version: number },
  proof: string | undefined,
  signal: AbortSignal
): Promise<{ state: TokenVerificationState; changed: boolean }> {
  return authResult(
    api.put('/api/token/verification', body, {
      ...authRequestOptions,
      headers: proof ? { 'X-Security-Proof': proof } : undefined,
      signal,
      singleUseAuthorization: true,
    })
  )
}

export function prepareTokenSecret(
  id: number,
  action: TokenSecretAction,
  body: string,
  signal: AbortSignal
): Promise<PreparedTokenSecret> {
  return authResult(
    api.post(`/api/token/${id}/secret/prepare`, body, {
      ...authRequestOptions,
      params: { action },
      headers: { 'Content-Type': 'application/json' },
      signal,
      singleUseAuthorization: true,
    })
  )
}

export function performTokenSecret<T>(
  id: number,
  action: TokenSecretAction,
  body: string,
  proof: string | undefined,
  signal: AbortSignal
): Promise<T> {
  const options = {
    ...authRequestOptions,
    headers: {
      'Content-Type': 'application/json',
      ...(proof ? { 'X-Security-Proof': proof } : {}),
    },
    signal,
    singleUseAuthorization: true,
  }
  if (action === 'seal') {
    return authResult(api.put(`/api/token/${id}/secret`, body, options))
  }
  if (action === 'delete') {
    return authResult(
      api.delete(`/api/token/${id}/secret`, { ...options, data: body })
    )
  }
  let path = 'key'
  if (action === 'read') {
    path = 'secret/read'
  }
  if (action === 'rotate') {
    path = 'rotate'
  }
  return authResult(api.post(`/api/token/${id}/${path}`, body, options))
}

// ============================================================================
// API Key Management
// ============================================================================

// Get paginated API keys list
export async function getApiKeys(
  params: GetApiKeysParams = {},
  signal?: AbortSignal
): Promise<GetApiKeysResponse> {
  const { p = 1, size = 10, status, group } = params
  const query = new URLSearchParams({ p: String(p), size: String(size) })
  if (status) query.set('status', status)
  if (group !== undefined) query.set('group', group)
  const res = await api.get(`/api/token/?${query.toString()}`, {
    signal,
    disableDuplicate: Boolean(signal),
  })
  return res.data
}

// Search API keys by keyword or token (with pagination)
export async function searchApiKeys(
  params: SearchApiKeysParams,
  signal?: AbortSignal
): Promise<GetApiKeysResponse> {
  const { keyword = '', token = '', p, size, status, group } = params
  if (token) {
    const res = await api.post('/api/token/search', params, {
      signal,
      disableDuplicate: true,
    })
    return res.data
  }
  const queryParams = new URLSearchParams()
  if (keyword) queryParams.set('keyword', keyword)
  if (token) queryParams.set('token', token)
  if (p != null) queryParams.set('p', String(p))
  if (size != null) queryParams.set('size', String(size))
  if (status) queryParams.set('status', status)
  if (group !== undefined) queryParams.set('group', group)
  const res = await api.get(`/api/token/search?${queryParams.toString()}`)
  return res.data
}

// Get single API key by ID
export async function getApiKey(id: number): Promise<ApiResponse<ApiKey>> {
  const res = await api.get(`/api/token/${id}`)
  return res.data
}

export async function getApiKeyModels(
  id: number,
  signal?: AbortSignal
): Promise<ApiResponse<string[]>> {
  const res = await api.get(`/api/token/${id}?view=models`, {
    signal,
    disableDuplicate: true,
  })
  return res.data
}

// Get the current user's global Auto order and the per-token selection limit.
export async function getTokenAutoGroups(): Promise<
  ApiResponse<TokenAutoGroupsConfig>
> {
  const res = await api.get('/api/token/auto-groups')
  return res.data
}

// Create a new API key
export async function createApiKey(
  data: ApiKeyFormData
): Promise<ApiResponse<ApiKey>> {
  const res = await api.post('/api/token/', data)
  return res.data
}

// Update an existing API key
export async function updateApiKey(
  data: ApiKeyFormData & { id: number }
): Promise<ApiResponse<ApiKey>> {
  const res = await api.put('/api/token/', data)
  return res.data
}

// Delete a single API key
export async function deleteApiKey(id: number): Promise<ApiResponse> {
  const res = await api.delete(`/api/token/${id}/`)
  return res.data
}

// Batch delete multiple API keys
export async function batchDeleteApiKeys(
  ids: number[]
): Promise<ApiResponse<number>> {
  const res = await api.post('/api/token/batch', { ids })
  return res.data
}

// Update API key status (enable/disable)
export async function updateApiKeyStatus(
  id: number,
  status: number
): Promise<ApiResponse<ApiKey>> {
  const res = await api.put('/api/token/?status_only=true', { id, status })
  return res.data
}

// Fetch the real (unmasked) key for a token by ID
export interface TokenKeyResponse {
  success: boolean
  code?: string
  message?: string
  data?: { key?: string; envelope?: TokenSecretEnvelope | null }
}

export async function fetchTokenKey(
  id: number,
  key?: string,
  signal?: AbortSignal
): Promise<TokenKeyResponse> {
  try {
    const res = await api.post(`/api/token/${id}/key`, key ? { key } : {}, {
      ...authRequestOptions,
      signal,
      singleUseAuthorization: true,
    })
    return res.data
  } catch (error) {
    if (
      axios.isAxiosError<TokenKeyResponse>(error) &&
      error.response &&
      ['TOKEN_KEY_COPY_UNAVAILABLE', 'TOKEN_KEY_RESTORE_REQUIRED'].includes(
        error.response?.data?.code ?? ''
      )
    ) {
      return error.response.data
    }
    throw error
  }
}

// Batch fetch real (unmasked) keys for multiple tokens
export async function fetchTokenKeysBatch(ids: number[]): Promise<{
  success: boolean
  message?: string
  data?: { keys: Record<number, string> }
}> {
  const res = await api.post('/api/token/batch/keys', { ids })
  return res.data
}

export interface ApiKeyFieldPatch {
  group?: string
  status?: number
  remain_quota?: number
  unlimited_quota?: boolean
  expired_time?: number
  allow_ips?: string
  quota_5h?: number
  quota_1d?: number
  quota_7d?: number
}

export class TokenPatchError extends Error {
  constructor(
    message: string,
    readonly outcomeUnknown: boolean
  ) {
    super(message)
  }
}

export async function patchApiKeyFields(
  id: number,
  patch: ApiKeyFieldPatch,
  signal: AbortSignal
): Promise<ApiKey> {
  try {
    const response = await api.patch<ApiResponse<ApiKey>>(
      `/api/token/${id}`,
      patch,
      {
        ...authRequestOptions,
        signal,
        singleUseAuthorization: true,
      }
    )
    const receipt = response.data
    if (receipt.success === false) {
      throw new TokenPatchError(receipt.message || 'Update failed', false)
    }
    if (receipt.success !== true || receipt.data?.id !== id) {
      throw new TokenPatchError('Update returned no valid receipt', true)
    }
    return receipt.data
  } catch (error) {
    if (error instanceof TokenPatchError) throw error
    const explicit =
      axios.isAxiosError(error) && error.response?.data?.success === false
    throw new TokenPatchError(AuthOperationError.from(error).message, !explicit)
  }
}
