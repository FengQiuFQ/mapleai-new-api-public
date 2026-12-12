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
import { requireServerSuccess } from '@/lib/server-error-message'

import { getApiKeyModels, getApiKeys } from '../api'
import type { ApiKey } from '../types'

/** The guide must include keys past the first management page. */
export async function getGuideApiKeys(signal?: AbortSignal): Promise<ApiKey[]> {
  const first = requireServerSuccess(
    await getApiKeys({ p: 1, size: 100, status: '1' }, signal)
  ).data
  const keys = [...(first?.items ?? [])]
  const pageSize = first?.page_size || 100
  const pages = Math.ceil((first?.total ?? keys.length) / pageSize)
  for (let page = 2; page <= pages; page += 1) {
    const result = requireServerSuccess(
      await getApiKeys({ p: page, size: pageSize, status: '1' }, signal)
    ).data
    keys.push(...(result?.items ?? []))
  }
  return [...new Map(keys.map((key) => [key.id, key])).values()]
}

/** Text setup must not preselect a task, image, embedding or audio-only model. */
export function isGuideTextModel(model: string): boolean {
  return !/(?:embedding|rerank|whisper|tts|dall-e|(^|[-_/.])(?:image|audio|speech|transcribe|sora|veo|flux|sdxl|stable-diffusion|midjourney)(?:[-_/.]|$))/i.test(
    model
  )
}

function isModelId(value: unknown): value is string {
  return (
    typeof value === 'string' &&
    /^@?[\p{L}\p{N}][\p{L}\p{N}\p{M}._:/+@-]*$/u.test(value) &&
    new TextEncoder().encode(value).length <= 255
  )
}

export async function previewKeyModels(
  id: number,
  signal?: AbortSignal
): Promise<string[]> {
  const { data } = requireServerSuccess(await getApiKeyModels(id, signal))
  if (!Array.isArray(data)) throw new Error('Invalid model preview response')
  return [...new Set(data.filter(isModelId))]
}

/** Read-only model discovery using the selected API key's actual permissions. */
export async function discoverKeyModels(
  origin: string,
  key: string,
  signal?: AbortSignal
): Promise<string[]> {
  const url = new URL('/v1/models', origin)
  const response = await fetch(url, {
    headers: { Authorization: `Bearer ${key}` },
    signal,
    credentials: 'omit',
    redirect: 'error',
  })
  if (!response.ok) {
    throw new Error(`Model discovery returned HTTP ${response.status}`)
  }
  const body: unknown = await response.json()
  if (
    !body ||
    typeof body !== 'object' ||
    !('data' in body) ||
    !Array.isArray(body.data)
  ) {
    throw new Error('Invalid model discovery response')
  }
  return [
    ...new Set(
      body.data.flatMap((row: unknown) => {
        if (
          !row ||
          typeof row !== 'object' ||
          !('id' in row) ||
          typeof row.id !== 'string'
        ) {
          return []
        }
        return isModelId(row.id) ? [row.id] : []
      })
    ),
  ]
}
