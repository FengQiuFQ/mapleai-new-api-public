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

import { getApiKeys } from '../../api'
import {
  discoverKeyModels,
  getGuideApiKeys,
  isGuideTextModel,
} from '../key-models'

vi.mock('../../api', () => ({ getApiKeys: vi.fn() }))
afterEach(() => {
  vi.unstubAllGlobals()
  vi.clearAllMocks()
})

describe('key-scoped client configuration', () => {
  it('discovers with the exact key and never sends console cookies or follows redirects', async () => {
    const fetch = vi.fn().mockResolvedValue({
      ok: true,
      json: async () => ({
        data: [
          { id: 'gpt-5.4' },
          { id: 'gpt-5.4' },
          { id: '<script>' },
          { id: 'codex-auto-review' },
          { id: 'openai/CODEX-AUTO-REVIEW' },
          null,
        ],
      }),
    })
    vi.stubGlobal('fetch', fetch)
    const controller = new AbortController()
    expect(
      await discoverKeyModels(
        'https://gateway.example/v1',
        'sk-private',
        controller.signal
      )
    ).toEqual(['gpt-5.4'])
    expect(String(fetch.mock.calls[0][0])).toBe(
      'https://gateway.example/v1/models'
    )
    expect(fetch.mock.calls[0][1]).toMatchObject({
      headers: { Authorization: 'Bearer sk-private' },
      credentials: 'omit',
      redirect: 'error',
      signal: controller.signal,
    })
  })

  it('does not replace failed model discovery with account-wide choices', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue({ ok: false, status: 403 })
    )
    await expect(
      discoverKeyModels('https://gateway.example', 'sk-private')
    ).rejects.toThrow('403')
  })

  it('loads later key pages and deduplicates keys if rows move during pagination', async () => {
    vi.mocked(getApiKeys)
      .mockResolvedValueOnce({
        success: true,
        data: { items: [{ id: 1 }] as never, total: 3, page: 1, page_size: 2 },
      })
      .mockResolvedValueOnce({
        success: true,
        data: {
          items: [{ id: 1 }, { id: 3 }] as never,
          total: 3,
          page: 2,
          page_size: 2,
        },
      })
    expect((await getGuideApiKeys()).map((key) => key.id)).toEqual([1, 3])
    expect(getApiKeys).toHaveBeenLastCalledWith(
      { p: 2, size: 2, status: '1' },
      undefined
    )
  })

  it('excludes nontext defaults from coding-agent configuration', () => {
    for (const model of [
      'codex-auto-review',
      'openai/CODEX-AUTO-REVIEW',
      'gpt-image-1',
      'gpt-4o-mini-tts',
      'text-embedding-3-small',
      'gemini-2.5-flash-image',
      'veo-3',
      'whisper-1',
    ]) {
      expect(isGuideTextModel(model)).toBe(false)
    }
    for (const model of [
      'claude-sonnet-4-6',
      'gpt-5.4',
      'gemini-2.5-flash',
      'codex-auto-review-preview',
    ]) {
      expect(isGuideTextModel(model)).toBe(true)
    }
  })
})
