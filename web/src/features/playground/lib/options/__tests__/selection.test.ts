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
import { expect, test } from 'vitest'

import { getModelFallback } from '../playground-option-utils'

const available = [
  'codex-auto-review',
  'gpt-6.1-sol',
  'gpt-6.2-sol',
  'gpt-6.3-astra',
].map((value) => ({ value, label: value }))

test('an empty or unavailable saved model defaults to the highest available GPT version', () => {
  expect(getModelFallback(available, '')).toBe('gpt-6.3-astra')
  expect(getModelFallback(available.slice(0, -1), 'gpt-6.3-astra')).toBe(
    'gpt-6.2-sol'
  )
})

test('a saved review-only model is replaced while an explicit available model is preserved', () => {
  expect(getModelFallback(available, 'codex-auto-review')).toBe('gpt-6.3-astra')
  expect(getModelFallback(available, 'gpt-6.1-sol')).toBeNull()
})

test('numeric version comparison ignores catalogue ordering and does not mutate the catalogue', () => {
  const models = ['gpt-6.3-astra', 'gpt-6.10-sol', 'gpt-6.2-sol'].map(
    (value) => ({ value, label: value })
  )
  expect(getModelFallback(models, '')).toBe('gpt-6.10-sol')
  expect(models[0].value).toBe('gpt-6.3-astra')
})

test('an empty or review-only catalogue supplies no default model', () => {
  expect(getModelFallback([], '')).toBeNull()
  expect(getModelFallback(available.slice(0, 1), '')).toBeNull()
})

test('non-GPT catalogues retain their order and image models are not text defaults', () => {
  const models = ['gpt-image-1', 'claude-sonnet-4-6', 'gemini-4-pro'].map(
    (value) => ({ value, label: value })
  )
  expect(getModelFallback(models, '')).toBe('claude-sonnet-4-6')
  expect(getModelFallback(models, 'gpt-image-1')).toBeNull()
})
