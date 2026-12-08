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
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, test, vi } from 'vitest'

import { PaymentMethodDialog } from '../payment-method-dialog'

test('administrators can select and save the exact USDT gateway method without editing JSON', async () => {
  const saved = vi.fn()
  render(<PaymentMethodDialog open onOpenChange={vi.fn()} onSave={saved} />)
  const user = userEvent.setup()
  await user.click(screen.getByRole('combobox', { name: 'Payment type key' }))
  await user.click(screen.getByRole('option', { name: 'USDT (Epay: usdt)' }))
  expect(screen.getByRole('textbox', { name: 'Name' })).toHaveValue('USDT')
  await user.click(screen.getByRole('button', { name: 'Add' }))
  await waitFor(() =>
    expect(saved).toHaveBeenCalledWith({
      name: 'USDT',
      type: 'usdt',
      icon: 'LuCircleDollarSign',
    })
  )
})
