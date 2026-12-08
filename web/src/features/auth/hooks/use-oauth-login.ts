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
import { useState, useRef, useEffect } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import type { HumanVerificationState } from '@/components/human-verification/use-human-verification'
import { clearAuthentication } from '@/lib/api'
import { handleServerError } from '@/lib/handle-server-error'
import { AuthOperationError } from '@/lib/secure-verification'
import { createServerError } from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import { createOAuthAuthorization, logout } from '../api'
import {
  buildGitHubOAuthUrl,
  buildDiscordOAuthUrl,
  buildOIDCOAuthUrl,
  buildLinuxDOOAuthUrl,
} from '../lib/oauth'
import { rememberOAuthLoginRedirect } from '../lib/oauth-callback-mode'
import type { SystemStatus, CustomOAuthProviderInfo } from '../types'

function loginActor() {
  const { user, session } = useAuthStore.getState().auth
  return `${user?.id ?? 0}:${session?.sid ?? ''}:${user?.role ?? 0}`
}

/**
 * Hook for managing OAuth login
 */
export function useOAuthLogin(
  status: SystemStatus | null,
  redirectTo?: string,
  registrationInvitation?: string,
  verification?: HumanVerificationState
) {
  const { t } = useTranslation()
  const [isLoading, setIsLoading] = useState(false)
  const [githubButtonText, setGithubButtonText] = useState('')
  const [githubButtonDisabled, setGithubButtonDisabled] = useState(false)
  const githubTimeoutRef = useRef<NodeJS.Timeout | null>(null)
  const mounted = useRef(true)
  const authorizationRequest = useRef<AbortController | null>(null)

  useEffect(() => {
    mounted.current = true
    return () => {
      mounted.current = false
      authorizationRequest.current?.abort()
    }
  }, [])

  useEffect(() => {
    setGithubButtonText(t('Continue with GitHub'))

    return () => {
      if (githubTimeoutRef.current) {
        clearTimeout(githubTimeoutRef.current)
      }
    }
  }, [t])

  const resetSession = async (signal: AbortSignal, actor: string) => {
    signal.throwIfAborted()
    if (loginActor() !== actor) return false
    const response = await logout(false)
    signal.throwIfAborted()
    if (loginActor() !== actor) return false
    if (!response.success) {
      throw createServerError(response, t('Failed to sign out session'))
    }
    clearAuthentication()
    return true
  }

  const startAuthorization = async (provider: string) => {
    const controller = new AbortController()
    const actor = loginActor()
    authorizationRequest.current = controller
    const request = verification?.request
    verification?.reset()
    try {
      const result = await createOAuthAuthorization(
        provider,
        'login',
        undefined,
        controller.signal,
        undefined,
        registrationInvitation,
        request
      )
      controller.signal.throwIfAborted()
      if (!(await resetSession(controller.signal, actor))) return undefined
      return result
    } catch (error) {
      if (
        !mounted.current ||
        controller.signal.aborted ||
        loginActor() !== actor
      ) {
        return undefined
      }
      verification?.handleFailure(error)
      throw error
    } finally {
      if (authorizationRequest.current === controller) {
        authorizationRequest.current = null
      }
    }
  }

  const handleGitHubLogin = async () => {
    if (authorizationRequest.current) return
    if (verification && !verification.validate()) return
    if (!status?.github_client_id) return
    if (githubButtonDisabled) return

    setIsLoading(true)
    setGithubButtonDisabled(true)
    setGithubButtonText(t('Redirecting to GitHub...'))

    if (githubTimeoutRef.current) {
      clearTimeout(githubTimeoutRef.current)
    }

    githubTimeoutRef.current = setTimeout(() => {
      authorizationRequest.current?.abort()
      setIsLoading(false)
      setGithubButtonText(
        t('Request timed out, please refresh and restart GitHub login')
      )
      setGithubButtonDisabled(true)
    }, 20000)

    try {
      const result = await startAuthorization('github')
      if (!result || !mounted.current) return
      const { state, authorizationUrl } = result
      if (githubTimeoutRef.current) clearTimeout(githubTimeoutRef.current)
      rememberOAuthLoginRedirect(state, redirectTo)

      const url =
        authorizationUrl ?? buildGitHubOAuthUrl(status.github_client_id, state)
      window.open(url, '_self')
    } catch (error) {
      handleServerError(
        AuthOperationError.from(error, t('Failed to start GitHub login'))
      )
      if (githubTimeoutRef.current) {
        clearTimeout(githubTimeoutRef.current)
      }
      setIsLoading(false)
      setGithubButtonText(t('Continue with GitHub'))
      setGithubButtonDisabled(false)
    }
  }

  const handleDiscordLogin = async () => {
    if (authorizationRequest.current) return
    if (verification && !verification.validate()) return
    if (!status?.discord_client_id) return

    setIsLoading(true)
    try {
      const result = await startAuthorization('discord')
      if (!result || !mounted.current) return
      const { state, authorizationUrl } = result
      rememberOAuthLoginRedirect(state, redirectTo)

      const url =
        authorizationUrl ??
        buildDiscordOAuthUrl(status.discord_client_id, state)
      window.open(url, '_self')
    } catch (error) {
      handleServerError(
        AuthOperationError.from(error, t('Failed to start Discord login'))
      )
    } finally {
      if (mounted.current) setIsLoading(false)
    }
  }

  const handleOIDCLogin = async () => {
    if (authorizationRequest.current) return
    if (verification && !verification.validate()) return
    if (!status?.oidc_authorization_endpoint || !status?.oidc_client_id) return

    setIsLoading(true)
    try {
      const result = await startAuthorization('oidc')
      if (!result || !mounted.current) return
      const { state, authorizationUrl } = result
      rememberOAuthLoginRedirect(state, redirectTo)

      const url =
        authorizationUrl ??
        buildOIDCOAuthUrl(
          status.oidc_authorization_endpoint,
          status.oidc_client_id,
          state
        )
      window.open(url, '_self')
    } catch (error) {
      handleServerError(
        AuthOperationError.from(error, t('Failed to start OIDC login'))
      )
    } finally {
      if (mounted.current) setIsLoading(false)
    }
  }

  const handleLinuxDOLogin = async () => {
    if (authorizationRequest.current) return
    if (verification && !verification.validate()) return
    if (!status?.linuxdo_client_id) return

    setIsLoading(true)
    try {
      const result = await startAuthorization('linuxdo')
      if (!result || !mounted.current) return
      const { state, authorizationUrl } = result
      rememberOAuthLoginRedirect(state, redirectTo)

      const url =
        authorizationUrl ??
        buildLinuxDOOAuthUrl(status.linuxdo_client_id, state)
      window.open(url, '_self')
    } catch (error) {
      handleServerError(
        AuthOperationError.from(error, t('Failed to start LinuxDO login'))
      )
    } finally {
      if (mounted.current) setIsLoading(false)
    }
  }

  const handleTelegramLogin = async () => {
    if (authorizationRequest.current) return
    if (verification && !verification.validate()) return
    if (!status?.telegram_oauth_configured) {
      toast.error(
        t(
          'Telegram OAuth is not configured or enabled. Please contact your administrator.'
        )
      )
      return
    }
    setIsLoading(true)
    try {
      const authorization = await startAuthorization('telegram')
      if (!authorization || !mounted.current) return
      if (!authorization.authorizationUrl) {
        throw new AuthOperationError('Failed to initialize OAuth')
      }
      rememberOAuthLoginRedirect(authorization.state, redirectTo)
      window.open(authorization.authorizationUrl, '_self')
    } catch (error) {
      handleServerError(AuthOperationError.from(error))
    } finally {
      if (mounted.current) setIsLoading(false)
    }
  }

  const handleCustomOAuthLogin = async (provider: CustomOAuthProviderInfo) => {
    if (authorizationRequest.current) return
    if (verification && !verification.validate()) return
    if (!provider.authorization_endpoint || !provider.client_id) return

    setIsLoading(true)
    try {
      const result = await startAuthorization(provider.slug)
      if (!result || !mounted.current) return
      const { state, authorizationUrl } = result
      rememberOAuthLoginRedirect(state, redirectTo)

      if (authorizationUrl) {
        window.open(authorizationUrl, '_self')
        return
      }
      const redirectUri = `${window.location.origin}/oauth/${provider.slug}`
      const url = new URL(provider.authorization_endpoint)
      url.searchParams.set('client_id', provider.client_id)
      url.searchParams.set('redirect_uri', redirectUri)
      url.searchParams.set('response_type', 'code')
      url.searchParams.set('state', state)
      if (provider.scopes) {
        url.searchParams.set('scope', provider.scopes)
      }

      window.open(url.toString(), '_self')
    } catch (error) {
      handleServerError(
        AuthOperationError.from(
          error,
          t('Failed to start {{provider}} login', { provider: provider.name })
        )
      )
    } finally {
      if (mounted.current) setIsLoading(false)
    }
  }

  return {
    isLoading,
    githubButtonText,
    githubButtonDisabled,
    handleGitHubLogin,
    handleDiscordLogin,
    handleOIDCLogin,
    handleLinuxDOLogin,
    handleTelegramLogin,
    handleCustomOAuthLogin,
  }
}
