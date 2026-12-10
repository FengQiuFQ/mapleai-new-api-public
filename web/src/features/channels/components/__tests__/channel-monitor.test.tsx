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
import { zodResolver } from '@hookform/resolvers/zod'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useForm } from 'react-hook-form'
import { expect, test, vi } from 'vitest'

import { Button } from '@/components/ui/button'
import { Form } from '@/components/ui/form'
import { Input } from '@/components/ui/input'

import {
  CHANNEL_FORM_DEFAULT_VALUES,
  channelFormSchema,
  transformChannelToFormDefaults,
  transformFormDataToCreatePayload,
  transformFormDataToUpdatePayload,
  type ChannelFormValues,
} from '../../lib/channel-form'
import { getChannelIdentificationModel } from '../../lib/channel-monitor'
import { channelSchema } from '../../types'
import { ChannelMonitorFields } from '../channel-monitor-fields'

vi.mock('../../hooks/use-channel-group-catalog', () => ({
  useChannelGroupCatalog: () => ({
    data: {
      data: {
        groups: [
          { value: 'claude-fixture', platform: 'anthropic' },
          { value: 'gpt-fixture', platform: 'openai' },
        ],
      },
    },
  }),
}))

function Harness(props: {
  models?: string
  group?: string[]
  disabled?: boolean
  onSave?: (values: ChannelFormValues) => void
}) {
  const form = useForm<ChannelFormValues>({
    resolver: zodResolver(channelFormSchema),
    defaultValues: {
      ...CHANNEL_FORM_DEFAULT_VALUES,
      name: 'Fixture',
      key: 'fixture-only',
      models: props.models ?? 'gpt-6.2-sol',
      group: props.group ?? ['gpt-fixture'],
    },
  })
  return (
    <Form {...form}>
      <form onSubmit={form.handleSubmit((values) => props.onSave?.(values))}>
        <Input aria-label='Models' {...form.register('models')} />
        <ChannelMonitorFields disabled={props.disabled ?? false} />
        <Button type='submit'>Save</Button>
      </form>
    </Form>
  )
}

test('administrator can disable GPT identification while keeping availability enabled and vice versa', async () => {
  const save = vi.fn()
  render(<Harness onSave={save} />)
  const availability = screen.getByRole('switch', {
    name: 'Active service monitoring',
  })
  const identification = screen.getByRole('switch', {
    name: 'Model identification',
  })
  expect(availability).toBeChecked()
  expect(identification).toBeChecked()
  fireEvent.click(identification)
  fireEvent.click(screen.getByRole('button', { name: 'Save' }))
  await waitFor(() =>
    expect(save).toHaveBeenLastCalledWith(
      expect.objectContaining({
        availability_probe_enabled: true,
        model_detection_enabled: false,
      })
    )
  )
  fireEvent.click(availability)
  fireEvent.click(identification)
  fireEvent.click(screen.getByRole('button', { name: 'Save' }))
  await waitFor(() =>
    expect(save).toHaveBeenLastCalledWith(
      expect.objectContaining({
        availability_probe_enabled: false,
        model_detection_enabled: true,
      })
    )
  )
})

test('non-GPT channels keep availability controls without model identification', () => {
  render(<Harness models='claude-sonnet,gemini-pro' />)
  expect(
    screen.getByRole('switch', { name: 'Active service monitoring' })
  ).toBeChecked()
  expect(
    screen.queryByRole('switch', {
      name: 'Model identification',
    })
  ).not.toBeInTheDocument()
})

test.each([1, 60, 1440])(
  'administrator can clear and type a %i minute identification interval',
  async (minutes) => {
    const user = userEvent.setup()
    const save = vi.fn()
    render(<Harness models='gpt-6.2-sol' onSave={save} />)
    const interval = screen.getByRole('spinbutton', {
      name: 'Model identification interval (minutes)',
    })
    expect(interval).toHaveValue(120)
    await user.clear(interval)
    expect(interval).toHaveValue(null)
    await user.type(interval, String(minutes))
    fireEvent.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(save).toHaveBeenLastCalledWith(
        expect.objectContaining({ model_detection_interval_minutes: minutes })
      )
    )
  }
)

test.each(['button', 'Enter'])(
  'saving an empty identification interval with %s uses the default cadence',
  async (submit) => {
    const user = userEvent.setup()
    const save = vi.fn<(values: ChannelFormValues) => void>()
    render(<Harness onSave={save} />)
    const interval = screen.getByRole('spinbutton', {
      name: 'Model identification interval (minutes)',
    })

    await user.clear(interval)
    expect(interval).toHaveValue(null)
    if (submit === 'Enter') {
      await user.keyboard('{Enter}')
    } else {
      await user.click(screen.getByRole('button', { name: 'Save' }))
    }

    await waitFor(() => expect(save).toHaveBeenCalledOnce())
    const payload = transformFormDataToUpdatePayload(save.mock.calls[0][0], 7)
    expect(JSON.parse(payload.settings ?? '{}')).toMatchObject({
      model_detection_interval_minutes: 120,
    })
  }
)

test.each([0, 1.5, 1441])(
  'an identification interval of %s is rejected',
  (minutes) => {
    const result = channelFormSchema.safeParse({
      ...CHANNEL_FORM_DEFAULT_VALUES,
      name: 'Fixture',
      key: 'fixture-only',
      model_detection_interval_minutes: minutes,
    })
    expect(result.success).toBe(false)
  }
)

test('locked channel settings disable both monitoring switches', () => {
  render(<Harness disabled />)
  expect(
    screen.getByRole('switch', { name: 'Active service monitoring' })
  ).toHaveAttribute('aria-disabled', 'true')
  expect(
    screen.getByRole('switch', { name: 'Model identification' })
  ).toHaveAttribute('aria-disabled', 'true')
})

test.each(['remove model', 'disable identification'])(
  'an invalid interval no longer blocks saving after %s',
  async (action) => {
    const save = vi.fn()
    render(<Harness onSave={save} />)
    fireEvent.change(
      screen.getByRole('spinbutton', {
        name: 'Model identification interval (minutes)',
      }),
      { target: { value: '2000' } }
    )
    if (action === 'remove model') {
      fireEvent.change(screen.getByRole('textbox', { name: 'Models' }), {
        target: { value: 'gpt-4o-mini' },
      })
    } else {
      fireEvent.click(
        screen.getByRole('switch', { name: 'Model identification' })
      )
    }
    fireEvent.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(save).toHaveBeenCalledWith(
        expect.objectContaining({ model_detection_interval_minutes: 120 })
      )
    )
  }
)

test('a valid custom interval is preserved when identification is disabled', async () => {
  const save = vi.fn()
  render(<Harness onSave={save} />)
  fireEvent.change(
    screen.getByRole('spinbutton', {
      name: 'Model identification interval (minutes)',
    }),
    { target: { value: '60' } }
  )
  fireEvent.click(screen.getByRole('switch', { name: 'Model identification' }))
  fireEvent.click(screen.getByRole('button', { name: 'Save' }))
  await waitFor(() =>
    expect(save).toHaveBeenCalledWith(
      expect.objectContaining({ model_detection_interval_minutes: 60 })
    )
  )
})

test.each([
  ['claude-sonnet,gpt-6.2-sol', 'claude-sonnet', 'gpt-6.2-sol'],
  ['gpt-4o-mini', 'gpt-4o', undefined],
  ['o4-mini', '', undefined],
  ['codex-mini-latest', '', undefined],
  ['openai/gpt-6.1-astra', '', 'openai/gpt-6.1-astra'],
  ['private-gpt-alias,gpt-image-1,whisper-1', '', undefined],
  ['codex-auto-review,gpt-image-1', '', undefined],
] as const)(
  'identification selection for %s matches GPT-only server policy',
  (models, _testModel, expected) => {
    expect(getChannelIdentificationModel({ models })).toBe(expected)
  }
)

test('a Claude category with a mixed model list does not offer GPT identification', () => {
  render(
    <Harness
      group={['claude-fixture']}
      models='claude-sonnet,openai/gpt-oss-120b'
    />
  )
  expect(
    screen.queryByRole('switch', {
      name: 'Model identification',
    })
  ).not.toBeInTheDocument()
  expect(
    screen.getByRole('switch', { name: 'Active service monitoring' })
  ).toBeChecked()
})

test('monitor switches round-trip through create and update settings without removing other settings', () => {
  const form = channelFormSchema.parse({
    ...CHANNEL_FORM_DEFAULT_VALUES,
    name: 'Fixture',
    key: 'fixture-only',
    models: 'gpt-4o-mini',
    availability_probe_enabled: false,
    model_detection_enabled: false,
    model_detection_interval_minutes: 60,
    settings: '{"custom_option":true}',
  })
  const payload = transformFormDataToCreatePayload(form).channel
  expect(JSON.parse(payload.settings ?? '{}')).toMatchObject({
    availability_probe_enabled: false,
    model_detection_enabled: false,
    custom_option: true,
    model_detection_interval_minutes: 60,
  })
  const channel = channelSchema.parse({
    ...payload,
    id: 7,
    status: 1,
    created_time: 1,
    test_time: 0,
    response_time: 0,
    balance_updated_time: 0,
    other: '',
    remark: '',
  })
  const defaults = transformChannelToFormDefaults(channel)
  expect(defaults).toMatchObject({
    availability_probe_enabled: false,
    model_detection_enabled: false,
    model_detection_interval_minutes: 60,
  })
  const update = transformFormDataToUpdatePayload(
    { ...defaults, model_detection_enabled: true },
    7
  )
  expect(JSON.parse(update.settings ?? '{}')).toMatchObject({
    availability_probe_enabled: false,
    model_detection_enabled: true,
    custom_option: true,
    model_detection_interval_minutes: 60,
  })
  expect(
    transformChannelToFormDefaults({ ...channel, settings: '{}' })
  ).toMatchObject({
    availability_probe_enabled: true,
    model_detection_enabled: true,
  })
})
