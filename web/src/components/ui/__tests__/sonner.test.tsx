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
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { toast } from 'sonner'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { Toaster } from '../sonner'

beforeEach(() => {
  toast.dismiss()
  // Pointer capture is part of Sonner's native swipe handling and absent in jsdom.
  Object.defineProperty(HTMLElement.prototype, 'setPointerCapture', {
    configurable: true,
    value: vi.fn(),
  })
})
afterEach(() => toast.dismiss())

describe('shared notifications', () => {
  it('keeps separate notices and dismisses only the selected notice', async () => {
    const user = userEvent.setup()
    render(<Toaster closeButton duration={60_000} />)
    toast.success('Key saved', { description: 'Ready to use' })
    toast.error('Request failed', { description: 'Try again later' })
    const success = (await screen.findByText('Key saved')).closest(
      '[data-sonner-toast]'
    ) as HTMLElement
    const error = (await screen.findByText('Request failed')).closest(
      '[data-sonner-toast]'
    ) as HTMLElement
    expect(within(success).getByText('Ready to use')).toBeInTheDocument()
    expect(within(error).getByText('Try again later')).toBeInTheDocument()
    await user.click(within(success).getByRole('button', { name: 'Close' }))
    await waitFor(() =>
      expect(screen.queryByText('Key saved')).not.toBeInTheDocument()
    )
    expect(screen.getByText('Request failed')).toBeInTheDocument()
  })

  it('allows closing a notification with the keyboard', async () => {
    const user = userEvent.setup()
    render(<Toaster closeButton duration={60_000} />)
    toast.info('Configuration updated')
    const notice = (await screen.findByText('Configuration updated')).closest(
      '[data-sonner-toast]'
    ) as HTMLElement
    const close = within(notice).getByRole('button', { name: 'Close' })
    close.focus()
    await user.keyboard('{Enter}')
    await waitFor(() =>
      expect(
        screen.queryByText('Configuration updated')
      ).not.toBeInTheDocument()
    )
  })
})
