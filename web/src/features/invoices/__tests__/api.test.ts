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
import { afterEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import {
  downloadInvoice,
  getInvoices,
  getInvoiceSources,
  performInvoiceOperation,
  prepareInvoiceOperation,
} from '../api'

afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

describe('invoice API boundary', () => {
  it('sends independent source cursors including an exhausted funding stream', async () => {
    const get = vi.spyOn(api, 'get').mockResolvedValue({
      data: {
        success: true,
        data: { items: [], next_topup: -1, next_redeem: -1 },
      },
    })
    const signal = new AbortController().signal
    expect(await getInvoiceSources(signal, -1, 25)).toEqual({
      items: [],
      next_topup: -1,
      next_redeem: -1,
    })
    expect(get).toHaveBeenCalledWith(
      '/api/user/invoices/sources?before_topup=-1&before_redeem=25',
      { signal }
    )
  })
  it('reads older invoice pages through the authenticated local endpoint', async () => {
    const get = vi
      .spyOn(api, 'get')
      .mockResolvedValue({ data: { success: true, data: { items: [] } } })
    const signal = new AbortController().signal
    expect(await getInvoices(false, signal, 123)).toEqual([])
    expect(get).toHaveBeenCalledWith('/api/user/invoices?before=123', {
      signal,
    })
  })

  it('binds configuration verification and submission to the same exact JSON bytes', async () => {
    const body = JSON.stringify({
      configuration: { version: 2 },
      api_key: 'fixture-secret',
    })
    const post = vi.spyOn(api, 'post').mockResolvedValue({
      data: { success: true, data: { scope: 'invoice.manage' } },
    })
    const put = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true, data: { version: 3 } } })
    const signal = new AbortController().signal
    await prepareInvoiceOperation('configure', 0, body, signal)
    await performInvoiceOperation('configure', 0, body, 'fixture-proof', signal)
    expect(post).toHaveBeenCalledWith(
      '/api/admin/invoices/prepare',
      body,
      expect.objectContaining({
        params: { action: 'configure', invoice_id: 0 },
        signal,
        singleUseAuthorization: true,
      })
    )
    expect(put).toHaveBeenCalledWith(
      '/api/admin/invoices/config',
      body,
      expect.objectContaining({
        headers: {
          'Content-Type': 'application/json',
          'X-Security-Proof': 'fixture-proof',
        },
        signal,
        singleUseAuthorization: true,
      })
    )
  })

  it('rejects active-content downloads before creating a browser URL', async () => {
    const create = vi.fn()
    vi.stubGlobal(
      'URL',
      class extends URL {
        static createObjectURL = create
      }
    )
    vi.spyOn(api, 'get').mockResolvedValue({
      data: new Blob(['<html>fixture</html>']),
      headers: { 'content-type': 'text/html' },
    })
    await expect(
      downloadInvoice(9, false, new AbortController().signal)
    ).rejects.toThrow('Invalid invoice download')
    expect(create).not.toHaveBeenCalled()
  })

  it.each([
    ['webhook_save', 'put', '/api/admin/invoices/webhook'],
    ['webhook_test', 'post', '/api/admin/invoices/webhook/test'],
  ] as const)(
    'routes %s through the protected local endpoint',
    async (action, method, path) => {
      const body = JSON.stringify({ version: 2 })
      const request = vi
        .spyOn(api, method)
        .mockResolvedValue({ data: { success: true, data: {} } })
      const signal = new AbortController().signal
      await performInvoiceOperation(action, 0, body, 'fixture-proof', signal)
      expect(request).toHaveBeenCalledWith(
        path,
        body,
        expect.objectContaining({
          signal,
          singleUseAuthorization: true,
          headers: {
            'Content-Type': 'application/json',
            'X-Security-Proof': 'fixture-proof',
          },
        })
      )
    }
  )

  it('downloads an original XML invoice as a local attachment', async () => {
    const create = vi.fn().mockReturnValue('blob:fixture')
    const revoke = vi.fn()
    vi.stubGlobal(
      'URL',
      class extends URL {
        static createObjectURL = create
        static revokeObjectURL = revoke
      }
    )
    const click = vi
      .spyOn(HTMLAnchorElement.prototype, 'click')
      .mockImplementation(function (this: HTMLAnchorElement) {
        expect(this.download).toBe('MapleAI-invoice-9.xml')
      })
    const get = vi.spyOn(api, 'get').mockResolvedValue({
      data: new Blob(['<invoice />']),
      headers: { 'content-type': 'application/xml' },
    })
    const signal = new AbortController().signal
    await downloadInvoice(9, false, signal, 'original')
    expect(get).toHaveBeenCalledWith('/api/user/invoices/9/download', {
      params: { format: 'original' },
      responseType: 'blob',
      signal,
    })
    expect(create).toHaveBeenCalledTimes(1)
    expect(click).toHaveBeenCalledTimes(1)
  })

  it('drops a completed download after its page request is cancelled', async () => {
    const create = vi.fn()
    vi.stubGlobal(
      'URL',
      class extends URL {
        static createObjectURL = create
      }
    )
    const controller = new AbortController()
    vi.spyOn(api, 'get').mockImplementation(async () => {
      controller.abort()
      return {
        data: new Blob(['%PDF-fixture']),
        headers: { 'content-type': 'application/pdf' },
      }
    })
    await downloadInvoice(9, false, controller.signal)
    expect(create).not.toHaveBeenCalled()
  })
})
