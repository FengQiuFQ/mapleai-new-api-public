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
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, it, vi } from 'vitest'

import type { SystemStatus } from '../../types'
import { OAuthProviders } from '../oauth-providers'

const everyProvider: SystemStatus = {
  wechat_login: true,
  github_oauth: true,
  discord_oauth: true,
  oidc_enabled: true,
  oidc_display_name: 'Corp SSO',
  linuxdo_oauth: true,
  telegram_oauth: true,
  custom_oauth_providers: [
    {
      id: 1,
      name: 'Acme',
      slug: 'acme',
      icon: '',
      client_id: 'acme-client',
      authorization_endpoint: 'https://sso.upstream.example/authorize',
      scopes: 'openid',
    },
  ],
}

it('renders nothing when no provider is enabled', () => {
  const { container } = render(<OAuthProviders status={{}} />)

  expect(container).toBeEmptyDOMElement()
})

it('lists one button per enabled provider under the "Or continue with" line', () => {
  render(<OAuthProviders status={everyProvider} onWeChatLogin={vi.fn()} />)

  const label = screen.getByText('Or continue with')
  const buttons = screen.getAllByRole('button')
  const expectedOrder = [
    'Continue with WeChat',
    'Continue with GitHub',
    'Continue with Discord',
    'Continue with Corp SSO',
    'Continue with LinuxDO',
    'Continue with Telegram',
    'Continue with Acme',
  ].map((name) => screen.getByRole('button', { name }))

  expect(buttons).toEqual(expectedOrder)
  expect(
    label.compareDocumentPosition(buttons[0]) & Node.DOCUMENT_POSITION_FOLLOWING
  ).toBeTruthy()
})

it('leaves the "Or continue with" line to the caller when asked to', () => {
  render(<OAuthProviders status={{ github_oauth: true }} showLabel={false} />)

  expect(screen.queryByText('Or continue with')).not.toBeInTheDocument()
  expect(
    screen.getByRole('button', { name: 'Continue with GitHub' })
  ).toBeEnabled()
})

it('places the hinted GitHub method before other enabled providers without starting login', () => {
  const open = vi.spyOn(window, 'open').mockReturnValue(null)
  render(
    <OAuthProviders
      status={everyProvider}
      onWeChatLogin={vi.fn()}
      preferredProvider='github'
    />
  )

  expect(screen.getAllByRole('button')[0]).toHaveAccessibleName(
    'Continue with GitHub'
  )
  expect(
    screen.getByRole('button', { name: 'Continue with WeChat' })
  ).toBeEnabled()
  expect(open).not.toHaveBeenCalled()
})

it('hides WeChat when the page offers no WeChat flow', () => {
  render(<OAuthProviders status={{ wechat_login: true, github_oauth: true }} />)

  expect(
    screen.queryByRole('button', { name: 'Continue with WeChat' })
  ).not.toBeInTheDocument()
})

it('disables every provider while the page is busy', () => {
  render(
    <OAuthProviders status={everyProvider} onWeChatLogin={vi.fn()} disabled />
  )

  for (const button of screen.getAllByRole('button')) {
    expect(button).toBeDisabled()
  }
})

it('starts the WeChat flow through the page callback', async () => {
  const onWeChatLogin = vi.fn()
  render(
    <OAuthProviders
      status={{ wechat_login: true }}
      onWeChatLogin={onWeChatLogin}
    />
  )

  await userEvent
    .setup()
    .click(screen.getByRole('button', { name: 'Continue with WeChat' }))

  expect(onWeChatLogin).toHaveBeenCalledOnce()
})

it('sizes every provider button full-width and 44px high', () => {
  render(<OAuthProviders status={everyProvider} onWeChatLogin={vi.fn()} />)

  for (const button of screen.getAllByRole('button')) {
    expect(button).toHaveClass('h-11', 'w-full')
  }
})

it('keeps provider marks decorative and single-colour', () => {
  render(<OAuthProviders status={everyProvider} onWeChatLogin={vi.fn()} />)

  // The marks carry no information the label does not already give.
  expect(screen.queryByRole('img')).not.toBeInTheDocument()
  // The LinuxDO mark is the only one drawn with fixed brand fills.
  expect(screen.getByTitle('LinuxDO').closest('svg')).toHaveClass('grayscale')
})
