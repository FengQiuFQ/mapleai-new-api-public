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
import { authRequestOptions, authResult } from '@/lib/secure-verification'

import type { VerificationOperation } from '../secure-verification/types'

export interface AppTokenProofAuthorization {
  request_id: string
  expires_at: number
  operation: Extract<
    VerificationOperation,
    { scope: 'app.token.create.approve' }
  >
}

export function inspectTokenProof(
  requestID: string,
  signal: AbortSignal
): Promise<AppTokenProofAuthorization> {
  return authResult<AppTokenProofAuthorization>(
    api.get('/api/app/token/proof/authorization', {
      ...authRequestOptions,
      params: { request_id: requestID },
      signal,
    })
  )
}

export function decideTokenProof(
  requestID: string,
  approve: boolean,
  proof?: string
): Promise<{ approved: boolean }> {
  return authResult<{ approved: boolean }>(
    api.post(
      `/api/app/token/proof/${approve ? 'approve' : 'deny'}`,
      { request_id: requestID },
      {
        ...authRequestOptions,
        headers: proof ? { 'X-Security-Proof': proof } : undefined,
      }
    )
  )
}
