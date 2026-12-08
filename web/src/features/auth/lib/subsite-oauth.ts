/* Copyright (C) 2023-2026 QuantumNous. Licensed under AGPL-3.0-or-later. */

export type SubsiteOAuthHandoff = {
  ticket: string
  provider: string
  intent: 'login' | 'bind' | 'verify'
  state: string
}

export function parseSubsiteOAuthHandoff(
  fragment: string
): SubsiteOAuthHandoff | null {
  const params = new URLSearchParams(fragment.replace(/^#/, ''))
  const ticket = params.get('ticket') ?? ''
  const provider = params.get('provider') ?? ''
  const intent = params.get('intent')
  const state = params.get('state') ?? ''
  if (
    !/^[A-Za-z0-9_-]{43}$/.test(ticket) ||
    !/^[a-z0-9][a-z0-9_-]{0,63}$/.test(provider) ||
    !/^[A-Za-z0-9_-]{43}$/.test(state) ||
    (intent !== 'login' && intent !== 'bind' && intent !== 'verify')
  ) {
    return null
  }
  return { ticket, provider, intent, state }
}

export function subsiteOAuthHandoffURL(value: string): string | null {
  try {
    const url = new URL(value)
    if (
      url.protocol !== 'https:' ||
      url.username ||
      url.password ||
      url.pathname !== '/oauth/subsite' ||
      url.search ||
      !parseSubsiteOAuthHandoff(url.hash)
    ) {
      return null
    }
    return url.toString()
  } catch {
    return null
  }
}
