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
import { Link2, Shield } from 'lucide-react'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import {
  IconDiscord,
  IconGithub,
  IconLinuxDo,
  IconTelegram,
  IconWeChat,
} from '@/assets/brand-icons'
import { HumanVerification } from '@/components/human-verification'
import type { HumanVerificationState } from '@/components/human-verification/use-human-verification'
import { cn } from '@/lib/utils'

import { useOAuthLogin } from '../hooks/use-oauth-login'
import type { SystemStatus } from '../types'
import { AuthMethodButton, AuthMethodsLabel } from './auth-methods'

type OAuthProvidersProps = {
  status: SystemStatus | null
  disabled?: boolean
  className?: string
  onWeChatLogin?: () => void
  isWeChatLoading?: boolean
  redirectTo?: string
  preferredProvider?: 'github'
  registrationInvitation?: string
  /** Set to false when the caller already renders the "Or continue with" line. */
  showLabel?: boolean
  verification?: HumanVerificationState
  showVerification?: boolean
}

type ProviderButton = {
  key: string
  label: string
  onClick: () => void
  /** Always single-colour: it follows the button's text colour. */
  icon: ReactNode
  disabled?: boolean
}

export function OAuthProviders(props: OAuthProvidersProps) {
  const { t } = useTranslation()
  const oauth = useOAuthLogin(
    props.status,
    props.redirectTo,
    props.registrationInvitation,
    props.verification
  )
  const status = props.status
  const onWeChatLogin = props.onWeChatLogin

  const providerButtons: ProviderButton[] = []

  if (status?.wechat_login && onWeChatLogin) {
    providerButtons.push({
      key: 'wechat',
      label: t('Continue with WeChat'),
      onClick: onWeChatLogin,
      icon: <IconWeChat />,
      disabled: props.isWeChatLoading ?? false,
    })
  }

  if (status?.github_oauth) {
    providerButtons.push({
      key: 'github',
      label: oauth.githubButtonText || t('Continue with GitHub'),
      onClick: oauth.handleGitHubLogin,
      icon: <IconGithub />,
      disabled: oauth.githubButtonDisabled,
    })
  }

  if (status?.discord_oauth) {
    providerButtons.push({
      key: 'discord',
      label: t('Continue with Discord'),
      onClick: oauth.handleDiscordLogin,
      icon: <IconDiscord />,
    })
  }

  if (status?.oidc_enabled) {
    const oidcDisplayName = status.oidc_display_name?.trim() || 'OIDC'
    providerButtons.push({
      key: 'oidc',
      label: t('Continue with {{name}}', {
        name: oidcDisplayName,
      }),
      onClick: oauth.handleOIDCLogin,
      icon: <Shield />,
    })
  }

  if (status?.linuxdo_oauth) {
    providerButtons.push({
      key: 'linuxdo',
      label: t('Continue with LinuxDO'),
      onClick: oauth.handleLinuxDOLogin,
      // The mark ships with fixed brand fills, so it is desaturated here.
      icon: <IconLinuxDo className='grayscale' />,
    })
  }

  if (status?.telegram_oauth) {
    providerButtons.push({
      key: 'telegram',
      label: t('Continue with Telegram'),
      onClick: oauth.handleTelegramLogin,
      icon: <IconTelegram />,
    })
  }

  // Custom OAuth providers
  const customProviders = status?.custom_oauth_providers
  if (customProviders && customProviders.length > 0) {
    for (const provider of customProviders) {
      providerButtons.push({
        key: `custom-${provider.slug}`,
        label: t('Continue with {{name}}', { name: provider.name }),
        onClick: () => oauth.handleCustomOAuthLogin(provider),
        icon: <Link2 />,
      })
    }
  }

  if (providerButtons.length === 0) return null

  if (props.preferredProvider === 'github') {
    providerButtons.sort(
      (first, second) =>
        Number(second.key === 'github') - Number(first.key === 'github')
    )
  }

  const allDisabled = (props.disabled ?? false) || oauth.isLoading

  return (
    <div className={cn('grid gap-3', props.className)}>
      {props.showLabel !== false && <AuthMethodsLabel />}
      {props.verification && props.showVerification !== false && (
        <HumanVerification verification={props.verification} />
      )}

      {providerButtons.map((provider) => (
        <AuthMethodButton
          key={provider.key}
          icon={provider.icon}
          disabled={allDisabled || provider.disabled}
          onClick={provider.onClick}
        >
          {provider.label}
        </AuthMethodButton>
      ))}
    </div>
  )
}
