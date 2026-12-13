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
  buildCcSwitchImportUrl,
  CONNECT_AGENTS,
  findConnectAgent,
  pickDefaultModel,
  toProviderId,
  type ConnectAgent,
  type ConnectContext,
} from '../lib/agents'

const ctx: ConnectContext = {
  origin: 'https://gateway.example',
  apiKey: 'sk-test-123',
  model: 'model-a',
  siteName: 'Maple "AI"',
}

function requireAgent(id: string): ConnectAgent {
  const agent = findConnectAgent(id)
  if (!agent) throw new Error(`missing agent ${id}`)
  return agent
}

function snippet(agentId: string, snippetId: string): string {
  const found = requireAgent(agentId)
    .configure(ctx)
    .find((item) => item.id === snippetId)
  if (!found) throw new Error(`missing snippet ${agentId}/${snippetId}`)
  return found.code
}

describe('connect agent registry', () => {
  it('gives every agent a unique id and at least one configuration snippet', () => {
    const ids = CONNECT_AGENTS.map((agent) => agent.id)
    expect(new Set(ids).size).toBe(ids.length)
    for (const agent of CONNECT_AGENTS) {
      expect(agent.configure(ctx).length).toBeGreaterThan(0)
    }
  })

  it('points Claude Code at the bare origin with the key as auth token', () => {
    expect(JSON.parse(snippet('claude-code', 'settings'))).toEqual({
      env: {
        ANTHROPIC_BASE_URL: 'https://gateway.example',
        ANTHROPIC_AUTH_TOKEN: 'sk-test-123',
        ANTHROPIC_MODEL: 'model-a',
      },
    })
  })

  it('points Codex at the /v1 Responses endpoint and escapes the site name', () => {
    const toml = snippet('codex', 'config')
    expect(toml).toContain('model_provider = "maple-ai"')
    expect(toml).toContain('[model_providers.maple-ai]')
    expect(toml).toContain('name = "Maple \\"AI\\""')
    expect(toml).toContain('base_url = "https://gateway.example/v1"')
    expect(toml).toContain('wire_api = "responses"')
    expect(JSON.parse(snippet('codex', 'auth'))).toEqual({
      OPENAI_API_KEY: 'sk-test-123',
    })
  })

  it('points Gemini CLI at the bare origin', () => {
    expect(snippet('gemini-cli', 'env').split('\n')).toEqual([
      'GOOGLE_GEMINI_BASE_URL=https://gateway.example',
      'GEMINI_API_KEY=sk-test-123',
      'GEMINI_MODEL=model-a',
    ])
  })

  it('declares the chosen model for OpenAI-compatible custom providers', () => {
    const opencode = JSON.parse(snippet('opencode', 'config'))
    expect(opencode.provider['maple-ai'].options).toEqual({
      baseURL: 'https://gateway.example/v1',
      apiKey: 'sk-test-123',
    })
    expect(opencode.provider['maple-ai'].models).toEqual({
      'model-a': { name: 'model-a' },
    })

    const pi = JSON.parse(snippet('pi', 'models'))
    expect(pi.providers['maple-ai']).toEqual({
      baseUrl: 'https://gateway.example/v1',
      apiKey: 'sk-test-123',
      api: 'openai-completions',
      models: [{ id: 'model-a', name: 'model-a' }],
    })
  })
})

describe('toProviderId', () => {
  it.each([
    ['MapleAI', 'mapleai'],
    ['  My  Site! ', 'my-site'],
    ['枫叶', 'gateway'],
    ['', 'gateway'],
  ])('turns %j into %j', (name, expected) => {
    expect(toProviderId(name)).toBe(expected)
  })
})

describe('pickDefaultModel', () => {
  const claudeCode = requireAgent('claude-code')

  it('imports the highest available GPT version instead of the review-only model', () => {
    const codex = requireAgent('codex')
    const available = [
      'codex-auto-review',
      'gpt-6.1-sol',
      'gpt-6.2-sol',
      'gpt-6.3-astra',
    ]
    const chosen = pickDefaultModel(codex, available)
    expect(chosen).toBe('gpt-6.3-astra')
    expect(
      new URL(
        buildCcSwitchImportUrl('codex', { ...ctx, model: chosen })
      ).searchParams.get('model')
    ).toBe('gpt-6.3-astra')
    expect(pickDefaultModel(codex, available.slice(0, -1))).toBe('gpt-6.2-sol')
  })

  it('compares numeric versions and preserves the order of equal-version models', () => {
    expect(
      pickDefaultModel(requireAgent('codex'), [
        'gpt-6.3-astra',
        'openai/gpt-6.10-sol',
        'gpt-6.10-astra',
      ])
    ).toBe('openai/gpt-6.10-sol')
  })

  it('keeps other agent families and returns no choice for a review-only catalogue', () => {
    expect(
      pickDefaultModel(claudeCode, ['gpt-6.3-astra', 'claude-sonnet-4-6'])
    ).toBe('claude-sonnet-4-6')
    expect(
      pickDefaultModel(requireAgent('codex'), ['openai/codex-auto-review'])
    ).toBe('')
  })

  it('prefers a model from the agent family when one is available', () => {
    expect(
      pickDefaultModel(claudeCode, ['gpt-x', 'Claude-Sonnet-X', 'gemini-x'])
    ).toBe('Claude-Sonnet-X')
  })

  it('falls back to the first available model when the family is absent', () => {
    expect(pickDefaultModel(claudeCode, ['gpt-x', 'gemini-x'])).toBe('gpt-x')
  })

  it('returns an empty string when no model is available', () => {
    expect(pickDefaultModel(claudeCode, [])).toBe('')
  })
})

describe('buildCcSwitchImportUrl', () => {
  it('uses the /v1 endpoint for Codex and keeps the key intact', () => {
    const url = new URL(buildCcSwitchImportUrl('codex', ctx))
    expect(url.protocol).toBe('ccswitch:')
    expect(Object.fromEntries(url.searchParams)).toEqual({
      resource: 'provider',
      app: 'codex',
      name: 'Maple "AI"',
      endpoint: 'https://gateway.example/v1',
      apiKey: 'sk-test-123',
      model: 'model-a',
      homepage: 'https://gateway.example',
      enabled: 'true',
    })
  })

  it('uses the bare origin for Claude and omits an empty model', () => {
    const url = new URL(buildCcSwitchImportUrl('claude', { ...ctx, model: '' }))
    expect(url.searchParams.get('endpoint')).toBe('https://gateway.example')
    expect(url.searchParams.has('model')).toBe(false)
  })
})

it('escapes shell and TOML values and keeps one OpenAI version segment', () => {
  const hostile = {
    ...ctx,
    origin: 'https://gateway.example/v1/',
    apiKey: 'sk-$(`fixture`)"\\secret',
    model: 'model-"\nnext',
    siteName: 'Maple\n"name',
  }
  const agent = requireAgent('claude-code')
  const shell = agent
    .configure(hostile)
    .find((item) => item.id === 'shell')?.code
  expect(shell).toContain('\\$')
  expect(shell).toContain('\\`')
  const powershell = agent
    .configure(hostile)
    .find((item) => item.id === 'powershell')?.code
  expect(powershell).toContain('`$')
  const codex = requireAgent('codex')
    .configure(hostile)
    .find((item) => item.id === 'config')?.code
  expect(codex).toContain('https://gateway.example/v1')
  expect(codex).not.toContain('/v1/v1')
  expect(codex).toContain('Maple\\n\\"name')
})
