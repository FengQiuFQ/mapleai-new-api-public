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
  RegistrationInvitations,
  RegistrationEmailBlacklist,
} from '@/features/registration-controls'

import { FirewallSection } from '../request-limits/firewall-section'
import { RateLimitSection } from '../request-limits/rate-limit-section'
import { SecurityHeadersSection } from '../request-limits/security-headers-section'
import { SSRFSection } from '../request-limits/ssrf-section'
import { TokenLimitSection } from '../request-limits/token-limit-section'
import { UpstreamShieldSection } from '../request-limits/upstream-shield-section'
import type { SecuritySettings } from '../types'
import { createSectionRegistry } from '../utils/section-registry'

const SECURITY_SECTIONS = [
  {
    id: 'registration-invitations',
    titleKey: 'Registration invitations',
    build: () => <RegistrationInvitations />,
  },
  {
    id: 'registration-email-blacklist',
    titleKey: 'Registration email blacklist',
    build: () => <RegistrationEmailBlacklist />,
  },
  {
    id: 'rate-limit',
    titleKey: 'Rate Limiting',
    build: (settings: SecuritySettings) => (
      <RateLimitSection
        defaultValues={{
          ModelRequestRateLimitEnabled: settings.ModelRequestRateLimitEnabled,
          ModelRequestRateLimitCount: settings.ModelRequestRateLimitCount,
          ModelRequestRateLimitSuccessCount:
            settings.ModelRequestRateLimitSuccessCount,
          ModelRequestRateLimitDurationMinutes:
            settings.ModelRequestRateLimitDurationMinutes,
          ModelRequestRateLimitGroup: settings.ModelRequestRateLimitGroup,
        }}
      />
    ),
  },

  {
    id: 'ssrf',
    titleKey: 'SSRF Protection',
    build: (settings: SecuritySettings) => (
      <SSRFSection
        defaultValues={{
          'fetch_setting.enable_ssrf_protection':
            settings['fetch_setting.enable_ssrf_protection'],
          'fetch_setting.allow_private_ip':
            settings['fetch_setting.allow_private_ip'],
          'fetch_setting.domain_filter_mode':
            settings['fetch_setting.domain_filter_mode'],
          'fetch_setting.ip_filter_mode':
            settings['fetch_setting.ip_filter_mode'],
          'fetch_setting.domain_list': settings['fetch_setting.domain_list'],
          'fetch_setting.ip_list': settings['fetch_setting.ip_list'],
          'fetch_setting.allowed_ports':
            settings['fetch_setting.allowed_ports'],
          'fetch_setting.apply_ip_filter_for_domain':
            settings['fetch_setting.apply_ip_filter_for_domain'],
        }}
      />
    ),
  },
  {
    id: 'token-limits',
    titleKey: 'Token Limits',
    build: (settings: SecuritySettings) => (
      <TokenLimitSection
        defaultValues={{
          'token_setting.max_user_tokens':
            settings['token_setting.max_user_tokens'],
        }}
      />
    ),
  },
  {
    id: 'firewall',
    titleKey: 'Request Firewall',
    build: (settings: SecuritySettings) => (
      <FirewallSection
        defaultValues={{
          'maple_waf.enabled': settings['maple_waf.enabled'],
          'maple_waf.injection_mode': settings['maple_waf.injection_mode'],
          'maple_waf.ban_enabled': settings['maple_waf.ban_enabled'],
          'maple_waf.ban_threshold': settings['maple_waf.ban_threshold'],
          'maple_waf.ban_window_seconds':
            settings['maple_waf.ban_window_seconds'],
          'maple_waf.ban_seconds': settings['maple_waf.ban_seconds'],
          'maple_waf.ban_scope': settings['maple_waf.ban_scope'],
          'maple_waf.ip_allowlist': settings['maple_waf.ip_allowlist'],
          'maple_waf.api_body_limit_mb':
            settings['maple_waf.api_body_limit_mb'],
        }}
      />
    ),
  },
  {
    id: 'security-headers',
    titleKey: 'Security Headers',
    build: (settings: SecuritySettings) => (
      <SecurityHeadersSection
        defaultValues={{
          'maple_headers.enabled': settings['maple_headers.enabled'],
          'maple_headers.csp_mode': settings['maple_headers.csp_mode'],
          'maple_headers.csp_extra_origins':
            settings['maple_headers.csp_extra_origins'],
          'maple_headers.frame_options':
            settings['maple_headers.frame_options'],
          'maple_headers.hsts_max_age': settings['maple_headers.hsts_max_age'],
          'maple_headers.hsts_include_subdomains':
            settings['maple_headers.hsts_include_subdomains'],
        }}
      />
    ),
  },
  {
    id: 'upstream-shield',
    titleKey: 'Upstream Shield',
    build: (settings: SecuritySettings) => (
      <UpstreamShieldSection
        defaultValues={{
          'maple_shield.enabled': settings['maple_shield.enabled'],
          'maple_shield.success_body_mode':
            settings['maple_shield.success_body_mode'],
          'maple_shield.extra_deny_terms':
            settings['maple_shield.extra_deny_terms'],
          'maple_shield.breaker_enabled':
            settings['maple_shield.breaker_enabled'],
          'maple_upstream.affinity_passthrough':
            settings['maple_upstream.affinity_passthrough'],
        }}
      />
    ),
  },
] as const

export type SecuritySectionId = (typeof SECURITY_SECTIONS)[number]['id']

const securityRegistry = createSectionRegistry<
  SecuritySectionId,
  SecuritySettings
>({
  sections: SECURITY_SECTIONS,
  defaultSection: 'rate-limit',
  basePath: '/system-settings/security',
  urlStyle: 'path',
})

export const SECURITY_SECTION_IDS = securityRegistry.sectionIds
export const SECURITY_DEFAULT_SECTION = securityRegistry.defaultSection
export const getSecuritySectionNavItems = securityRegistry.getSectionNavItems
export const getSecuritySectionContent = securityRegistry.getSectionContent
export const getSecuritySectionMeta = securityRegistry.getSectionMeta
