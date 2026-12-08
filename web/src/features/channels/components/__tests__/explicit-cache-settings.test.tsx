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
import { useForm } from 'react-hook-form'
import { describe, expect, test } from 'vitest'

import { Form } from '@/components/ui/form'

import { CHANNEL_TYPE_NEW_API, CHANNEL_TYPE_SUB2API } from '../../constants'
import {
  CHANNEL_FORM_DEFAULT_VALUES,
  channelFormSchema,
  transformChannelToFormDefaults,
  transformFormDataToCreatePayload,
  transformFormDataToUpdatePayload,
  type ChannelFormValues,
} from '../../lib/channel-form'
import { isAdvancedSettingsField } from '../../lib/channel-form-errors'
import { channelSchema } from '../../types'
import { ExplicitCacheSettings } from '../explicit-cache-settings'

const buildSettingsJSON = (values: ChannelFormValues) =>
  transformFormDataToUpdatePayload(values, 45).settings ?? ''

function CacheForm(props: {
  channelType: number
  disabled?: boolean
  onSave: (value: string) => void
}) {
  const form = useForm<ChannelFormValues>({
    defaultValues: { ...CHANNEL_FORM_DEFAULT_VALUES, type: props.channelType },
  })
  return (
    <Form {...form}>
      <form
        onSubmit={form.handleSubmit((values) =>
          props.onSave(buildSettingsJSON(values))
        )}
      >
        <ExplicitCacheSettings
          channelType={props.channelType}
          disabled={props.disabled}
        />
        <button type='submit'>Save</button>
      </form>
    </Form>
  )
}

describe('explicit cache upstream declaration', () => {
  test.each([24, CHANNEL_TYPE_NEW_API, CHANNEL_TYPE_SUB2API])(
    'type %s has explicit declaration and bounded lifetime inputs',
    async (channelType) => {
      const user = userEvent.setup()
      const saved: string[] = []
      render(
        <CacheForm
          channelType={channelType}
          onSave={(value) => saved.push(value)}
        />
      )
      const toggle = screen.getByRole('switch', {
        name: 'Upstream supports Gemini explicit caching',
      })
      expect(toggle).not.toBeChecked()
      const lifetime = screen.getByRole('spinbutton', {
        name: 'Maximum cache lifetime (seconds)',
      })
      expect(lifetime).toHaveValue(0)
      await user.click(toggle)
      await user.clear(lifetime)
      await user.type(lifetime, '3600')
      await user.click(screen.getByRole('button', { name: 'Save' }))
      expect(JSON.parse(saved[0])).toMatchObject({
        explicit_cache_upstream: true,
        explicit_cache_upstream_max_ttl_seconds: 3600,
      })
      expect(
        screen.getByText(
          /Cached content remains bound to this channel and credential/
        )
      ).toBeVisible()
    }
  )

  test('unrelated channel types hide controls and strip a prior relay declaration', () => {
    render(<CacheForm channelType={1} onSave={() => undefined} />)
    expect(screen.queryByRole('switch')).not.toBeInTheDocument()
    const settings = JSON.parse(
      buildSettingsJSON({
        ...CHANNEL_FORM_DEFAULT_VALUES,
        type: 1,
        settings: JSON.stringify({
          explicit_cache_upstream: true,
          explicit_cache_upstream_max_ttl_seconds: 900,
          unrelated: 'retained',
        }),
        explicit_cache_upstream: true,
        explicit_cache_upstream_max_ttl_seconds: 900,
      })
    )
    expect(settings).not.toHaveProperty('explicit_cache_upstream')
    expect(settings).not.toHaveProperty(
      'explicit_cache_upstream_max_ttl_seconds'
    )
    expect(settings.unrelated).toBe('retained')
  })

  test('sensitive read-only state prevents capability and lifetime changes', () => {
    render(
      <CacheForm
        channelType={CHANNEL_TYPE_NEW_API}
        disabled
        onSave={() => undefined}
      />
    )
    expect(screen.getByRole('switch')).toHaveAttribute('aria-disabled', 'true')
    expect(screen.getByRole('spinbutton')).toBeDisabled()
  })

  test.each([CHANNEL_TYPE_NEW_API, CHANNEL_TYPE_SUB2API, 24])(
    'type %s create and update retain settings in the correct JSON column',
    (channelType) => {
      const values = {
        ...CHANNEL_FORM_DEFAULT_VALUES,
        name: 'Cache fixture',
        key: 'fixture-key',
        models: 'gemini-fixture',
        base_url: 'https://cache.fixture.invalid',
        type: channelType,
        explicit_cache_upstream: true,
        explicit_cache_upstream_max_ttl_seconds: 1800,
        settings: JSON.stringify({ unrelated: 'retained' }),
      }
      expect(channelFormSchema.safeParse(values).success).toBe(true)
      const created = transformFormDataToCreatePayload(values).channel
      const updated = transformFormDataToUpdatePayload(values, 45)
      for (const payload of [created, updated]) {
        expect(JSON.parse(String(payload.settings))).toMatchObject({
          explicit_cache_upstream: true,
          explicit_cache_upstream_max_ttl_seconds: 1800,
          unrelated: 'retained',
        })
        expect(JSON.parse(String(payload.setting))).not.toHaveProperty(
          'explicit_cache_upstream'
        )
      }
      const defaults = transformChannelToFormDefaults(
        channelSchema.parse({
          ...updated,
          id: 45,
          status: 1,
          created_time: 0,
          test_time: 0,
          response_time: 0,
          balance_updated_time: 0,
          other: '',
        })
      )
      expect(defaults.explicit_cache_upstream).toBe(true)
      expect(defaults.explicit_cache_upstream_max_ttl_seconds).toBe(1800)
      const other = transformChannelToFormDefaults(
        channelSchema.parse({
          id: 46,
          name: 'Separate channel',
          type: channelType,
          settings: '{}',
          key: '',
          status: 1,
          created_time: 0,
          test_time: 0,
          response_time: 0,
          balance_updated_time: 0,
        })
      )
      expect(other.explicit_cache_upstream).toBe(false)
      expect(other.explicit_cache_upstream_max_ttl_seconds).toBe(0)
    }
  )

  test.each([-1, 86401, 1.5, Infinity])(
    'rejects invalid maximum lifetime %s before saving',
    (lifetime) => {
      const result = channelFormSchema.safeParse({
        ...CHANNEL_FORM_DEFAULT_VALUES,
        name: 'Cache fixture',
        key: 'fixture-key',
        models: 'gemini-fixture',
        type: CHANNEL_TYPE_NEW_API,
        base_url: 'https://cache.fixture.invalid',
        explicit_cache_upstream_max_ttl_seconds: lifetime,
      })
      expect(result.success).toBe(false)
    }
  )

  test('fields participate in advanced-section validation navigation', () => {
    expect(isAdvancedSettingsField('explicit_cache_upstream')).toBe(true)
    expect(
      isAdvancedSettingsField('explicit_cache_upstream_max_ttl_seconds')
    ).toBe(true)
  })
})
