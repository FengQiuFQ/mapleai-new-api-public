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
import { createInstance } from 'i18next'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { expect, test, vi } from 'vitest'

import zh from '@/i18n/locales/zh.json'

import { getTokenVerification } from '../../api'
import { ApiKeyVerificationSetting } from '../api-key-verification-setting'

vi.mock('../../api', () => ({ getTokenVerification: vi.fn() }))
vi.mock('../../hooks/use-key-secret-operation', () => ({
  useKeySecretOperation: () => ({ busy: false, dialogProps: {} }),
}))
vi.mock(
  '@/features/auth/secure-verification/components/secure-verification-dialog',
  () => ({
    SecureVerificationDialog: () => null,
  })
)

test('automatic key verification shows translated copy while preserving the automatic mode', async () => {
  vi.mocked(getTokenVerification).mockResolvedValue({
    mode: 'auto',
    version: 1,
    factors: {
      password: false,
      two_fa: false,
      passkey: false,
      two_fa_locked: false,
    },
    required: false,
    configurable: false,
  })
  const instance = createInstance()
  await instance.use(initReactI18next).init({
    lng: 'zhCN',
    fallbackLng: false,
    resources: { zhCN: zh },
  })
  render(
    <I18nextProvider i18n={instance}>
      <QueryClientProvider client={new QueryClient()}>
        <ApiKeyVerificationSetting />
      </QueryClientProvider>
    </I18nextProvider>
  )
  const select = await screen.findByRole('combobox', {
    name: '创建或轮换密钥时验证',
  })
  expect(select).toHaveTextContent('自动')
  expect(select).not.toHaveTextContent('auto')
  expect(
    screen.getByText('请先设置密码、两步验证或通行密钥，再配置密钥创建验证。')
  ).toBeVisible()
})
