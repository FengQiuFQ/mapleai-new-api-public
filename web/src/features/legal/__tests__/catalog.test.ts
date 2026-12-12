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
import { expect, it } from 'vitest'

import { getLegalDefinition, getLegalLinks, LEGAL_DOCUMENTS } from '../catalog'

it('uses only published catalog entries and ignores unknown server values', () => {
  expect(
    getLegalLinks({
      legal_documents: ['refund', 'unknown', 'privacy', 'refund'],
    })
  ).toEqual([
    { labelKey: 'Privacy Policy', href: '/legal/privacy' },
    { labelKey: 'Refund Policy', href: '/legal/refund' },
  ])
})

it('keeps legacy agreement and privacy links for older status payloads', () => {
  expect(
    getLegalLinks({
      user_agreement_enabled: true,
      privacy_policy_enabled: true,
    }).map((link) => link.href)
  ).toEqual(['/user-agreement', '/privacy-policy'])
  expect(
    getLegalLinks({ legal_documents: [], user_agreement_enabled: true })
  ).toEqual([])
})

it('resolves existing aliases and rejects paths outside the catalog', () => {
  expect(getLegalDefinition('user-agreement')?.id).toBe('terms')
  expect(getLegalDefinition('privacy-policy')?.id).toBe('privacy')
  expect(getLegalDefinition('../terms')).toBeUndefined()
  expect(getLegalDefinition('missing')).toBeUndefined()
  expect(LEGAL_DOCUMENTS).toHaveLength(8)
})
