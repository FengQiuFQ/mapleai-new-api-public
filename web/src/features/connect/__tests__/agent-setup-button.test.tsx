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
import { createInstance } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { toast } from 'sonner'
import { afterEach, expect, test, vi } from 'vitest'

import en from '@/i18n/locales/en.json'
import zh from '@/i18n/locales/zh.json'
import { useSystemConfigStore } from '@/stores/system-config-store'

import { AgentSetupButton } from '../components/agent-setup-button'

const i18n = createInstance()
await i18n.init({
  lng: 'en',
  resources: { en, zh },
  initAsync: false,
})
let client: QueryClient

afterEach(async () => {
  cleanup()
  client?.clear()
  toast.dismiss()
  vi.restoreAllMocks()
  await i18n.changeLanguage('en')
})

function renderButton() {
  client = new QueryClient()
  return render(
    <QueryClientProvider client={client}>
      <I18nextProvider i18n={i18n}>
        <AgentSetupButton />
      </I18nextProvider>
    </QueryClientProvider>
  )
}

test('copies a same-origin setup instruction with current branding and no credentials', async () => {
  const user = userEvent.setup()
  const write = vi.spyOn(navigator.clipboard, 'writeText')
  const get = vi.spyOn(globalThis, 'fetch')
  renderButton()

  await user.click(screen.getByRole('button', { name: 'Onboard your Agent' }))

  await waitFor(() => expect(write).toHaveBeenCalledOnce())
  const text = write.mock.calls[0][0]
  expect(text).toContain(`${window.location.origin}/agent-setup/prompt.md`)
  expect(text).toContain(useSystemConfigStore.getState().config.systemName)
  expect(text).not.toMatch(/sk-|nap_|Authorization|Bearer/)
  expect(get).not.toHaveBeenCalled()
  expect(
    screen.getByRole('button', { name: 'Agent prompt copied' })
  ).toBeVisible()
})

test('keeps the idle label and reports clipboard failure without announcing success', async () => {
  const user = userEvent.setup()
  vi.spyOn(navigator.clipboard, 'writeText').mockRejectedValue(
    new Error('Clipboard permission denied')
  )
  const error = vi.spyOn(toast, 'error')
  const success = vi.spyOn(toast, 'success')
  renderButton()

  await user.click(screen.getByRole('button', { name: 'Onboard your Agent' }))

  await waitFor(() => expect(error).toHaveBeenCalled())
  expect(success).not.toHaveBeenCalled()
  expect(
    screen.getByRole('button', { name: 'Onboard your Agent' })
  ).toBeVisible()
})

test('keyboard activation copies the prompt and language changes update the label', async () => {
  const user = userEvent.setup()
  const write = vi.spyOn(navigator.clipboard, 'writeText')
  await i18n.changeLanguage('zh')
  renderButton()

  const button = screen.getByRole('button', { name: '让 Agent 一键接入' })
  await user.tab()
  expect(button).toHaveFocus()
  await user.keyboard('{Enter}')

  await waitFor(() => expect(write).toHaveBeenCalledOnce())
  expect(write.mock.calls[0][0]).toContain('读取')
  expect(
    screen.getByRole('button', { name: '已复制 Agent 提示词' })
  ).toBeVisible()
  await act(() => i18n.changeLanguage('en'))
  expect(
    screen.getByRole('button', { name: 'Onboard your Agent' })
  ).toBeVisible()
})
