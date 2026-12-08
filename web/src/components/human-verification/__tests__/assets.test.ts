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
import { readFileSync } from 'node:fs'
import path from 'node:path'

import { describe, expect, it } from 'vitest'

import { CAP_WASM_URL } from '../cap-loader'

// Vitest runs from the web/ project root.
const webRoot = process.cwd()

describe('self-hosted Cap solver', () => {
  it('serves the solver that ships with the pinned @cap.js/wasm', () => {
    const served = readFileSync(path.join(webRoot, 'public', CAP_WASM_URL))
    const packaged = readFileSync(
      path.join(webRoot, 'node_modules/@cap.js/wasm/browser/cap_wasm_bg.wasm')
    )

    expect(served.equals(packaged)).toBe(true)
  })
})
