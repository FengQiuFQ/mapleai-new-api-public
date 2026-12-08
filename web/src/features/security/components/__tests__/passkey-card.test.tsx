import {
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { PasskeyCard } from '../passkey-card'

const phone = {
  id: 7,
  name: 'Phone',
  created_at: '2026-12-01T12:00:00Z',
  backup_eligible: true,
  backup_state: true,
}
const laptop = {
  id: 8,
  name: 'Laptop',
  created_at: '2026-12-02T12:00:00Z',
  backup_eligible: false,
  backup_state: false,
}
let credentials = [phone, laptop]

beforeEach(() => {
  credentials = [phone, laptop]
  vi.stubGlobal(
    'PublicKeyCredential',
    class {
      static isUserVerifyingPlatformAuthenticatorAvailable() {
        return Promise.resolve(true)
      }
    }
  )
  vi.stubGlobal('navigator', { credentials: { create: vi.fn(), get: vi.fn() } })
  vi.spyOn(api, 'get').mockImplementation(async (url) => ({
    data: {
      success: true,
      data:
        url === '/api/verify/methods'
          ? {
              scope: 'passkey.delete',
              methods: [{ method: 'password', available: true }],
              oauth_providers: [],
              password_encryption_enabled: false,
            }
          : { enabled: credentials.length > 0, credentials },
    },
  }))
})

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

it('shows multiple named credentials and renames only the selected credential', async () => {
  const patch = vi.spyOn(api, 'patch').mockImplementation(async (_, body) => {
    credentials = [phone, { ...laptop, name: (body as { name: string }).name }]
    return { data: { success: true, data: {} } }
  })
  const user = userEvent.setup()
  render(<PasskeyCard loading={false} />)
  expect(await screen.findByText('Phone')).toBeVisible()
  expect(screen.getByText('Laptop')).toBeVisible()
  expect(screen.getByRole('button', { name: 'Add Passkey' })).toBeVisible()
  await user.click(
    screen.getByRole('button', { name: 'Rename Passkey Laptop' })
  )
  const dialog = screen.getByRole('dialog', { name: 'Rename Passkey' })
  const input = within(dialog).getByLabelText('Passkey name')
  await user.clear(input)
  expect(within(dialog).getByRole('button', { name: 'Save' })).toBeDisabled()
  await user.type(input, 'Work laptop')
  await user.click(within(dialog).getByRole('button', { name: 'Save' }))
  expect(await screen.findByText('Work laptop')).toBeVisible()
  expect(screen.getByText('Phone')).toBeVisible()
  await waitFor(() =>
    expect(
      screen.queryByRole('dialog', { name: 'Rename Passkey' })
    ).not.toBeInTheDocument()
  )
  expect(patch).toHaveBeenCalledWith(
    '/api/user/passkey/8',
    { name: 'Work laptop' },
    expect.any(Object)
  )
})

it('binds removal verification to the selected ID and preserves another credential', async () => {
  const post = vi.spyOn(api, 'post').mockResolvedValue({
    data: {
      success: true,
      data: {
        proof_token: 'delete-one',
        scope: 'passkey.delete',
        method: 'password',
        expires_at: Math.floor(Date.now() / 1000) + 60,
      },
    },
  })
  const remove = vi.spyOn(api, 'delete').mockImplementation(async () => {
    credentials = [phone]
    return { data: { success: true, data: {} } }
  })
  const user = userEvent.setup()
  render(<PasskeyCard loading={false} />)
  await user.click(
    await screen.findByRole('button', { name: 'Remove Passkey Laptop' })
  )
  const confirm = screen.getByRole('alertdialog')
  expect(
    within(confirm).getByText(
      'Remove Laptop? Other registered Passkeys will remain available.'
    )
  ).toBeVisible()
  await user.click(within(confirm).getByRole('button', { name: 'Remove' }))
  await user.type(
    await screen.findByLabelText('Password', { selector: 'input' }),
    'password'
  )
  await user.click(screen.getByRole('button', { name: 'Verify' }))
  await waitFor(() =>
    expect(remove).toHaveBeenCalledWith(
      '/api/user/passkey/8',
      expect.objectContaining({
        headers: { 'X-Security-Proof': 'delete-one' },
        acceptAuthRotation: true,
      })
    )
  )
  expect(post).toHaveBeenCalledWith(
    '/api/verify',
    expect.objectContaining({
      scope: 'passkey.delete',
      context: { credential_id: 8 },
    }),
    expect.any(Object)
  )
  await waitFor(() =>
    expect(screen.queryByText('Laptop')).not.toBeInTheDocument()
  )
  expect(screen.getByText('Phone')).toBeVisible()
})

it('keeps names and a retry action visible when renaming fails', async () => {
  vi.spyOn(api, 'patch').mockResolvedValue({
    data: { success: false, message: 'Rename rejected' },
  })
  const user = userEvent.setup()
  render(<PasskeyCard loading={false} />)
  await user.click(
    await screen.findByRole('button', { name: 'Rename Passkey Phone' })
  )
  const dialog = screen.getByRole('dialog', { name: 'Rename Passkey' })
  const input = within(dialog).getByLabelText('Passkey name')
  await user.clear(input)
  await user.type(input, 'New name')
  await user.click(within(dialog).getByRole('button', { name: 'Save' }))
  await waitFor(() =>
    expect(screen.getByRole('button', { name: 'Save' })).toBeEnabled()
  )
  expect(screen.getByText('Phone')).toBeVisible()
  expect(screen.getByText('Laptop')).toBeVisible()
  expect(
    screen.getByLabelText('Passkey name', { selector: '#passkey-rename-name' })
  ).toHaveValue('New name')
})
