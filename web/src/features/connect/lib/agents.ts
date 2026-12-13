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
/**
 * Registry of the coding agents and clients the Connect hub can set up.
 *
 * Everything here is a pure function of {@link ConnectContext}, so the landing
 * page (placeholders) and the console (the visitor's real key) render the same
 * snippets. Text shown to the visitor is stored as i18n keys and translated by
 * the component that renders it.
 */

import { pickDefaultTextModel } from '@/lib/default-model'

import {
  bashString,
  bashSingleString,
  powershellString,
  literalString as tomlString,
  openAIBaseUrl,
} from './snippet-values'

export type ConnectProtocol = 'anthropic' | 'openai' | 'gemini'

export const PROTOCOL_LABELS: Record<ConnectProtocol, string> = {
  anthropic: 'Anthropic Messages',
  openai: 'OpenAI',
  gemini: 'Gemini',
}

export type ConnectContext = {
  /** Site origin without a trailing slash, e.g. `https://example.com`. */
  origin: string
  apiKey: string
  model: string
  /** Display name of this site, written into provider entries. */
  siteName: string
}

export type ConnectSnippet = {
  id: string
  /** A file path or command name shown verbatim, or an i18n key. */
  label: string
  /** True when `label` is an i18n key rather than a literal. */
  translateLabel?: boolean
  language: 'bash' | 'powershell' | 'json' | 'toml' | 'ini'
  code: string
}

export type CcSwitchApp = 'claude' | 'codex' | 'gemini'

export type ConnectAgent = {
  id: string
  name: string
  /** `@lobehub/icons` id understood by `getLobeIcon`. */
  icon: string
  /** i18n key: one-line description. */
  descriptionKey: string
  docsUrl: string
  protocol: ConnectProtocol
  /** Lower-case substrings of model ids this agent works best with. */
  modelFamilies: readonly string[]
  /** Present when CC Switch can import this agent's provider in one click. */
  ccSwitchApp?: CcSwitchApp
  /** True when Cherry Studio's own deep link can import the provider. */
  cherryImport?: boolean
  install: readonly ConnectSnippet[]
  configure: (ctx: ConnectContext) => ConnectSnippet[]
  /** Command that starts the agent once configured. */
  launchCommand?: string
  /** i18n keys of short notes shown under the configuration. */
  noteKeys: readonly string[]
}

export const API_KEY_PLACEHOLDER = 'sk-YOUR_API_KEY'
export const MODEL_PLACEHOLDER = 'YOUR_MODEL_ID'

/** Provider id written into config files: lower-case, dash-separated ASCII. */
export function toProviderId(siteName: string): string {
  const slug = siteName
    .toLowerCase()
    .replaceAll(/[^a-z0-9]+/g, '-')
    .replaceAll(/^-+|-+$/g, '')
  return slug || 'gateway'
}

function json(value: unknown): string {
  return JSON.stringify(value, null, 2)
}

export const CONNECT_AGENTS: readonly ConnectAgent[] = [
  {
    id: 'claude-code',
    name: 'Claude Code',
    icon: 'ClaudeCode.Color',
    descriptionKey:
      "Anthropic's terminal coding agent, connected over the Anthropic Messages API.",
    docsUrl: 'https://code.claude.com/docs',
    protocol: 'anthropic',
    modelFamilies: ['claude'],
    ccSwitchApp: 'claude',
    install: [
      {
        id: 'unix',
        label: 'macOS / Linux',
        language: 'bash',
        code: 'curl -fsSL https://claude.ai/install.sh | bash',
      },
      {
        id: 'windows',
        label: 'Windows',
        language: 'powershell',
        code: 'irm https://claude.ai/install.ps1 | iex',
      },
      {
        id: 'npm',
        label: 'npm',
        language: 'bash',
        code: 'npm install -g @anthropic-ai/claude-code',
      },
    ],
    configure: (ctx) => [
      {
        id: 'settings',
        label: '~/.claude/settings.json',
        language: 'json',
        code: json({
          env: {
            ANTHROPIC_BASE_URL: ctx.origin,
            ANTHROPIC_AUTH_TOKEN: ctx.apiKey,
            ANTHROPIC_MODEL: ctx.model,
          },
        }),
      },
      {
        id: 'shell',
        label: 'Shell profile',
        translateLabel: true,
        language: 'bash',
        code: [
          `export ANTHROPIC_BASE_URL=${bashString(ctx.origin)}`,
          `export ANTHROPIC_AUTH_TOKEN=${bashString(ctx.apiKey)}`,
          `export ANTHROPIC_MODEL=${bashString(ctx.model)}`,
        ].join('\n'),
      },
      {
        id: 'powershell',
        label: 'PowerShell',
        language: 'powershell',
        code: [
          `$env:ANTHROPIC_BASE_URL=${powershellString(ctx.origin)}`,
          `$env:ANTHROPIC_AUTH_TOKEN=${powershellString(ctx.apiKey)}`,
          `$env:ANTHROPIC_MODEL=${powershellString(ctx.model)}`,
        ].join('\n'),
      },
    ],
    launchCommand: 'claude',
    noteKeys: [
      'Use the site address without /v1 — the agent appends its own API path.',
      'Run /model inside the agent to switch between the models your key can use.',
    ],
  },
  {
    id: 'codex',
    name: 'Codex',
    icon: 'Codex.Color',
    descriptionKey:
      "OpenAI's open-source coding agent, connected over the OpenAI Responses API.",
    docsUrl: 'https://developers.openai.com/codex/',
    protocol: 'openai',
    modelFamilies: ['codex', 'gpt', 'o3', 'o4'],
    ccSwitchApp: 'codex',
    install: [
      {
        id: 'npm',
        label: 'npm',
        language: 'bash',
        code: 'npm install -g @openai/codex',
      },
      {
        id: 'homebrew',
        label: 'Homebrew',
        language: 'bash',
        code: 'brew install --cask codex',
      },
    ],
    configure: (ctx) => {
      const providerId = toProviderId(ctx.siteName)
      return [
        {
          id: 'config',
          label: '~/.codex/config.toml',
          language: 'toml',
          code: [
            `model_provider = ${tomlString(providerId)}`,
            `model = ${tomlString(ctx.model)}`,
            '',
            `[model_providers.${providerId}]`,
            `name = ${tomlString(ctx.siteName)}`,
            `base_url = ${tomlString(openAIBaseUrl(ctx.origin))}`,
            'wire_api = "responses"',
            'requires_openai_auth = true',
          ].join('\n'),
        },
        {
          id: 'auth',
          label: '~/.codex/auth.json',
          language: 'json',
          code: json({ OPENAI_API_KEY: ctx.apiKey }),
        },
      ]
    },
    launchCommand: 'codex',
    noteKeys: [
      'On Windows these files live in %USERPROFILE%\\.codex\\.',
      'Run /model inside the agent to switch between the models your key can use.',
    ],
  },
  {
    id: 'gemini-cli',
    name: 'Gemini CLI',
    icon: 'GeminiCLI.Color',
    descriptionKey:
      "Google's terminal agent, connected over the Gemini native API.",
    docsUrl: 'https://github.com/google-gemini/gemini-cli',
    protocol: 'gemini',
    modelFamilies: ['gemini'],
    ccSwitchApp: 'gemini',
    install: [
      {
        id: 'npm',
        label: 'npm',
        language: 'bash',
        code: 'npm install -g @google/gemini-cli',
      },
      {
        id: 'homebrew',
        label: 'Homebrew',
        language: 'bash',
        code: 'brew install gemini-cli',
      },
    ],
    configure: (ctx) => [
      {
        id: 'env',
        label: '~/.gemini/.env',
        language: 'ini',
        code: [
          `GOOGLE_GEMINI_BASE_URL=${ctx.origin}`,
          `GEMINI_API_KEY=${ctx.apiKey}`,
          `GEMINI_MODEL=${ctx.model}`,
        ].join('\n'),
      },
      {
        id: 'settings',
        label: '~/.gemini/settings.json',
        language: 'json',
        code: json({
          security: { auth: { selectedType: 'gemini-api-key' } },
          model: { name: ctx.model },
        }),
      },
      {
        id: 'shell',
        label: 'Shell profile',
        translateLabel: true,
        language: 'bash',
        code: [
          'unset GOOGLE_API_KEY GOOGLE_GENAI_USE_VERTEXAI',
          `export GOOGLE_GEMINI_BASE_URL=${bashString(ctx.origin)}`,
          `export GEMINI_API_KEY=${bashString(ctx.apiKey)}`,
          `export GEMINI_MODEL=${bashString(ctx.model)}`,
        ].join('\n'),
      },
    ],
    launchCommand: 'gemini',
    noteKeys: [
      'Use the site address without /v1 — the agent appends its own API path.',
    ],
  },
  {
    id: 'opencode',
    name: 'OpenCode',
    icon: 'OpenCode',
    descriptionKey:
      'Open-source terminal agent that works with any OpenAI-compatible provider.',
    docsUrl: 'https://opencode.ai/docs',
    protocol: 'openai',
    modelFamilies: [],
    install: [
      {
        id: 'unix',
        label: 'macOS / Linux',
        language: 'bash',
        code: 'curl -fsSL https://opencode.ai/install | bash',
      },
      {
        id: 'npm',
        label: 'npm',
        language: 'bash',
        code: 'npm install -g opencode-ai',
      },
    ],
    configure: (ctx) => [
      {
        id: 'config',
        label: '~/.config/opencode/opencode.json',
        language: 'json',
        code: json({
          $schema: 'https://opencode.ai/config.json',
          provider: {
            [toProviderId(ctx.siteName)]: {
              npm: '@ai-sdk/openai-compatible',
              name: ctx.siteName,
              options: {
                baseURL: openAIBaseUrl(ctx.origin),
                apiKey: ctx.apiKey,
              },
              models: { [ctx.model]: { name: ctx.model } },
            },
          },
        }),
      },
    ],
    launchCommand: 'opencode',
    noteKeys: [
      'Custom providers must list at least one model; add more entries under "models" as needed.',
      'Run /models inside the agent to pick the provider and model.',
    ],
  },
  {
    id: 'pi',
    name: 'pi',
    icon: 'Pi',
    descriptionKey:
      'Minimal, extensible terminal coding agent with custom model providers.',
    docsUrl: 'https://github.com/badlogic/pi-mono',
    protocol: 'openai',
    modelFamilies: [],
    install: [
      {
        id: 'npm',
        label: 'npm',
        language: 'bash',
        code: 'npm install -g @mariozechner/pi-coding-agent',
      },
    ],
    configure: (ctx) => [
      {
        id: 'models',
        label: '~/.pi/agent/models.json',
        language: 'json',
        code: json({
          providers: {
            [toProviderId(ctx.siteName)]: {
              baseUrl: openAIBaseUrl(ctx.origin),
              apiKey: ctx.apiKey,
              api: 'openai-completions',
              models: [{ id: ctx.model, name: ctx.model }],
            },
          },
        }),
      },
    ],
    launchCommand: 'pi',
    noteKeys: [
      'Custom providers must list at least one model; add more entries under "models" as needed.',
    ],
  },
  {
    id: 'cherry-studio',
    name: 'Cherry Studio',
    icon: 'CherryStudio.Color',
    descriptionKey:
      'Desktop chat client for every model, imported with a single click.',
    docsUrl: 'https://docs.cherry-ai.com',
    protocol: 'openai',
    modelFamilies: [],
    cherryImport: true,
    install: [],
    configure: (ctx) => [
      {
        id: 'manual',
        label: 'Provider settings',
        translateLabel: true,
        language: 'ini',
        code: [
          `API Host = ${ctx.origin}`,
          `API Key  = ${ctx.apiKey}`,
          `Model    = ${ctx.model}`,
        ].join('\n'),
      },
    ],
    noteKeys: [
      'In Settings → Model Provider, add a provider of type OpenAI and paste these values.',
    ],
  },
  {
    id: 'openai-compatible',
    name: 'OpenAI SDK',
    icon: 'OpenAI',
    descriptionKey:
      'Any SDK, IDE plugin or app that accepts an OpenAI-compatible base URL and key.',
    docsUrl: 'https://platform.openai.com/docs/api-reference',
    protocol: 'openai',
    modelFamilies: [],
    install: [],
    configure: (ctx) => [
      {
        id: 'curl',
        label: 'cURL',
        language: 'bash',
        code: [
          `curl ${bashString(`${openAIBaseUrl(ctx.origin)}/chat/completions`)} \\`,
          `  -H ${bashString(`Authorization: Bearer ${ctx.apiKey}`)} \\`,
          '  -H "Content-Type: application/json" \\',
          `  -d ${bashSingleString(
            JSON.stringify({
              model: ctx.model,
              messages: [{ role: 'user', content: 'Hello' }],
            })
          )}`,
        ].join('\n'),
      },
      {
        id: 'env',
        label: 'Environment variables',
        translateLabel: true,
        language: 'bash',
        code: [
          `export OPENAI_BASE_URL=${bashString(openAIBaseUrl(ctx.origin))}`,
          `export OPENAI_API_KEY=${bashString(ctx.apiKey)}`,
        ].join('\n'),
      },
    ],
    noteKeys: [
      'Most tools ask for a "Base URL" and an "API key": use the /v1 address above.',
    ],
  },
]

export function findConnectAgent(id: string): ConnectAgent | undefined {
  return CONNECT_AGENTS.find((agent) => agent.id === id)
}

/**
 * Prefer the agent's native families, then select the highest available GPT version.
 */
export function pickDefaultModel(
  agent: Pick<ConnectAgent, 'modelFamilies'>,
  available: readonly string[]
): string {
  const nativeModels = available.filter((model) =>
    agent.modelFamilies.some((family) => model.toLowerCase().includes(family))
  )
  return pickDefaultTextModel(nativeModels) || pickDefaultTextModel(available)
}

/**
 * Deep link that makes CC Switch import this site as a provider.
 * CC Switch expects the `/v1` endpoint for Codex and the bare origin otherwise.
 */
export function buildCcSwitchImportUrl(
  app: CcSwitchApp,
  ctx: ConnectContext
): string {
  const params = new URLSearchParams()
  params.set('resource', 'provider')
  params.set('app', app)
  params.set('name', ctx.siteName)
  params.set(
    'endpoint',
    app === 'codex' ? openAIBaseUrl(ctx.origin) : ctx.origin
  )
  params.set('apiKey', ctx.apiKey)
  if (ctx.model) params.set('model', ctx.model)
  params.set('homepage', ctx.origin)
  params.set('enabled', 'true')
  return `ccswitch://v1/import?${params.toString()}`
}
