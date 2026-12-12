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
import { expect, it, vi } from 'vitest'

import { LEGAL_DOCUMENTS } from '@/features/legal/catalog'

import { LegalConsent } from '../legal-consent'

const bothDocuments = {
  user_agreement_enabled: true,
  privacy_policy_enabled: true,
}

function renderConsent(
  status: Record<string, unknown>,
  checked = false,
  onCheckedChange = vi.fn()
) {
  render(
    <LegalConsent
      status={status}
      checked={checked}
      onCheckedChange={onCheckedChange}
    />
  )
  return onCheckedChange
}

async function openReviewDialog() {
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Review terms' }))
  return { user, dialog: await screen.findByRole('dialog') }
}

it('lists all published documents for review while keeping the original agreement checkbox', async () => {
  renderConsent({
    ...bothDocuments,
    legal_documents: LEGAL_DOCUMENTS.map((document) => document.id),
  })
  expect(screen.getByRole('checkbox')).toHaveAccessibleName(
    /User Agreement.*Privacy Policy/
  )
  const { dialog } = await openReviewDialog()
  expect(within(dialog).getAllByRole('link')).toHaveLength(8)
  expect(
    within(dialog).getByRole('link', { name: 'Refund Policy' })
  ).toHaveAttribute('href', '/legal/refund')
})

it('renders nothing when the site has no legal document enabled', () => {
  const { container } = render(
    <LegalConsent status={{}} checked={false} onCheckedChange={vi.fn()} />
  )

  expect(container).toBeEmptyDOMElement()
})

it('names every enabled document in the consent checkbox', () => {
  renderConsent(bothDocuments)

  expect(
    screen.getByRole('checkbox', {
      name: 'I have read and agree to the User Agreement and Privacy Policy',
    })
  ).not.toBeChecked()
})

it('opens each document of the consent sentence in a new tab', () => {
  renderConsent(bothDocuments)

  const agreement = screen.getByRole('link', { name: 'User Agreement' })
  const privacy = screen.getByRole('link', { name: 'Privacy Policy' })

  expect(agreement).toHaveAttribute('href', '/user-agreement')
  expect(agreement).toHaveAttribute('target', '_blank')
  expect(agreement).toHaveAttribute('rel', 'noopener noreferrer')
  expect(privacy).toHaveAttribute('href', '/privacy-policy')
  expect(privacy).toHaveAttribute('target', '_blank')
})

it('reports consent when the checkbox is ticked', async () => {
  const onCheckedChange = renderConsent(bothDocuments)

  await userEvent.setup().click(screen.getByRole('checkbox'))

  expect(onCheckedChange).toHaveBeenCalledExactlyOnceWith(true)
})

it('reports withdrawn consent when the ticked checkbox is cleared', async () => {
  const onCheckedChange = renderConsent(bothDocuments, true)

  await userEvent.setup().click(screen.getByRole('checkbox'))

  expect(onCheckedChange).toHaveBeenCalledExactlyOnceWith(false)
})

it('lists only the enabled documents in the review dialog', async () => {
  renderConsent({ privacy_policy_enabled: true })

  const { dialog } = await openReviewDialog()

  expect(dialog).toHaveAccessibleName('Legal terms')
  const documents = within(dialog).getAllByRole('link')
  expect(documents).toHaveLength(1)
  expect(documents[0]).toHaveTextContent('Privacy Policy')
  expect(documents[0]).toHaveAttribute('href', '/privacy-policy')
  expect(documents[0]).toHaveAttribute('target', '_blank')
  expect(documents[0]).toHaveAttribute('rel', 'noopener noreferrer')
})

it('gives consent and closes the review dialog when accepted', async () => {
  const onCheckedChange = renderConsent(bothDocuments)
  const { user, dialog } = await openReviewDialog()

  await user.click(within(dialog).getByRole('button', { name: 'Accept' }))

  expect(onCheckedChange).toHaveBeenCalledExactlyOnceWith(true)
  await waitFor(() =>
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  )
})

it('withdraws consent and closes the review dialog when declined', async () => {
  const onCheckedChange = renderConsent(bothDocuments, true)
  const { user, dialog } = await openReviewDialog()

  await user.click(within(dialog).getByRole('button', { name: 'Decline' }))

  expect(onCheckedChange).toHaveBeenCalledExactlyOnceWith(false)
  await waitFor(() =>
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  )
})

it('leaves consent untouched when the review dialog is dismissed', async () => {
  const onCheckedChange = renderConsent(bothDocuments)
  const { user } = await openReviewDialog()

  await user.keyboard('{Escape}')

  await waitFor(() =>
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  )
  expect(onCheckedChange).not.toHaveBeenCalled()
})

it('lays decline and accept out as two equal columns', async () => {
  renderConsent(bothDocuments)
  const { dialog } = await openReviewDialog()

  const decline = within(dialog).getByRole('button', { name: 'Decline' })
  const accept = within(dialog).getByRole('button', { name: 'Accept' })

  expect(decline.parentElement).toBe(accept.parentElement)
  expect(decline.parentElement).toHaveClass('grid', 'grid-cols-2')
  expect(decline).toHaveClass('w-full')
  expect(accept).toHaveClass('w-full')
})
