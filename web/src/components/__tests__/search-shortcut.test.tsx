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
import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

async function renderSearchOn(platform: string) {
  vi.resetModules()
  vi.spyOn(navigator, 'platform', 'get').mockReturnValue(platform)
  // Fresh modules so the hint is worked out for the stubbed platform; the
  // provider comes from the same fresh graph as the component.
  const { SearchProvider } = await import('@/context/search-provider')
  const { Search } = await import('../search')
  render(
    <SearchProvider>
      <Search placeholder='Search' />
    </SearchProvider>
  )
  return screen.getByRole('button', { name: 'Search' })
}

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

describe('search shortcut hint', () => {
  it('names the Ctrl key on Windows and Linux keyboards', async () => {
    const button = await renderSearchOn('Win32')

    const keys = [...button.querySelectorAll('kbd')].map(
      (key) => key.textContent
    )
    expect(keys).toEqual(['Ctrl', 'K'])
  })

  it('names the Command key on Apple keyboards', async () => {
    const button = await renderSearchOn('MacIntel')

    const keys = [...button.querySelectorAll('kbd')].map(
      (key) => key.textContent
    )
    expect(keys).toEqual(['⌘', 'K'])
  })
})
