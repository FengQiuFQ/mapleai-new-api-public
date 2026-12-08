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
// Provider grouping follows the platform-based selection in Wei-Shaw/sub2api.
// Display names never determine routing or provider identity.
export const KEY_PROVIDERS = [
  'anthropic',
  'openai',
  'domestic',
  'other',
] as const
export type KeyProvider = (typeof KEY_PROVIDERS)[number]
export const KEY_PROVIDER_LABELS: Record<KeyProvider, string> = {
  anthropic: 'Anthropic',
  openai: 'OpenAI',
  domestic: 'Domestic models',
  other: 'Other',
}
export const KEY_PROVIDER_ICONS: Record<KeyProvider, string[]> = {
  anthropic: ['Claude'],
  openai: ['OpenAI'],
  domestic: ['DeepSeek', 'Kimi'],
  other: ['Gemini', 'Grok'],
}
export const GROUP_PLATFORMS = [
  'anthropic',
  'openai',
  'gemini',
  'deepseek',
  'zhipu',
  'kimi',
  'qwen',
  'minimax',
  'grok',
  'other',
] as const
export type GroupPlatform = (typeof GROUP_PLATFORMS)[number]
export const GROUP_PLATFORM_INFO: Record<
  GroupPlatform,
  { label: string; icon: string }
> = {
  anthropic: { label: 'Claude · Anthropic', icon: 'Claude' },
  openai: { label: 'GPT · OpenAI', icon: 'OpenAI' },
  gemini: { label: 'Gemini', icon: 'Gemini' },
  deepseek: { label: 'DeepSeek', icon: 'DeepSeek' },
  zhipu: { label: 'GLM', icon: 'Zhipu' },
  kimi: { label: 'Kimi', icon: 'Kimi' },
  qwen: { label: 'Qwen', icon: 'Qwen' },
  minimax: { label: 'MiniMax', icon: 'Minimax' },
  grok: { label: 'Grok', icon: 'Grok' },
  other: { label: 'Other', icon: 'ModelScope' },
}
export function getGroupPlatform(platform?: string): GroupPlatform {
  return GROUP_PLATFORMS.find((value) => value === platform) ?? 'other'
}
export function getKeyProvider(platform?: string): KeyProvider {
  switch (platform) {
    case 'anthropic':
      return 'anthropic'
    case 'openai':
      return 'openai'
    case 'deepseek':
    case 'kimi':
    case 'zhipu':
    case 'qwen':
    case 'minimax':
      return 'domestic'
    default:
      return 'other'
  }
}
