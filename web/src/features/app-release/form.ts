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
import { z } from 'zod'

import type { AppReleaseConfig } from './api'

const digest = /^[a-fA-F0-9]{64}$/
const positiveInteger = (value: string) =>
  /^\d+$/.test(value) &&
  Number.isSafeInteger(Number(value)) &&
  Number(value) > 0

export const appReleaseFormSchema = z
  .object({
    enabled: z.boolean(),
    version_name: z.string().max(64),
    version_code: z.string(),
    published_at: z.string(),
    url: z.string().max(2048),
    size: z.string(),
    sha256: z.string(),
    signing_cert_sha256: z.string(),
    min_supported_version_code: z.string(),
    notes: z.string().max(16000),
  })
  .superRefine((value, ctx) => {
    const add = (path: keyof typeof value) =>
      ctx.addIssue({ code: 'custom', path: [path], message: 'Invalid value' })
    const minimum = Number(value.min_supported_version_code)
    if (
      !/^\d+$/.test(value.min_supported_version_code) ||
      !Number.isSafeInteger(minimum) ||
      minimum < 0 ||
      minimum > 2147483647
    ) {
      add('min_supported_version_code')
    }
    if (!value.enabled && !value.version_name.trim()) {
      if (minimum !== 0) add('min_supported_version_code')
      return
    }
    if (!/^v?\d+(?:\.\d+){1,3}$/.test(value.version_name.trim())) {
      add('version_name')
    }
    if (
      !positiveInteger(value.version_code) ||
      Number(value.version_code) > 2147483647
    ) {
      add('version_code')
    }
    if (
      !value.published_at ||
      !Number.isFinite(new Date(value.published_at).getTime())
    ) {
      add('published_at')
    }
    try {
      const url = new URL(value.url)
      if (
        url.protocol !== 'https:' ||
        url.username ||
        url.password ||
        url.hash
      ) {
        add('url')
      }
    } catch {
      add('url')
    }
    if (!positiveInteger(value.size) || Number(value.size) > 4294967296) {
      add('size')
    }
    if (!digest.test(value.sha256)) add('sha256')
    if (!digest.test(value.signing_cert_sha256)) add('signing_cert_sha256')
    if (minimum > Number(value.version_code)) add('min_supported_version_code')
  })

export type AppReleaseFormValues = z.infer<typeof appReleaseFormSchema>

export function releaseFormValues(
  config: AppReleaseConfig
): AppReleaseFormValues {
  const release = config.latest
  const published = release ? new Date(release.published_at * 1000) : null
  const local = published
    ? new Date(published.getTime() - published.getTimezoneOffset() * 60000)
        .toISOString()
        .slice(0, 19)
    : ''
  return {
    enabled: config.enabled,
    version_name: release?.version_name ?? '',
    version_code: release ? String(release.version_code) : '',
    published_at: local,
    url: release?.apk.url ?? '',
    size: release ? String(release.apk.size) : '',
    sha256: release?.apk.sha256 ?? '',
    signing_cert_sha256: release?.signing_cert_sha256 ?? '',
    min_supported_version_code: String(config.min_supported_version_code),
    notes: release?.notes ?? '',
  }
}

export function releaseConfiguration(
  values: AppReleaseFormValues,
  revision: number
): AppReleaseConfig {
  return {
    revision,
    enabled: values.enabled,
    min_supported_version_code: Number(values.min_supported_version_code),
    latest: values.version_name.trim()
      ? {
          version_name: values.version_name.trim(),
          version_code: Number(values.version_code),
          published_at: Math.floor(
            new Date(values.published_at).getTime() / 1000
          ),
          notes: values.notes,
          apk: {
            url: values.url,
            size: Number(values.size),
            sha256: values.sha256.toLowerCase(),
          },
          signing_cert_sha256: values.signing_cert_sha256.toLowerCase(),
        }
      : null,
  }
}
