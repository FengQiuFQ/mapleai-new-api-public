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
import { useForm } from 'react-hook-form'
import { expect, it, vi } from 'vitest'

import { Button } from '@/components/ui/button'
import { Form } from '@/components/ui/form'
import {
  normalizeLegalSettings,
  type LegalSettingsValues,
} from '@/features/legal/settings'

import { LegalDocumentsEditor } from '../legal-documents-editor'

it('keeps each document edit when switching documents and saves the selected override keys', async () => {
  const onSubmit = vi.fn()
  function Editor() {
    const form = useForm<{ legal: LegalSettingsValues }>({
      defaultValues: {
        legal: normalizeLegalSettings({
          default_documents_enabled: true,
          user_agreement: 'Original terms',
        }),
      },
    })
    return (
      <Form {...form}>
        <form onSubmit={form.handleSubmit(onSubmit)}>
          <LegalDocumentsEditor />
          <Button type='submit'>Save</Button>
        </form>
      </Form>
    )
  }
  render(<Editor />)
  const user = userEvent.setup()
  expect(screen.getByRole('textbox', { name: 'Custom content' })).toHaveValue(
    'Original terms'
  )
  await user.click(screen.getByRole('combobox', { name: 'Document' }))
  await user.click(await screen.findByRole('option', { name: 'Refund Policy' }))
  await user.type(
    screen.getByRole('textbox', { name: 'Custom content' }),
    'Refund contact details'
  )
  expect(
    screen.getByRole('link', { name: 'View published document' })
  ).toHaveAttribute('href', '/legal/refund')
  await user.click(screen.getByRole('combobox', { name: 'Document' }))
  await user.click(
    await screen.findByRole('option', { name: 'Terms of Service' })
  )
  expect(screen.getByRole('textbox', { name: 'Custom content' })).toHaveValue(
    'Original terms'
  )
  await user.click(
    screen.getByRole('switch', { name: 'Use built-in legal documents' })
  )
  await user.click(screen.getByRole('button', { name: 'Save' }))
  await waitFor(() => expect(onSubmit).toHaveBeenCalled())
  expect(onSubmit.mock.calls[0][0].legal).toMatchObject({
    default_documents_enabled: false,
    user_agreement: 'Original terms',
    refund_policy: 'Refund contact details',
  })
})
