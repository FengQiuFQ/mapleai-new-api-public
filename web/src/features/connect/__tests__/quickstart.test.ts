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
import { describe, expect, it } from 'vitest'

import type { ConnectContext } from '../lib/agents'
import { buildQuickstartSnippet } from '../lib/quickstart'

const ctx: ConnectContext = {
  origin: 'https://gateway.example',
  apiKey: 'sk-test-123',
  model: 'model-a',
  siteName: 'Maple',
}

describe('buildQuickstartSnippet', () => {
  it.each([
    [
      'openai',
      'https://gateway.example/v1/chat/completions',
      'Authorization: Bearer sk-test-123',
    ],
    [
      'anthropic',
      'https://gateway.example/v1/messages',
      'x-api-key: sk-test-123',
    ],
    [
      'gemini',
      'https://gateway.example/v1beta/models/model-a:generateContent',
      'x-goog-api-key: sk-test-123',
    ],
  ] as const)(
    'calls the native %s endpoint with its own auth header in cURL',
    (protocol, endpoint, authHeader) => {
      const code = buildQuickstartSnippet(protocol, 'curl', ctx)
      expect(code).toContain(endpoint)
      expect(code).toContain(authHeader)
    }
  )

  it.each([
    ['openai', 'python', 'base_url="https://gateway.example/v1"'],
    ['openai', 'node', "baseURL: 'https://gateway.example/v1'"],
    ['anthropic', 'python', 'base_url="https://gateway.example"'],
    ['anthropic', 'node', "baseURL: 'https://gateway.example'"],
    ['gemini', 'python', 'base_url="https://gateway.example"'],
    ['gemini', 'node', "baseUrl: 'https://gateway.example'"],
  ] as const)(
    'gives the %s %s SDK the base URL form it expects',
    (protocol, language, baseUrl) => {
      const code = buildQuickstartSnippet(protocol, language, ctx)
      expect(code).toContain(baseUrl)
      expect(code).toContain('sk-test-123')
      expect(code).toContain('model-a')
    }
  )
})

it.each(['openai', 'anthropic'] as const)(
  'deduplicates /v1 in %s templates',
  (protocol) => {
    for (const language of ['curl', 'python', 'node'] as const) {
      expect(
        buildQuickstartSnippet(protocol, language, {
          ...ctx,
          origin: 'https://gateway.example/v1/',
        })
      ).not.toContain('/v1/v1')
    }
  }
)
