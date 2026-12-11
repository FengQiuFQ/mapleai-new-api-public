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
import { z } from 'zod'

import type { SelfOperatedChannel, SelfOperatedChannelInput } from '../api'

export const SELF_OPERATED_CONNECTORS = [
  { type: 1, name: 'OpenAI', icon: 'OpenAI' },
  { type: 14, name: 'Anthropic', icon: 'Claude' },
  { type: 24, name: 'Gemini', icon: 'Gemini' },
  { type: 60, name: 'Compatible gateway', icon: 'OpenAI' },
  { type: 43, name: 'DeepSeek', icon: 'DeepSeek' },
  { type: 25, name: 'Moonshot', icon: 'Kimi' },
  { type: 17, name: 'Ali', icon: 'Qwen' },
  { type: 20, name: 'OpenRouter', icon: 'OpenRouter' },
  { type: 26, name: 'Zhipu', icon: 'Zhipu' },
  { type: 45, name: 'VolcEngine', icon: 'Doubao' },
  { type: 48, name: 'Grok', icon: 'Grok' },
  { type: 35, name: 'MiniMax', icon: 'MiniMax' },
] as const

const baseSchema = z.object({
  name: z.string().max(80),
  public_name: z.string().max(80),
  type: z.number(),
  base_url: z.string(),
  key: z.string(),
  models: z.string(),
  model_mapping: z.string(),
  test_model: z.string(),
  status: z.number().optional(),
  weight: z.number(),
  priority: z.number(),
  funding_mode: z.enum(['balance_only', 'bonus_only']),
})
export type ChannelForm = z.infer<typeof baseSchema>

export function channelFormSchema(row?: SelfOperatedChannel) {
  return baseSchema.superRefine((form, context) => {
    const error = channelFormError(form, row)
    if (!error) return
    let field: keyof ChannelForm = 'models'
    if (error.includes('HTTPS')) field = 'base_url'
    if (error.includes('API key')) field = 'key'
    if (error.includes('mapping')) field = 'model_mapping'
    if (error.includes('integer')) field = 'weight'
    context.addIssue({ code: 'custom', message: error, path: [field] })
  })
}

export function channelForm(
  row?: SelfOperatedChannel,
  publicName = ''
): ChannelForm {
  return {
    name: row?.name ?? '',
    public_name: publicName,
    type: row?.type ?? 1,
    base_url: row?.base_url ?? '',
    key: '',
    models: row?.models ?? '',
    model_mapping: row?.model_mapping ?? '',
    test_model: row?.test_model ?? '',
    status: row?.status ?? 2,
    weight: row?.weight ?? 1,
    priority: row?.priority ?? 0,
    funding_mode: row?.funding_mode ?? 'balance_only',
  }
}

export function splitChannelModels(value: string): string[] {
  return [
    ...new Set(
      value
        .split(/[\n,]/)
        .map((item) => item.trim())
        .filter(Boolean)
    ),
  ]
}

export function channelDestinationChanged(
  form: ChannelForm,
  row?: SelfOperatedChannel
): boolean {
  if (!row) return true
  const normalize = (value: string) => {
    try {
      return new URL(value.trim()).href.replace(/\/$/, '')
    } catch {
      return value.trim()
    }
  }
  return (
    row.type !== form.type ||
    normalize(row.base_url) !== normalize(form.base_url)
  )
}

export function channelFormError(
  form: ChannelForm,
  row?: SelfOperatedChannel
): string | null {
  if (
    !form.name.trim() ||
    (!row && !form.public_name.trim()) ||
    !splitChannelModels(form.models).length
  ) {
    return 'Enter a channel name, public group name and at least one model'
  }
  try {
    const url = new URL(form.base_url.trim())
    if (
      url.protocol !== 'https:' ||
      url.username ||
      url.password ||
      url.hash ||
      (url.port && url.port !== '443')
    ) {
      return 'Enter a public HTTPS endpoint on port 443'
    }
  } catch {
    return 'Enter a public HTTPS endpoint on port 443'
  }
  if (channelDestinationChanged(form, row) && !form.key.trim()) {
    return 'Enter an API key after changing the channel destination or type'
  }
  if (form.key.includes('\n') || form.key.includes('\r')) {
    return 'Enter one API key for this channel'
  }
  if (
    ![form.priority, form.weight].every(Number.isSafeInteger) ||
    form.weight < 0
  ) {
    return 'Enter valid integer priority and weight values'
  }
  if (form.model_mapping.trim()) {
    try {
      const mapping: unknown = JSON.parse(form.model_mapping)
      if (
        !mapping ||
        Array.isArray(mapping) ||
        typeof mapping !== 'object' ||
        Object.values(mapping).some((value) => typeof value !== 'string')
      ) {
        return 'Model mapping must be a JSON object of model names'
      }
    } catch {
      return 'Model mapping must be a JSON object of model names'
    }
  }
  return null
}

export function channelPayload(
  form: ChannelForm,
  row?: SelfOperatedChannel
): SelfOperatedChannelInput {
  const { key, public_name, status, ...values } = form
  return {
    ...values,
    name: form.name.trim(),
    base_url: form.base_url.trim(),
    models: splitChannelModels(form.models).join(','),
    ...(key.trim() ? { key: key.trim() } : {}),
    ...(public_name.trim() ? { public_name: public_name.trim() } : {}),
    ...(status === 1 || status === 2 || !row ? { status } : {}),
  }
}
