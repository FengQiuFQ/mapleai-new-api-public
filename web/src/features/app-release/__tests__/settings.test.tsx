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
import { act, cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { PropsWithChildren } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { AppReleaseSettings } from '..'
import {
  appReleaseQueryKey,
  getAppRelease,
  saveAppRelease,
  type AppReleaseConfig,
} from '../api'

vi.mock('../api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../api')>()),
  getAppRelease: vi.fn(),
  saveAppRelease: vi.fn(),
}))
vi.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}))
vi.mock('@/features/system-settings/components/form-navigation-guard', () => ({
  FormNavigationGuard: () => null,
}))
vi.mock('@/components/layout/components/section-page-layout', () => {
  const Slot = (props: PropsWithChildren) => <div>{props.children}</div>
  return {
    SectionPageLayout: Object.assign(Slot, {
      Title: Slot,
      Actions: Slot,
      Toolbar: Slot,
      Content: Slot,
    }),
  }
})

const config: AppReleaseConfig = {
  enabled: true,
  revision: 7,
  min_supported_version_code: 1,
  latest: {
    version_name: '1.1.0',
    version_code: 2,
    published_at: 1796600045,
    notes: 'Real release',
    apk: {
      url: 'https://downloads.example.com/app.apk',
      size: 1000,
      sha256: 'a'.repeat(64),
    },
    signing_cert_sha256: 'b'.repeat(64),
  },
}

function mount(
  client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
) {
  render(
    <QueryClientProvider client={client}>
      <AppReleaseSettings />
    </QueryClientProvider>
  )
  return userEvent.setup()
}

afterEach(cleanup)
beforeEach(() => {
  vi.clearAllMocks()
  vi.mocked(getAppRelease).mockResolvedValue(structuredClone(config))
  vi.mocked(saveAppRelease).mockImplementation(async (_channel, value) => ({
    ...value,
    revision: value.revision + 1,
  }))
})

describe('application release settings', () => {
  it('shows an unconfigured release without fabricated package details', async () => {
    vi.mocked(getAppRelease).mockResolvedValue({
      enabled: false,
      revision: 0,
      min_supported_version_code: 0,
      latest: null,
    })
    await mount()
    expect(await screen.findByLabelText('Version name')).toHaveValue('')
    expect(screen.getByLabelText('APK SHA-256')).toHaveValue('')
    expect(screen.getByText('Not configured')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()
    expect(saveAppRelease).not.toHaveBeenCalled()
  })

  it('sends the loaded revision and exact metadata, then accepts the committed state', async () => {
    const user = mount()
    const notes = await screen.findByLabelText('Release notes')
    await user.clear(notes)
    await user.type(notes, 'Updated actual notes')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(saveAppRelease).toHaveBeenCalledWith('stable', {
        ...config,
        latest: { ...config.latest, notes: 'Updated actual notes' },
      })
    )
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled()
    )
    expect(screen.getByLabelText('Release notes')).toHaveValue(
      'Updated actual notes'
    )
  })

  it('keeps unsaved values after a stale revision failure', async () => {
    vi.mocked(saveAppRelease).mockRejectedValue(new Error('revision_conflict'))
    const user = mount()
    const notes = await screen.findByLabelText('Release notes')
    await user.type(notes, ' retained')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(saveAppRelease).toHaveBeenCalledTimes(1))
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Save' })).toBeEnabled()
    )
    expect(notes).toHaveValue('Real release retained')
  })

  it('keeps the editing revision when a background refresh observes a newer release', async () => {
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    const user = mount(client)
    const notes = await screen.findByLabelText('Release notes')
    await user.type(notes, ' local edit')
    await act(async () => {
      client.setQueryData(appReleaseQueryKey('stable'), {
        ...config,
        revision: 8,
      })
    })
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(saveAppRelease).toHaveBeenCalledWith(
        'stable',
        expect.objectContaining({ revision: 7 })
      )
    )
  })
})
