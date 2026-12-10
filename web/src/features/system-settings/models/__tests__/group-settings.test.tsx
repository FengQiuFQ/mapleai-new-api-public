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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  fireEvent,
  render,
  screen,
  within,
  waitFor,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { useForm } from 'react-hook-form'
import { afterEach, assert, describe, expect, it, vi } from 'vitest'
import { z } from 'zod'

import type { ChannelGroupDisplay } from '@/features/channels/lib/channel-groups'

import { SettingsPageProvider } from '../../components/settings-page-context'
import { positiveIntegerSchema } from '../../utils/numeric-field'
import { GroupRatioForm } from '../group-ratio-form'

const defaults = {
  GroupRatio: '{"default":1,"vip":0.8}',
  TopupGroupRatio: '{"vip":1.2}',
  UserUsableGroups: '{"default":"Standard access","vip":"Premium access"}',
  GroupGroupRatio: '{}',
  AutoGroups: '["default","vip"]',
  MaxTokenAutoGroups: 5,
  DefaultUseAutoGroup: false,
  GroupSpecialUsableGroup: '{}',
}

const schema = z.object({
  GroupRatio: z.string(),
  TopupGroupRatio: z.string(),
  UserUsableGroups: z.string(),
  GroupGroupRatio: z.string(),
  AutoGroups: z.string(),
  MaxTokenAutoGroups: positiveIntegerSchema('Enter a positive integer'),
  DefaultUseAutoGroup: z.boolean(),
  GroupSpecialUsableGroup: z.string(),
})

let queryClient: QueryClient | undefined
afterEach(() => queryClient?.clear())

function Fixture(props: {
  onSave?: (values: typeof defaults) => Promise<void>
  initial?: Partial<typeof defaults>
  isSaving?: boolean
  groupCatalog?: readonly ChannelGroupDisplay[]
}) {
  const [client] = useState(() => {
    queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    return queryClient
  })
  const [actions, setActions] = useState<HTMLDivElement | null>(null)
  const form = useForm({
    defaultValues: { ...defaults, ...props.initial },
    resolver: zodResolver(schema),
  })
  return (
    <QueryClientProvider client={client}>
      <SettingsPageProvider actionsContainer={actions}>
        <div ref={setActions} />
        <GroupRatioForm
          form={form}
          onSave={props.onSave ?? (async () => {})}
          isSaving={props.isSaving ?? false}
          groupCatalog={props.groupCatalog}
        />
      </SettingsPageProvider>
    </QueryClientProvider>
  )
}

describe('group settings workspace', () => {
  it('keeps a new routing draft editable after a visible save failure and locks it only after a successful retry', async () => {
    const user = userEvent.setup()
    const onSave = vi
      .fn(async (_values: typeof defaults) => {})
      .mockRejectedValueOnce(new Error('Failed to update setting'))
    render(<Fixture onSave={onSave} />)
    await user.click(screen.getByRole('button', { name: 'Add group' }))
    const draftName = screen.getByDisplayValue('group_1')
    await user.clear(draftName)
    await user.type(draftName, 'draft-route')
    await user.click(
      screen.getByRole('button', { name: 'Save group settings' })
    )

    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Failed to update setting'
    )
    expect(screen.getByDisplayValue('draft-route')).not.toHaveAttribute(
      'readonly'
    )
    await user.clear(draftName)
    await user.type(draftName, 'retried-route')
    await user.click(
      screen.getByRole('button', { name: 'Save group settings' })
    )
    await waitFor(() =>
      expect(screen.getByDisplayValue('retried-route')).toHaveAttribute(
        'readonly'
      )
    )
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    expect(onSave).toHaveBeenCalledTimes(2)
    expect(JSON.parse(onSave.mock.calls[1][0].GroupRatio)).toEqual({
      'retried-route': 1,
      default: 1,
      vip: 0.8,
    })
  })

  it('locks saved routing identifiers without a catalog and locks new identifiers after saving', async () => {
    const user = userEvent.setup()
    const onSave = vi.fn(async (_values: typeof defaults) => {})
    render(<Fixture onSave={onSave} />)
    const savedName = screen.getAllByRole('textbox', { name: 'Group name' })[0]
    expect(savedName).toHaveAttribute('readonly')
    await user.type(savedName, 'Renamed')
    expect(savedName).toHaveValue('default')

    await user.click(screen.getByRole('button', { name: 'Add group' }))
    const draftName = screen.getByDisplayValue('group_1')
    expect(draftName).not.toHaveAttribute('readonly')
    await user.clear(draftName)
    await user.type(draftName, 'new-route')
    await user.click(
      screen.getByRole('button', { name: 'Save group settings' })
    )
    await waitFor(() =>
      expect(screen.getByDisplayValue('new-route')).toHaveAttribute('readonly')
    )
    expect(JSON.parse(onSave.mock.calls[0][0].GroupRatio)).toEqual({
      'new-route': 1,
      default: 1,
      vip: 0.8,
    })
  })

  it('uses public names and descriptions throughout group settings while keeping case-sensitive routing keys', async () => {
    const user = userEvent.setup()
    const onSave = vi.fn(async (_values: typeof defaults) => {})
    const catalog: ChannelGroupDisplay[] = [
      {
        value: 'codex',
        label: 'Codex Pro',
        description: 'Public pro access\nPriority pool',
        platform: 'openai',
        order: 0,
        hidden: false,
        selectable: true,
      },
      {
        value: 'Codex',
        label: 'Codex Enterprise',
        description: 'Public enterprise access',
        platform: 'openai',
        order: 1,
        hidden: false,
        selectable: true,
      },
    ]
    render(
      <Fixture
        onSave={onSave}
        groupCatalog={catalog}
        initial={{
          GroupRatio: '{"codex":0.24,"Codex":0.32}',
          TopupGroupRatio: '{}',
          UserUsableGroups:
            '{"codex":"Legacy pro text","Codex":"Legacy enterprise text"}',
          GroupGroupRatio: '{"vip":{"codex":0.2}}',
          AutoGroups: '["codex","Codex"]',
          GroupSpecialUsableGroup: '{"vip":{"+:codex":"VIP route"}}',
        }}
      />
    )

    const pricing = screen.getByRole('table', { name: 'Pricing groups' })
    expect(within(pricing).getByDisplayValue('Codex Pro')).toHaveAttribute(
      'readonly'
    )
    expect(
      within(pricing).getByDisplayValue('Codex Enterprise')
    ).toHaveAttribute('readonly')
    expect(
      within(pricing).getByText('Public pro access Priority pool')
    ).toBeVisible()
    expect(screen.queryByText('Legacy pro text')).not.toBeInTheDocument()
    const row = within(pricing).getByDisplayValue('Codex Pro').closest('tr')
    assert(row)
    fireEvent.change(within(row).getByRole('spinbutton', { name: 'Ratio' }), {
      target: { value: '0.15' },
    })

    await user.click(within(row).getByRole('button', { name: 'Details' }))
    const detail = screen.getByRole('dialog')
    expect(
      within(detail).getByRole('heading', { name: 'Group details: Codex Pro' })
    ).toBeVisible()
    expect(
      within(detail).getByText('Public pro access Priority pool')
    ).toBeVisible()
    await user.click(within(detail).getByRole('button', { name: 'Close' }))

    await user.click(screen.getByRole('tab', { name: 'Special ratio rules' }))
    await user.click(screen.getByRole('button', { name: 'Rules for vip' }))
    expect(
      within(screen.getByRole('table')).getByText('Codex Pro')
    ).toBeVisible()
    await user.click(screen.getByRole('button', { name: 'Add ratio override' }))
    const override = screen.getByRole('dialog')
    await user.click(
      within(override).getByRole('combobox', { name: 'Select a group' })
    )
    await user.click(screen.getByRole('option', { name: 'Codex Enterprise' }))
    expect(
      within(override).getByRole('combobox', { name: 'Select a group' })
    ).toHaveValue('Codex Enterprise')
    fireEvent.change(within(override).getByPlaceholderText('0.32'), {
      target: { value: '0.3' },
    })
    await user.click(within(override).getByRole('button', { name: 'Add' }))

    await user.click(screen.getByRole('tab', { name: 'Group visibility' }))
    expect(screen.getByRole('combobox', { name: 'Group name' })).toHaveValue(
      'Codex Pro'
    )
    await user.click(screen.getByRole('tab', { name: 'Auto group order' }))
    const list = screen.getByRole('list', { name: 'Auto group order' })
    expect(within(list).getAllByRole('listitem')[0]).toHaveTextContent(
      'Codex Pro'
    )
    await user.click(
      screen.getByRole('button', { name: 'Move Codex Enterprise up' })
    )
    expect(within(list).getAllByRole('listitem')[0]).toHaveTextContent(
      'Codex Enterprise'
    )
    await user.click(
      screen.getByRole('button', { name: 'Save group settings' })
    )
    await waitFor(() => expect(onSave).toHaveBeenCalled())
    const saved = onSave.mock.calls[0][0]
    expect(JSON.parse(saved.GroupRatio)).toEqual({ codex: 0.15, Codex: 0.32 })
    expect(JSON.parse(saved.GroupGroupRatio)).toEqual({
      vip: { codex: 0.2, Codex: 0.3 },
    })
    expect(JSON.parse(saved.AutoGroups)).toEqual(['Codex', 'codex'])
    expect(JSON.parse(saved.UserUsableGroups)).toEqual({
      codex: 'Legacy pro text',
      Codex: 'Legacy enterprise text',
    })
  })

  it('keeps automatic routing and unpriced selectable entries out of synthesized base prices', async () => {
    const user = userEvent.setup()
    const onSave = vi.fn(async (_values: typeof defaults) => {})
    render(
      <Fixture
        onSave={onSave}
        initial={{
          UserUsableGroups:
            '{"default":"Standard access","vip":"Premium access","auto":"Automatic routing","legacy":"Legacy access"}',
        }}
      />
    )
    expect(screen.queryByDisplayValue('auto')).not.toBeInTheDocument()
    const legacy = screen.getByDisplayValue('legacy').closest('tr')
    assert(legacy)
    expect(
      within(legacy).getByRole('spinbutton', { name: 'Ratio' })
    ).toHaveValue(null)
    fireEvent.change(screen.getAllByRole('spinbutton', { name: 'Ratio' })[0], {
      target: { value: '0.15' },
    })
    await user.click(
      screen.getByRole('button', { name: 'Save group settings' })
    )
    await waitFor(() => expect(onSave).toHaveBeenCalled())
    const saved = onSave.mock.calls[0][0]
    expect(JSON.parse(saved.GroupRatio)).toEqual({ default: 0.15, vip: 0.8 })
    expect(JSON.parse(saved.UserUsableGroups)).toMatchObject({
      auto: 'Automatic routing',
      legacy: 'Legacy access',
    })
  })

  it('filters by description and clears search without discarding edits', async () => {
    const user = userEvent.setup()
    render(<Fixture />)
    const search = screen.getByRole('textbox', {
      name: 'Search groups by name or description',
    })
    await user.type(search, 'PREMIUM')
    expect(screen.getAllByRole('textbox', { name: 'Group name' })).toHaveLength(
      1
    )
    expect(screen.getByRole('textbox', { name: 'Group name' })).toHaveValue(
      'vip'
    )
    await user.clear(screen.getByRole('spinbutton', { name: 'Ratio' }))
    await user.type(screen.getByRole('spinbutton', { name: 'Ratio' }), '0.6')
    await user.click(screen.getByRole('button', { name: 'Clear search' }))
    expect(screen.getAllByRole('textbox', { name: 'Group name' })).toHaveLength(
      2
    )
    expect(screen.getAllByRole('spinbutton', { name: 'Ratio' })[1]).toHaveValue(
      0.6
    )
    await user.type(search, 'missing')
    expect(screen.getByText('No results found')).toBeVisible()
    await user.click(screen.getByRole('button', { name: 'Add group' }))
    expect(search).toHaveValue('')
    expect(
      screen
        .getAllByRole<HTMLInputElement>('textbox', { name: 'Group name' })
        .map((input) => input.value)
    ).toEqual(['group_1', 'default', 'vip'])
    expect(screen.getAllByRole('spinbutton', { name: 'Ratio' })[2]).toHaveValue(
      0.6
    )
  })

  it('prepends consecutive new groups and saves them without changing existing settings', async () => {
    const user = userEvent.setup()
    const onSave = vi.fn(async (_values: typeof defaults) => {})
    render(<Fixture onSave={onSave} />)

    await user.click(screen.getByRole('button', { name: 'Add group' }))
    await user.click(screen.getByRole('button', { name: 'Add group' }))
    expect(
      screen
        .getAllByRole<HTMLInputElement>('textbox', { name: 'Group name' })
        .map((input) => input.value)
    ).toEqual(['group_2', 'group_1', 'default', 'vip'])

    await user.click(
      screen.getByRole('button', { name: 'Save group settings' })
    )
    await waitFor(() => expect(onSave).toHaveBeenCalled())
    const saved = onSave.mock.calls[0][0]
    expect(JSON.parse(saved.GroupRatio)).toEqual({
      group_2: 1,
      group_1: 1,
      default: 1,
      vip: 0.8,
    })
    expect(JSON.parse(saved.UserUsableGroups)).toEqual({
      group_2: '',
      group_1: '',
      default: 'Standard access',
      vip: 'Premium access',
    })
    expect(JSON.parse(saved.TopupGroupRatio)).toEqual({ vip: 1.2 })
    expect(saved.AutoGroups).toBe(defaults.AutoGroups)
  })

  it('keeps unfinished visibility rules while switching sections and supports keyboard tabs', async () => {
    const user = userEvent.setup()
    render(
      <Fixture
        initial={{
          GroupSpecialUsableGroup: '{"vip":{"+:default":"Standard"}}',
        }}
      />
    )
    const pricing = screen.getByRole('tab', { name: 'Pricing groups' })
    pricing.focus()
    await user.keyboard('{ArrowRight}{Enter}')
    expect(
      screen.getByRole('tab', { name: 'Special ratio rules' })
    ).toHaveAttribute('aria-selected', 'true')
    expect(
      screen.queryByRole('table', { name: 'Pricing groups' })
    ).not.toBeInTheDocument()
    await user.click(screen.getByRole('tab', { name: 'Group visibility' }))
    await user.click(screen.getByRole('button', { name: 'Add rule' }))
    expect(
      screen.getAllByRole('combobox', { name: 'Group name' })
    ).toHaveLength(2)
    await user.click(pricing)
    await user.click(screen.getByRole('tab', { name: 'Group visibility' }))
    expect(
      screen.getAllByRole('combobox', { name: 'Group name' })
    ).toHaveLength(2)
    const toggle = screen.getByRole('button', { name: 'Rules for vip' })
    await user.click(toggle)
    expect(toggle).toHaveAttribute('aria-expanded', 'false')
    await user.click(screen.getByRole('button', { name: 'Add rule' }))
    expect(toggle).toHaveAttribute('aria-expanded', 'true')
  })

  it('reorders and removes auto groups with named controls and saves across sections', async () => {
    const user = userEvent.setup()
    const onSave = vi.fn(async (_values: typeof defaults) => {})
    render(<Fixture onSave={onSave} />)
    await user.click(screen.getByRole('tab', { name: 'Auto group order' }))
    const list = screen.getByRole('list', { name: 'Auto group order' })
    expect(
      screen.getByRole('button', { name: 'Move default up' })
    ).toBeDisabled()
    expect(screen.getByRole('button', { name: 'Move vip down' })).toBeDisabled()
    await user.click(screen.getByRole('button', { name: 'Move vip up' }))
    expect(within(list).getAllByRole('listitem')[0]).toHaveTextContent('vip')
    await user.click(
      screen.getByRole('switch', { name: 'Default to auto groups' })
    )
    await user.click(screen.getByRole('button', { name: 'Remove default' }))
    expect(screen.getByRole('button', { name: 'Move vip up' })).toBeDisabled()
    expect(screen.getByRole('button', { name: 'Move vip down' })).toBeDisabled()
    await user.click(screen.getByRole('tab', { name: 'Pricing groups' }))
    await user.click(
      screen.getByRole('button', { name: 'Save group settings' })
    )
    await waitFor(() => expect(onSave).toHaveBeenCalled())
    expect(onSave.mock.calls[0]?.[0]).toEqual(
      expect.objectContaining({
        AutoGroups: '[\n  "vip"\n]',
        DefaultUseAutoGroup: true,
      })
    )
  })

  it('reorders from the drag handle with arrow keys, preserves unknown groups and saves the new order', async () => {
    const user = userEvent.setup()
    const onSave = vi.fn(async (_values: typeof defaults) => {})
    render(
      <Fixture
        onSave={onSave}
        initial={{
          AutoGroups: '["default","vip","retired"]',
          MaxTokenAutoGroups: 1,
        }}
      />
    )
    await user.click(screen.getByRole('tab', { name: 'Auto group order' }))
    const list = screen.getByRole('list', { name: 'Auto group order' })
    const handle = screen.getByRole('button', {
      name: 'Drag default to reorder',
    })
    handle.focus()
    await user.keyboard('{ArrowUp}')
    expect(within(list).getAllByRole('listitem')[0]).toHaveTextContent(
      'default'
    )
    await user.keyboard('{ArrowDown}{ArrowDown}{ArrowDown}')
    expect(within(list).getAllByRole('listitem')[2]).toHaveTextContent(
      'default'
    )
    expect(handle).toHaveFocus()
    await user.keyboard('{ArrowUp}')
    expect(within(list).getAllByRole('listitem')[1]).toHaveTextContent(
      'default'
    )
    expect(screen.getByText('Not in pricing table')).toBeVisible()
    await user.click(screen.getByRole('tab', { name: 'Pricing groups' }))
    await user.click(
      screen.getByRole('button', { name: 'Save group settings' })
    )
    await waitFor(() => expect(onSave).toHaveBeenCalled())
    expect(JSON.parse(onSave.mock.calls[0][0].AutoGroups)).toEqual([
      'vip',
      'default',
      'retired',
    ])
  })

  it('keeps a single auto group unchanged when using its drag handle keyboard controls', async () => {
    const user = userEvent.setup()
    render(<Fixture initial={{ AutoGroups: '["default"]' }} />)
    await user.click(screen.getByRole('tab', { name: 'Auto group order' }))
    const handle = screen.getByRole('button', {
      name: 'Drag default to reorder',
    })
    handle.focus()
    await user.keyboard('{ArrowUp}{ArrowDown}')
    const list = screen.getByRole('list', { name: 'Auto group order' })
    expect(within(list).getAllByRole('listitem')).toHaveLength(1)
    expect(within(list).getByRole('listitem')).toHaveTextContent('default')
    expect(handle).toHaveFocus()
    expect(
      screen.getByRole('button', { name: 'Move default up' })
    ).toBeDisabled()
    expect(
      screen.getByRole('button', { name: 'Move default down' })
    ).toBeDisabled()
  })

  it('opens the auto section and focuses its invalid limit when saving from another section', async () => {
    const user = userEvent.setup()
    const onSave = vi.fn(async (_values: typeof defaults) => {})
    render(<Fixture onSave={onSave} />)
    await user.click(screen.getByRole('tab', { name: 'Auto group order' }))
    fireEvent.change(
      screen.getByRole('spinbutton', {
        name: 'Maximum custom groups per token',
      }),
      { target: { value: '0' } }
    )
    await user.click(screen.getByRole('tab', { name: 'Pricing groups' }))
    await user.click(
      screen.getByRole('button', { name: 'Save group settings' })
    )
    await waitFor(() =>
      expect(
        screen.getByRole('tab', { name: 'Auto group order' })
      ).toHaveAttribute('aria-selected', 'true')
    )
    const input = screen.getByRole('spinbutton', {
      name: 'Maximum custom groups per token',
    })
    expect(input).toHaveAttribute('aria-invalid', 'true')
    await waitFor(() => expect(input).toHaveFocus())
    expect(screen.getByText('Enter a positive integer')).toBeVisible()
    expect(onSave).not.toHaveBeenCalled()
  })

  it('shows empty state guidance and disables save during a pending request', async () => {
    const user = userEvent.setup()
    render(
      <Fixture
        isSaving
        initial={{
          GroupRatio: '{}',
          TopupGroupRatio: '{}',
          UserUsableGroups: '{}',
          AutoGroups: '[]',
        }}
      />
    )
    expect(
      screen.getByText('No groups yet. Add a group to get started.')
    ).toBeVisible()
    expect(screen.getByRole('button', { name: 'Saving...' })).toBeDisabled()
    await user.click(screen.getByRole('tab', { name: 'Special ratio rules' }))
    expect(
      screen.getByText('Base group ratios apply until you add an override.')
    ).toBeVisible()
    await user.click(screen.getByRole('tab', { name: 'Auto group order' }))
    expect(
      screen.getByText('All usable groups are included automatically.')
    ).toBeVisible()
  })

  it('preserves pricing edits when switching between visual and JSON editors', async () => {
    const user = userEvent.setup()
    render(<Fixture />)
    await user.clear(
      screen.getAllByRole('textbox', { name: 'Group description' })[1]
    )
    await user.type(
      screen.getAllByRole('textbox', { name: 'Group description' })[1],
      'Updated description'
    )
    await user.click(screen.getByRole('button', { name: 'Switch to JSON' }))
    await user.click(screen.getByRole('button', { name: 'Switch to Visual' }))
    expect(
      screen.getAllByRole('textbox', { name: 'Group description' })[1]
    ).toHaveValue('Updated description')
  })
})
