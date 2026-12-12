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
import type { SystemStatus } from '@/features/auth/types'

export const LEGAL_DOCUMENTS = [
  { id: 'terms', labelKey: 'Terms of Service', settingKey: 'user_agreement' },
  { id: 'privacy', labelKey: 'Privacy Policy', settingKey: 'privacy_policy' },
  {
    id: 'aup',
    labelKey: 'Acceptable Use Policy',
    settingKey: 'acceptable_use_policy',
  },
  { id: 'refund', labelKey: 'Refund Policy', settingKey: 'refund_policy' },
  { id: 'disclaimer', labelKey: 'Disclaimer', settingKey: 'disclaimer' },
  {
    id: 'dpa',
    labelKey: 'Data Processing Statement',
    settingKey: 'data_processing',
  },
  {
    id: 'compliance',
    labelKey: 'Business Statement',
    settingKey: 'business_statement',
  },
  {
    id: 'supported-regions',
    labelKey: 'Supported Regions',
    settingKey: 'supported_regions',
  },
] as const

export type LegalDocumentId = (typeof LEGAL_DOCUMENTS)[number]['id']

export function getLegalDefinition(id: string) {
  const aliases: Record<string, string> = {
    'user-agreement': 'terms',
    'terms-of-service': 'terms',
    'privacy-policy': 'privacy',
    'acceptable-use-policy': 'aup',
    'refund-policy': 'refund',
  }
  return LEGAL_DOCUMENTS.find((document) => document.id === (aliases[id] ?? id))
}

export function getLegalLinks(status?: SystemStatus | null) {
  if (Array.isArray(status?.legal_documents)) {
    return LEGAL_DOCUMENTS.filter((document) =>
      status.legal_documents?.includes(document.id)
    ).map((document) => ({
      labelKey: document.labelKey,
      href: `/legal/${document.id}`,
    }))
  }

  // Older status payloads retain the original two-document contract.
  const links: Array<{ labelKey: string; href: string }> = []
  if (status?.user_agreement_enabled) {
    links.push({ labelKey: 'User Agreement', href: '/user-agreement' })
  }
  if (status?.privacy_policy_enabled) {
    links.push({ labelKey: 'Privacy Policy', href: '/privacy-policy' })
  }
  return links
}
