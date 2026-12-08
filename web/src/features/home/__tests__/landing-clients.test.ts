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

import {
  CONNECT_AGENTS,
  type ConnectContext,
} from '@/features/connect/lib/agents'

import { LANDING_CLIENTS, type LandingClient } from '../lib/landing-clients'

const ctx: ConnectContext = {
  origin: 'https://gateway.example',
  apiKey: 'sk-landing-test',
  model: 'model-a',
  siteName: 'Maple',
}

function requireClient(id: string): LandingClient {
  const client = LANDING_CLIENTS.find((item) => item.id === id)
  if (!client) throw new Error(`missing client ${id}`)
  return client
}

describe('landing clients', () => {
  it('lists coding agents before SDKs, each id once', () => {
    const ids = LANDING_CLIENTS.map((client) => client.id)
    const kinds = LANDING_CLIENTS.map((client) => client.kind)

    expect(new Set(ids).size).toBe(ids.length)
    expect(kinds.indexOf('sdk')).toBeGreaterThan(kinds.lastIndexOf('agent'))
  })

  it('replaces the generic OpenAI entry of the connect hub with one SDK per protocol', () => {
    expect(LANDING_CLIENTS.some((c) => c.id === 'openai-compatible')).toBe(
      false
    )
    expect(
      LANDING_CLIENTS.filter((client) => client.kind === 'sdk').map(
        (client) => client.protocol
      )
    ).toEqual(['openai', 'anthropic', 'gemini'])
  })

  it('shows an agent the same configuration the connect hub writes', () => {
    const agent = CONNECT_AGENTS.find((item) => item.id === 'claude-code')
    const client = requireClient('claude-code')

    expect(client.snippets(ctx).map((snippet) => snippet.code)).toEqual(
      agent?.configure(ctx).map((snippet) => snippet.code)
    )
    expect(client.guideId).toBe('claude-code')
  })

  it('sends OpenAI SDK users to the /v1 address and Anthropic SDK users to the bare origin', () => {
    const openai = requireClient('sdk-openai').snippets(ctx)
    const anthropic = requireClient('sdk-anthropic').snippets(ctx)
    const anthropicPython = anthropic.find((s) => s.id === 'python')

    for (const snippet of openai) {
      expect(snippet.code).toContain('https://gateway.example/v1')
      expect(snippet.code).toContain('sk-landing-test')
    }
    expect(anthropicPython?.code).toContain(
      'base_url="https://gateway.example",'
    )
  })

  it('links only the OpenAI SDK to a connect hub guide', () => {
    expect(requireClient('sdk-openai').guideId).toBe('openai-compatible')
    expect(requireClient('sdk-anthropic').guideId).toBeUndefined()
    expect(requireClient('sdk-gemini').guideId).toBeUndefined()
  })
})
