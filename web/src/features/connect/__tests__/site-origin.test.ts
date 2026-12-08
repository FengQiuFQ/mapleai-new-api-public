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

import { resolveSiteOrigin } from '../lib/site-origin'

const CURRENT = 'https://visitor.example/'

describe('resolveSiteOrigin', () => {
  it('uses the configured public address without trailing slashes', () => {
    expect(resolveSiteOrigin(' https://api.example// ', CURRENT)).toBe(
      'https://api.example'
    )
  })

  it.each([
    ['an empty value', ''],
    ['a missing value', undefined],
    ['a non-string value', 42],
    ['the localhost default', 'http://localhost:3000'],
    ['a loopback IPv4 address', 'http://127.0.0.1:3000/'],
    ['a loopback IPv6 address', 'http://[::1]:3000'],
  ])('falls back to the address in use for %s', (_label, configured) => {
    expect(resolveSiteOrigin(configured, CURRENT)).toBe(
      'https://visitor.example'
    )
  })
})
