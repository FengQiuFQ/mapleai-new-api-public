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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, it } from 'vitest'

import { STATUS_QUERY_KEY, type StatusData } from '@/lib/status-query'

import { MapleFaq } from '../maple/faq'

let client: QueryClient

beforeEach(() => {
  client = new QueryClient({
    defaultOptions: { queries: { enabled: false, retry: false } },
  })
})

afterEach(() => {
  client.clear()
})

function renderFaq(status: StatusData) {
  client.setQueryData(STATUS_QUERY_KEY, status)
  return render(
    <QueryClientProvider client={client}>
      <MapleFaq />
    </QueryClientProvider>
  )
}

const faq = [
  {
    id: 1,
    question: 'How do I top up?',
    answer: 'Open the wallet in the console.',
  },
  { id: 2, question: 'Which address do I use?', answer: 'The /v1 address.' },
]

it('renders nothing when the operator turned the FAQ off', () => {
  const view = renderFaq({ faq_enabled: false, faq })

  expect(view.container).toBeEmptyDOMElement()
})

it('renders nothing when the FAQ has no entries', () => {
  const view = renderFaq({ faq_enabled: true, faq: [] })

  expect(view.container).toBeEmptyDOMElement()
})

it('lists every question collapsed and reveals an answer on click', async () => {
  const user = userEvent.setup()
  renderFaq({ faq_enabled: true, faq })

  const question = screen.getByRole('button', { name: 'How do I top up?' })
  expect(
    screen.getByRole('button', { name: 'Which address do I use?' })
  ).toHaveAttribute('aria-expanded', 'false')
  expect(question).toHaveAttribute('aria-expanded', 'false')
  expect(
    screen.queryByText('Open the wallet in the console.')
  ).not.toBeInTheDocument()

  await user.click(question)

  expect(question).toHaveAttribute('aria-expanded', 'true')
  expect(
    await screen.findByText('Open the wallet in the console.')
  ).toBeInTheDocument()
})

it('skips entries that have a question but no answer', () => {
  renderFaq({
    faq_enabled: true,
    faq: [...faq, { id: 3, question: 'Half written?', answer: '' }],
  })

  expect(
    screen.queryByRole('button', { name: 'Half written?' })
  ).not.toBeInTheDocument()
  expect(screen.getAllByRole('button')).toHaveLength(2)
})
