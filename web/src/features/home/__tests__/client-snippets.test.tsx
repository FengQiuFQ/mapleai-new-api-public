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
import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, it, vi } from 'vitest'

import type { ConnectContext } from '@/features/connect/lib/agents'

import type { LandingClient } from '../lib/landing-clients'
import { ClientSnippets } from '../maple/client-snippets'

const ctx: ConnectContext = {
  origin: 'https://gateway.example',
  apiKey: 'sk-YOUR_API_KEY',
  model: 'model-a',
  siteName: 'Maple',
}

function client(overrides: Partial<LandingClient> = {}): LandingClient {
  return {
    id: 'demo-agent',
    name: 'Demo Agent',
    icon: 'OpenAI',
    kind: 'agent',
    protocol: 'openai',
    oneClick: false,
    guideId: 'demo-agent',
    modelFamilies: [],
    snippets: (context) => [
      {
        id: 'settings',
        label: 'settings.json',
        code: `{"base": "${context.origin}/v1"}`,
      },
      {
        id: 'env',
        label: 'Environment variables',
        translateLabel: true,
        code: `export DEMO_KEY=${context.apiKey}`,
      },
    ],
    ...overrides,
  }
}

async function renderSnippets(
  landingClient: LandingClient,
  isAuthenticated: boolean
) {
  const router = createRouter({
    routeTree: createRootRoute({
      component: () => (
        <ClientSnippets
          client={landingClient}
          ctx={ctx}
          isAuthenticated={isAuthenticated}
        />
      ),
    }),
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })
  await router.load()
  return render(<RouterProvider router={router} />)
}

it('shows the first file and switches to another one from its tab', async () => {
  const user = userEvent.setup()
  await renderSnippets(client(), false)

  expect(
    screen.getByText('{"base": "https://gateway.example/v1"}')
  ).toBeInTheDocument()

  await user.click(screen.getByRole('tab', { name: 'Environment variables' }))

  expect(
    screen.getByRole('tab', { name: 'Environment variables' })
  ).toHaveAttribute('aria-selected', 'true')
  expect(
    screen.getByText('export DEMO_KEY=sk-YOUR_API_KEY')
  ).toBeInTheDocument()
})

it('copies the file that is currently shown', async () => {
  const user = userEvent.setup()
  const writeText = vi.spyOn(navigator.clipboard, 'writeText')
  await renderSnippets(client(), false)

  await user.click(screen.getByRole('tab', { name: 'Environment variables' }))
  await user.click(screen.getByRole('button', { name: 'Copy code' }))

  expect(writeText).toHaveBeenCalledWith('export DEMO_KEY=sk-YOUR_API_KEY')
})

it('asks a visitor to sign up for a configuration with their own key', async () => {
  await renderSnippets(client(), false)

  expect(
    screen.getByRole('link', {
      name: 'Sign up to get it with your key filled in',
    })
  ).toHaveAttribute('href', '/sign-up')
})

it('sends a signed-in user to the full guide of the chosen client', async () => {
  await renderSnippets(client(), true)

  expect(
    screen.getByRole('link', { name: 'Open the full guide' })
  ).toHaveAttribute('href', '/connect/demo-agent')
})

it('sends a signed-in user to the connect hub when the client has no guide', async () => {
  await renderSnippets(client({ guideId: undefined }), true)

  expect(screen.getByRole('link', { name: 'Connect hub' })).toHaveAttribute(
    'href',
    '/connect'
  )
})

it('labels a single file without tabs', async () => {
  await renderSnippets(
    client({
      snippets: () => [{ id: 'only', label: 'config.toml', code: 'x = 1' }],
    }),
    false
  )

  expect(screen.queryByRole('tablist')).not.toBeInTheDocument()
  expect(screen.getByText('config.toml')).toBeInTheDocument()
})
