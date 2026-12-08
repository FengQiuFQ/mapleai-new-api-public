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
import { cleanup, render } from '@testing-library/react'
import { afterEach, describe, expect, test } from 'vitest'

import { MapleWordmark } from '../maple-wordmark'

afterEach(() => {
  cleanup()
})

describe('MapleWordmark', () => {
  test('carries the brand name as its accessible label', () => {
    const { getByRole } = render(<MapleWordmark />)

    expect(getByRole('img', { name: 'MapleAI' })).toBeTruthy()
  })

  test('lets the caller override the label for context-specific banners', () => {
    const { getByRole } = render(<MapleWordmark label='MapleAI Gateway' />)

    expect(getByRole('img', { name: 'MapleAI Gateway' })).toBeTruthy()
  })

  test('keeps the reveal sweep decorative so it adds no extra announcement', () => {
    const { container } = render(<MapleWordmark />)
    const sweeps = container.querySelectorAll('.maple-wordmark-sweep')

    expect(sweeps).toHaveLength(1)
    expect(sweeps[0].getAttribute('aria-hidden')).toBe('true')
  })
})
