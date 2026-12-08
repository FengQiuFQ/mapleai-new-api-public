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
import { SettingsPage } from '../components/settings-page'
import type { SecuritySettings } from '../types'
import {
  SECURITY_DEFAULT_SECTION,
  getSecuritySectionContent,
  getSecuritySectionMeta,
} from './section-registry.tsx'

const defaultSecuritySettings: SecuritySettings = {
  ModelRequestRateLimitEnabled: false,
  ModelRequestRateLimitCount: 0,
  ModelRequestRateLimitSuccessCount: 1000,
  ModelRequestRateLimitDurationMinutes: 1,
  ModelRequestRateLimitGroup: '',
  'fetch_setting.enable_ssrf_protection': true,
  'fetch_setting.allow_private_ip': false,
  'fetch_setting.domain_filter_mode': false,
  'fetch_setting.ip_filter_mode': false,
  'fetch_setting.domain_list': [],
  'fetch_setting.ip_list': [],
  'fetch_setting.allowed_ports': [],
  'fetch_setting.apply_ip_filter_for_domain': false,
  'token_setting.max_user_tokens': 1000,
  'maple_waf.enabled': true,
  'maple_waf.injection_mode': 'monitor',
  'maple_waf.ban_enabled': true,
  'maple_waf.ban_threshold': 10,
  'maple_waf.ban_window_seconds': 600,
  'maple_waf.ban_seconds': 1800,
  'maple_waf.ban_scope': 'non_relay',
  'maple_waf.ip_allowlist': [],
  'maple_waf.api_body_limit_mb': 32,
  'maple_headers.enabled': true,
  'maple_headers.csp_mode': 'report_only',
  'maple_headers.csp_extra_origins': [],
  'maple_headers.frame_options': 'SAMEORIGIN',
  'maple_headers.hsts_max_age': 0,
  'maple_headers.hsts_include_subdomains': false,
  'maple_shield.enabled': true,
  'maple_shield.success_body_mode': 'monitor',
  'maple_shield.extra_deny_terms': [],
  'maple_shield.breaker_enabled': true,
  'maple_upstream.affinity_passthrough': true,
}

export function SecuritySettings() {
  return (
    <SettingsPage
      routePath='/_authenticated/system-settings/security/$section'
      defaultSettings={defaultSecuritySettings}
      defaultSection={SECURITY_DEFAULT_SECTION}
      getSectionContent={getSecuritySectionContent}
      getSectionMeta={getSecuritySectionMeta}
    />
  )
}
