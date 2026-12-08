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
import type { ConnectContext, ConnectProtocol } from './agents'
import {
  bashString,
  bashSingleString,
  javascriptString,
  literalString,
  gatewayOrigin,
  openAIBaseUrl,
} from './snippet-values'

export type QuickstartLanguage = 'curl' | 'python' | 'node'

export const QUICKSTART_PROTOCOLS: readonly {
  id: ConnectProtocol
  label: string
  /** Lower-case substring used to pick an example model for the protocol. */
  modelFamily: string
}[] = [
  { id: 'openai', label: 'OpenAI', modelFamily: 'gpt' },
  { id: 'anthropic', label: 'Anthropic', modelFamily: 'claude' },
  { id: 'gemini', label: 'Gemini', modelFamily: 'gemini' },
]

export const QUICKSTART_LANGUAGES: readonly {
  id: QuickstartLanguage
  label: string
  highlight: 'bash' | 'python' | 'javascript'
}[] = [
  { id: 'curl', label: 'cURL', highlight: 'bash' },
  { id: 'python', label: 'Python', highlight: 'python' },
  { id: 'node', label: 'Node.js', highlight: 'javascript' },
]

const PROMPT = 'Hello'

function openAiSnippet(language: QuickstartLanguage, ctx: ConnectContext) {
  if (language === 'python') {
    return [
      'from openai import OpenAI',
      '',
      'client = OpenAI(',
      `    base_url=${literalString(openAIBaseUrl(ctx.origin))},`,
      `    api_key=${literalString(ctx.apiKey)},`,
      ')',
      '',
      'response = client.chat.completions.create(',
      `    model=${literalString(ctx.model)},`,
      `    messages=[{"role": "user", "content": "${PROMPT}"}],`,
      ')',
      'print(response.choices[0].message.content)',
    ]
  }
  if (language === 'node') {
    return [
      "import OpenAI from 'openai'",
      '',
      'const client = new OpenAI({',
      `  baseURL: ${javascriptString(openAIBaseUrl(ctx.origin))},`,
      `  apiKey: ${javascriptString(ctx.apiKey)},`,
      '})',
      '',
      'const response = await client.chat.completions.create({',
      `  model: ${javascriptString(ctx.model)},`,
      `  messages: [{ role: 'user', content: '${PROMPT}' }],`,
      '})',
      'console.log(response.choices[0].message.content)',
    ]
  }
  return [
    `curl ${bashString(`${openAIBaseUrl(ctx.origin)}/chat/completions`)} \\`,
    `  -H ${bashString(`Authorization: Bearer ${ctx.apiKey}`)} \\`,
    '  -H "Content-Type: application/json" \\',
    `  -d ${bashSingleString(JSON.stringify({ model: ctx.model, messages: [{ role: 'user', content: PROMPT }] }, null, 2))}`,
  ]
}

function anthropicSnippet(language: QuickstartLanguage, ctx: ConnectContext) {
  if (language === 'python') {
    return [
      'import anthropic',
      '',
      'client = anthropic.Anthropic(',
      `    base_url=${literalString(ctx.origin)},`,
      `    api_key=${literalString(ctx.apiKey)},`,
      ')',
      '',
      'message = client.messages.create(',
      `    model=${literalString(ctx.model)},`,
      '    max_tokens=1024,',
      `    messages=[{"role": "user", "content": "${PROMPT}"}],`,
      ')',
      'print(message.content[0].text)',
    ]
  }
  if (language === 'node') {
    return [
      "import Anthropic from '@anthropic-ai/sdk'",
      '',
      'const client = new Anthropic({',
      `  baseURL: ${javascriptString(ctx.origin)},`,
      `  apiKey: ${javascriptString(ctx.apiKey)},`,
      '})',
      '',
      'const message = await client.messages.create({',
      `  model: ${javascriptString(ctx.model)},`,
      '  max_tokens: 1024,',
      `  messages: [{ role: 'user', content: '${PROMPT}' }],`,
      '})',
      'console.log(message.content)',
    ]
  }
  return [
    `curl ${bashString(`${openAIBaseUrl(ctx.origin)}/messages`)} \\`,
    `  -H ${bashString(`x-api-key: ${ctx.apiKey}`)} \\`,
    '  -H "anthropic-version: 2023-06-01" \\',
    '  -H "Content-Type: application/json" \\',
    `  -d ${bashSingleString(JSON.stringify({ model: ctx.model, max_tokens: 1024, messages: [{ role: 'user', content: PROMPT }] }, null, 2))}`,
  ]
}

function geminiSnippet(language: QuickstartLanguage, ctx: ConnectContext) {
  if (language === 'python') {
    return [
      'from google import genai',
      'from google.genai import types',
      '',
      'client = genai.Client(',
      `    api_key=${literalString(ctx.apiKey)},`,
      `    http_options=types.HttpOptions(base_url=${literalString(ctx.origin)}),`,
      ')',
      '',
      'response = client.models.generate_content(',
      `    model=${literalString(ctx.model)},`,
      `    contents="${PROMPT}",`,
      ')',
      'print(response.text)',
    ]
  }
  if (language === 'node') {
    return [
      "import { GoogleGenAI } from '@google/genai'",
      '',
      'const ai = new GoogleGenAI({',
      `  apiKey: ${javascriptString(ctx.apiKey)},`,
      `  httpOptions: { baseUrl: ${javascriptString(ctx.origin)} },`,
      '})',
      '',
      'const response = await ai.models.generateContent({',
      `  model: ${javascriptString(ctx.model)},`,
      `  contents: '${PROMPT}',`,
      '})',
      'console.log(response.text)',
    ]
  }
  return [
    `curl ${bashString(`${ctx.origin}/v1beta/models/${encodeURIComponent(ctx.model)}:generateContent`)} \\`,
    `  -H ${bashString(`x-goog-api-key: ${ctx.apiKey}`)} \\`,
    '  -H "Content-Type: application/json" \\',
    "  -d '{",
    `    "contents": [{"parts": [{"text": "${PROMPT}"}]}]`,
    "  }'",
  ]
}

/** A minimal "first request" for one protocol in one language. */
export function buildQuickstartSnippet(
  protocol: ConnectProtocol,
  language: QuickstartLanguage,
  ctx: ConnectContext
): string {
  ctx = { ...ctx, origin: gatewayOrigin(ctx.origin) }
  if (protocol === 'anthropic')
    {return anthropicSnippet(language, ctx).join('\n')}
  if (protocol === 'gemini') return geminiSnippet(language, ctx).join('\n')
  return openAiSnippet(language, ctx).join('\n')
}
