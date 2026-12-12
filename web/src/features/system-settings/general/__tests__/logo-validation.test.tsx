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
import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { SettingsPageProvider } from '../../components/settings-page-context'
import { SystemInfoSection } from '../system-info-section'

function SettingsFixture(props: { logo: string }) {
  const [container, setContainer] = useState<HTMLDivElement | null>(null)

  return (
    <>
      <div ref={setContainer} />
      <SettingsPageProvider actionsContainer={container}>
        <SystemInfoSection
          defaultValues={{
            SystemName: 'MapleAI',
            ServerAddress: 'https://console.example.com',
            ApiAddress: '',
            TaskPublicAddress: '',
            Logo: props.logo,
            Footer: '',
            About: '',
            HomePageContent: '',
            general_setting: { docs_link: '' },
            legal: { user_agreement: '', privacy_policy: '' },
          }}
        />
      </SettingsPageProvider>
    </>
  )
}

async function renderSettings(logo: string) {
  const queryClient = new QueryClient({
    defaultOptions: { mutations: { retry: false } },
  })
  const root = createRootRoute({
    component: () => <SettingsFixture logo={logo} />,
  })
  const router = createRouter({
    routeTree: root,
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })

  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  await screen.findByRole('textbox', { name: 'Logo URL' })
  return userEvent.setup()
}

beforeEach(() => {
  vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
  vi.spyOn(api, 'put').mockResolvedValue({ data: { success: true } })
})

describe('system logo validation', () => {
  it('saves another setting when the existing logo uses a site path', async () => {
    const user = await renderSettings('/maple-logo.svg')
    const name = screen.getByRole('textbox', { name: 'System Name' })
    await user.clear(name)
    await user.type(name, 'MapleAI Test')
    await user.click(screen.getByRole('button', { name: 'Save Changes' }))

    await waitFor(() =>
      expect(api.put).toHaveBeenCalledWith('/api/option/', {
        key: 'SystemName',
        value: 'MapleAI Test',
      })
    )
    expect(screen.getByRole('textbox', { name: 'Logo URL' })).toHaveAttribute(
      'aria-invalid',
      'false'
    )
  })

  it.each(['/maple-logo.svg', 'https://assets.example.com/logo.svg', ''])(
    'saves the logo value "%s" without rewriting it',
    async (logo) => {
      const user = await renderSettings('https://assets.example.com/old.svg')
      const input = screen.getByRole('textbox', { name: 'Logo URL' })
      await user.clear(input)
      if (logo) await user.type(input, logo)
      await user.click(screen.getByRole('button', { name: 'Save Changes' }))

      await waitFor(() =>
        expect(api.put).toHaveBeenCalledWith('/api/option/', {
          key: 'Logo',
          value: logo,
        })
      )
    }
  )

  it('explains an invalid logo address and prevents saving it', async () => {
    const user = await renderSettings('')
    const input = screen.getByRole('textbox', { name: 'Logo URL' })
    await user.type(input, '//assets.example.com/logo.svg')
    await user.click(screen.getByRole('button', { name: 'Save Changes' }))

    expect(
      await screen.findByText(
        'Enter an HTTP(S) URL or a site path starting with /'
      )
    ).toBeVisible()
    expect(input).toHaveAttribute('aria-invalid', 'true')
    expect(api.put).not.toHaveBeenCalled()
  })
})
