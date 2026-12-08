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
import { authRequestOptions, authResult } from '@/lib/secure-verification'
import { requireServerSuccess } from '@/lib/server-error-message'

import type {
  InvoiceAdminAction,
  InvoiceApplication,
  InvoiceConfig,
  InvoiceOptions,
  InvoicePreview,
  InvoiceRecord,
  InvoiceSelection,
  InvoiceSourcePage,
  InvoiceUpstreamStatus,
} from './types'

interface Response<T> {
  success: boolean
  data: T
  message?: string
}
export const INVOICE_QUERY_KEY = ['invoices'] as const

async function get<T>(path: string, signal?: AbortSignal): Promise<T> {
  return requireServerSuccess(
    (await api.get<Response<T>>(path, { signal })).data
  ).data
}

export const getInvoiceOptions = (signal?: AbortSignal) =>
  get<InvoiceOptions>('/api/user/invoices/options', signal)
export const getInvoiceSources = (
  signal?: AbortSignal,
  beforeTopup = 0,
  beforeRedeem = 0
) =>
  get<InvoiceSourcePage>(
    `/api/user/invoices/sources?before_topup=${beforeTopup}&before_redeem=${beforeRedeem}`,
    signal
  )
export const getInvoiceConfig = (signal?: AbortSignal) =>
  get<InvoiceConfig>('/api/admin/invoices/config', signal)
export const getInvoiceUpstreamStatus = (signal?: AbortSignal) =>
  get<InvoiceUpstreamStatus>('/api/admin/invoices/upstream-status', signal)
export const getInvoices = async (
  admin: boolean,
  signal?: AbortSignal,
  before = 0
) =>
  (
    await get<{ items: InvoiceRecord[] }>(
      `/api/${admin ? 'admin' : 'user'}/invoices${admin ? '/orders' : ''}${before > 0 ? `?before=${before}` : ''}`,
      signal
    )
  ).items
export const getInvoice = (id: number, admin: boolean, signal?: AbortSignal) =>
  get<InvoiceRecord>(`/api/${admin ? 'admin' : 'user'}/invoices/${id}`, signal)

export async function previewInvoice(
  selection: InvoiceSelection,
  signal: AbortSignal
) {
  return requireServerSuccess(
    (
      await api.post<Response<InvoicePreview>>(
        '/api/user/invoices/preview',
        selection,
        { signal }
      )
    ).data
  ).data
}

export async function submitInvoice(
  request: InvoiceApplication,
  signal: AbortSignal
) {
  return requireServerSuccess(
    (
      await api.post<
        Response<{ invoice: InvoiceRecord; idempotent_replay: boolean }>
      >('/api/user/invoices', request, { signal, singleUseAuthorization: true })
    ).data
  ).data
}

export async function syncInvoice(
  id: number,
  admin: boolean,
  signal: AbortSignal
) {
  return requireServerSuccess(
    (
      await api.post<Response<InvoiceRecord>>(
        `/api/${admin ? 'admin' : 'user'}/invoices/${id}/sync`,
        {},
        { signal, singleUseAuthorization: true }
      )
    ).data
  ).data
}

export function prepareInvoiceOperation(
  action: InvoiceAdminAction,
  id: number,
  body: string,
  signal: AbortSignal
): Promise<VerificationOperation> {
  return authResult(
    api.post('/api/admin/invoices/prepare', body, {
      ...authRequestOptions,
      params: { action, invoice_id: id },
      headers: { 'Content-Type': 'application/json' },
      signal,
      singleUseAuthorization: true,
    })
  )
}

export function performInvoiceOperation<T>(
  action: InvoiceAdminAction,
  id: number,
  body: string,
  proof: string,
  signal: AbortSignal
): Promise<T> {
  const options = {
    ...authRequestOptions,
    headers: { 'Content-Type': 'application/json', 'X-Security-Proof': proof },
    signal,
    singleUseAuthorization: true,
  }
  if (action === 'configure') {
    return authResult(api.put('/api/admin/invoices/config', body, options))
  }
  if (action === 'webhook_save') {
    return authResult(api.put('/api/admin/invoices/webhook', body, options))
  }
  if (action === 'webhook_test') {
    return authResult(
      api.post('/api/admin/invoices/webhook/test', body, options)
    )
  }
  return authResult(
    api.post(`/api/admin/invoices/${id}/${action}`, body, options)
  )
}

export async function downloadInvoice(
  id: number,
  admin: boolean,
  signal: AbortSignal,
  format: 'pdf' | 'original' = 'pdf'
) {
  const response = await api.get<Blob>(
    `/api/${admin ? 'admin' : 'user'}/invoices/${id}/download`,
    { params: { format }, responseType: 'blob', signal }
  )
  if (signal.aborted) return
  const type = String(response.headers['content-type'] ?? '')
    .split(';', 1)[0]
    ?.toLowerCase()
  const extensions: Record<string, string> = {
    'application/pdf': 'pdf',
    'application/xml': 'xml',
    'text/xml': 'xml',
    'application/ofd': 'ofd',
    'application/zip': 'zip',
    'image/png': 'png',
    'image/jpeg': 'jpg',
    'application/octet-stream': 'bin',
  }
  const extension = type ? extensions[type] : undefined
  if (
    !extension ||
    (format === 'pdf' && type !== 'application/pdf') ||
    response.data.size > 32 * 1024 * 1024
  ) {
    throw new Error('Invalid invoice download')
  }
  const url = URL.createObjectURL(new Blob([response.data], { type }))
  const link = document.createElement('a')
  link.href = url
  link.download = `MapleAI-invoice-${id}.${extension}`
  link.click()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}
