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
import { describe, expect, it } from 'vitest'

import type { AppReleaseConfig } from '../api'
import {
  appReleaseFormSchema,
  releaseConfiguration,
  releaseFormValues,
} from '../form'

const release: AppReleaseConfig = {
  enabled: true,
  revision: 7,
  min_supported_version_code: 2026120601,
  latest: {
    version_name: '1.1.0',
    version_code: 2026120701,
    published_at: 1796600045,
    notes: 'Actual release notes',
    apk: {
      url: 'https://downloads.example.com/MapleCode.apk',
      size: 61234567,
      sha256: 'a'.repeat(64),
    },
    signing_cert_sha256: 'b'.repeat(64),
  },
}

describe('application release form', () => {
  it('keeps the unconfigured state empty without inventing artifact metadata', () => {
    const empty = {
      enabled: false,
      revision: 0,
      min_supported_version_code: 0,
      latest: null,
    }
    const values = releaseFormValues(empty)
    expect(values.version_name).toBe('')
    expect(values.sha256).toBe('')
    expect(appReleaseFormSchema.safeParse(values).success).toBe(true)
    expect(releaseConfiguration(values, 0)).toEqual(empty)
    values.enabled = true
    expect(appReleaseFormSchema.safeParse(values).success).toBe(false)
  })

  it('preserves the artifact metadata, revision, and timestamp to the second', () => {
    const values = releaseFormValues(release)
    expect(appReleaseFormSchema.safeParse(values).success).toBe(true)
    expect(releaseConfiguration(values, release.revision)).toEqual(release)
  })

  it.each([
    ['sha256', 'fake-hash'],
    ['signing_cert_sha256', ''],
    ['url', 'http://downloads.example.com/a.apk'],
    ['size', '0'],
    ['version_code', '2147483648'],
    ['min_supported_version_code', '2026120801'],
    ['published_at', 'not-a-date'],
  ] as const)('rejects invalid %s before publication', (field, value) => {
    const values = releaseFormValues(release)
    values[field] = value
    expect(appReleaseFormSchema.safeParse(values).success).toBe(false)
  })

  it('supports withdrawing an existing release while keeping its real metadata', () => {
    const values = releaseFormValues(release)
    values.enabled = false
    expect(appReleaseFormSchema.safeParse(values).success).toBe(true)
    expect(releaseConfiguration(values, 7)).toEqual({
      ...release,
      enabled: false,
    })
  })
})
