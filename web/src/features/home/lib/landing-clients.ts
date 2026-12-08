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
import {
  CONNECT_AGENTS,
  type ConnectContext,
  type ConnectProtocol,
} from '@/features/connect/lib/agents'
import {
  buildQuickstartSnippet,
  QUICKSTART_LANGUAGES,
  QUICKSTART_PROTOCOLS,
} from '@/features/connect/lib/quickstart'

export type LandingSnippet = {
  id: string
  /** A file path or language name shown verbatim, or an i18n key. */
  label: string
  /** True when `label` is an i18n key rather than a literal. */
  translateLabel?: boolean
  code: string
}

export type LandingClient = {
  id: string
  name: string
  /** `@lobehub/icons` id understood by `getLobeIcon`. */
  icon: string
  kind: 'agent' | 'sdk'
  protocol: ConnectProtocol
  /** True when the console can import this client's provider in one click. */
  oneClick: boolean
  /** Connect hub guide written for this client; absent when it has none. */
  guideId?: string
  /** Lower-case substrings of the model ids this client works best with. */
  modelFamilies: readonly string[]
  snippets: (ctx: ConnectContext) => LandingSnippet[]
}

/** Other popular clients that speak the same OpenAI-compatible protocol. */
export const COMPATIBLE_CLIENTS: readonly { name: string; icon: string }[] = [
  { name: 'Cline', icon: 'Cline' },
  { name: 'Cursor', icon: 'Cursor' },
  { name: 'Roo Code', icon: 'RooCode' },
  { name: 'Kilo Code', icon: 'KiloCode' },
  { name: 'OpenClaw', icon: 'OpenClaw.Color' },
  { name: 'Goose', icon: 'Goose' },
  { name: 'LobeHub', icon: 'LobeHub.Color' },
  { name: 'Dify', icon: 'Dify.Color' },
]

/** The connect hub's generic OpenAI entry; the landing page lists SDKs instead. */
const GENERIC_AGENT_ID = 'openai-compatible'

const SDK_ICONS: Record<ConnectProtocol, string> = {
  openai: 'OpenAI',
  anthropic: 'Claude',
  gemini: 'Gemini',
}

/**
 * The clients the landing page can show a configuration for: every coding
 * agent of the connect hub, then one SDK per protocol. Both groups reuse the
 * hub's own snippet builders, so the landing page never drifts from it.
 */
export const LANDING_CLIENTS: readonly LandingClient[] = [
  ...CONNECT_AGENTS.filter((agent) => agent.id !== GENERIC_AGENT_ID).map(
    (agent): LandingClient => ({
      id: agent.id,
      name: agent.name,
      icon: agent.icon,
      kind: 'agent',
      protocol: agent.protocol,
      oneClick: Boolean(agent.ccSwitchApp || agent.cherryImport),
      guideId: agent.id,
      modelFamilies: agent.modelFamilies,
      snippets: (ctx) =>
        agent.configure(ctx).map((snippet) => ({
          id: snippet.id,
          label: snippet.label,
          translateLabel: snippet.translateLabel,
          code: snippet.code,
        })),
    })
  ),
  ...QUICKSTART_PROTOCOLS.map((protocol): LandingClient => ({
    id: `sdk-${protocol.id}`,
    name: `${protocol.label} SDK`,
    icon: SDK_ICONS[protocol.id],
    kind: 'sdk',
    protocol: protocol.id,
    oneClick: false,
    guideId: protocol.id === 'openai' ? GENERIC_AGENT_ID : undefined,
    modelFamilies: [protocol.modelFamily],
    snippets: (ctx) =>
      QUICKSTART_LANGUAGES.map((language) => ({
        id: language.id,
        label: language.label,
        code: buildQuickstartSnippet(protocol.id, language.id, ctx),
      })),
  })),
]
