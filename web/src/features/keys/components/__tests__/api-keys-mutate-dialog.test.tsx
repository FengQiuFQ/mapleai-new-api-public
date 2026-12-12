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
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import { afterEach, describe, expect, test, vi } from 'vitest'

import type { ApiKey } from '../../types'

const { createInstance } = await import('i18next')
const { I18nextProvider, initReactI18next } = await import('react-i18next')
const { QueryClient, QueryClientProvider } =
  await import('@tanstack/react-query')
const { api } = await import('@/lib/api')
const { ApiKeysProvider } = await import('../api-keys-provider')
const { ApiKeysMutateDialog } = await import('../api-keys-mutate-dialog')

const i18n = createInstance()
await i18n.use(initReactI18next).init({
  lng: 'en',
  resources: { en: { translation: {} } },
})

type ApiMethod = (url: string, data?: unknown) => Promise<{ data: unknown }>
type MockableApi = {
  get: ApiMethod
  post: ApiMethod
}

const apiClient = api as unknown as MockableApi
const originalGet = apiClient.get
const originalPost = apiClient.post
let activeClient: InstanceType<typeof QueryClient> | null = null

const GROUPS = {
  auto: { desc: 'Automatic routing', ratio: 'auto' },
  default: { desc: 'Standard access', ratio: 1 },
  vip: { desc: 'Priority access', ratio: 2 },
}

function buildStoredKey(overrides: Partial<ApiKey> = {}): ApiKey {
  return {
    id: 1,
    name: 'expiring',
    key: '',
    status: 1,
    remain_quota: 0,
    used_quota: 0,
    unlimited_quota: true,
    expired_time: -1,
    created_time: 1,
    accessed_time: 0,
    group: 'default',
    auto_groups: [],
    cross_group_retry: false,
    model_limits_enabled: false,
    model_limits: '',
    allow_ips: '',
    allow_user_quota_query: true,
    ...overrides,
  }
}

function installApiFixtures(
  createdPayloads: Array<Record<string, unknown>>,
  groupFixtures: Record<
    string,
    {
      desc: string
      ratio: number | string
      original_ratio?: number
      platform?: string
      label?: string
      order?: number
      hidden?: boolean
      free_fast_enabled?: boolean
      free_fast_start_time?: string
      free_fast_end_time?: string
    }
  > = GROUPS
) {
  apiClient.get = async (url) => {
    switch (url) {
      case '/api/status':
        return { data: { data: { default_use_auto_group: true } } }
      case '/api/user/models':
        return { data: { success: true, data: [] } }
      case '/api/user/self/groups':
        return { data: { success: true, data: groupFixtures } }
      case '/api/token/auto-groups':
        return {
          data: {
            success: true,
            data: { groups: ['vip', 'default'], max_count: 3 },
          },
        }
      case '/api/token/verification':
        return {
          data: {
            success: true,
            data: {
              mode: 'auto',
              version: 0,
              required: false,
              configurable: false,
              factors: {
                password: false,
                two_fa: false,
                passkey: false,
                two_fa_locked: false,
              },
            },
          },
        }
      default:
        throw new Error(`Unexpected GET ${url}`)
    }
  }
  apiClient.post = async (url, data) => {
    if (url === '/api/token/prepare-create') {
      return {
        data: {
          success: true,
          data: {
            state: { required: false },
            operation: { scope: 'token.create', context: {} },
          },
        },
      }
    }
    expect(url).toBe('/api/token/')
    const payload =
      typeof data === 'string'
        ? JSON.parse(data)
        : (data as Record<string, unknown>)
    createdPayloads.push(payload)
    return {
      data: {
        success: true,
        data: buildStoredKey({
          id: createdPayloads.length,
          name: String(payload.name),
          key: 'fixture_generated_secret_123456789',
        }),
      },
    }
  }
}

function newQueryClient() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  activeClient = queryClient
  return queryClient
}

function renderDialog(currentRow?: ApiKey) {
  const queryClient = newQueryClient()
  const close = vi.fn()
  const tree = (row: ApiKey | undefined, open: boolean) => (
    <QueryClientProvider client={queryClient}>
      <I18nextProvider i18n={i18n}>
        <ApiKeysProvider>
          <ApiKeysMutateDialog
            open={open}
            currentRow={row}
            onOpenChange={close}
          />
        </ApiKeysProvider>
      </I18nextProvider>
    </QueryClientProvider>
  )
  const view = render(tree(currentRow, true))
  return { close, view, tree }
}

async function renderCreateDialog(expandAdvanced = true) {
  renderDialog()
  await waitFor(
    () => expect(screen.getByRole('button', { name: 'Create' })).toBeEnabled(),
    { timeout: 1500 }
  )
  if (expandAdvanced) {
    fireEvent.click(screen.getByRole('button', { name: /More settings/ }))
  }
}

async function renderEditDialog(storedKey: ApiKey) {
  const getFixture = apiClient.get
  vi.spyOn(apiClient, 'get').mockImplementation((url) =>
    url === `/api/token/${storedKey.id}`
      ? Promise.resolve({ data: { success: true, data: storedKey } })
      : getFixture(url)
  )
  const put = vi
    .spyOn(api, 'put')
    .mockResolvedValue({ data: { success: true } })
  renderDialog(storedKey)
  await waitFor(() =>
    expect(screen.getByRole('button', { name: 'Save changes' })).toBeEnabled()
  )
  return { put }
}

function getControlByLabel(labelText: 'Name' | 'Quantity'): HTMLInputElement
function getControlByLabel(labelText: 'Group'): HTMLButtonElement
function getControlByLabel(labelText: 'Auto group order'): HTMLElement
function getControlByLabel(labelText: string): HTMLElement {
  const label = [...document.querySelectorAll<HTMLLabelElement>('label')].find(
    (candidate) => candidate.textContent?.trim() === labelText
  )
  if (!label) {
    throw new Error(`Expected label "${labelText}"`)
  }

  const control =
    label.control ??
    label
      .closest('[data-slot="form-item"]')
      ?.querySelector<HTMLElement>(
        '[data-slot="form-control"], input, textarea, button[role="combobox"], [role="group"]'
      )
  if (!control) {
    throw new Error(`Expected control for label "${labelText}"`)
  }
  return control
}

function changeInput(input: HTMLInputElement, value: string): void {
  fireEvent.input(input, { target: { value } })
}

function selectComboboxOption(
  trigger: HTMLButtonElement,
  optionDescription: string
): void {
  fireEvent.click(trigger)
  const option = [
    ...document.querySelectorAll<HTMLElement>('[data-slot="command-item"]'),
  ].find((candidate) => candidate.textContent?.includes(optionDescription))
  if (!option) {
    throw new Error(`Expected option containing "${optionDescription}"`)
  }
  fireEvent.click(option)
}

/** Seconds since the epoch of a UTC wall-clock time. */
function utcSeconds(iso: string): number {
  return Date.parse(iso) / 1000
}

afterEach(() => {
  apiClient.get = originalGet
  apiClient.post = originalPost
  vi.restoreAllMocks()
  vi.useRealTimers()
  localStorage.clear()
  activeClient?.clear()
  activeClient = null
})

describe('API key dialog Auto group integration', () => {
  test('recovers an unknown creation with the same body after a failed prepare', async () => {
    installApiFixtures([])
    const fixture = apiClient.post
    const bodies: string[] = []
    let prepareCalls = 0
    apiClient.post = async (url, data) => {
      if (url === '/api/token/prepare-create' && ++prepareCalls === 2) {
        throw new Error('Preparation interrupted')
      }
      if (url === '/api/token/') {
        bodies.push(String(data))
        if (bodies.length === 1) throw new Error('Response interrupted')
        return {
          data: {
            success: true,
            data: buildStoredKey({
              name: 'recover',
              key: 'masked********1234',
              created_from_replay: true,
            }),
          },
        }
      }
      return fixture(url, data)
    }
    await renderCreateDialog(false)
    changeInput(getControlByLabel('Name'), 'recover')
    fireEvent.click(screen.getByRole('button', { name: 'Create' }))
    await waitFor(() =>
      expect(
        screen.getByRole('button', { name: 'Resume creation' })
      ).toBeEnabled()
    )
    fireEvent.click(screen.getByRole('button', { name: 'Resume creation' }))
    await waitFor(() => expect(prepareCalls).toBe(2))
    await waitFor(() =>
      expect(
        screen.getByRole('button', { name: 'Resume creation' })
      ).toBeEnabled()
    )
    fireEvent.click(screen.getByRole('button', { name: 'Resume creation' }))
    await waitFor(() => expect(bodies).toHaveLength(2))
    expect(bodies[1]).toBe(bodies[0])
    expect(JSON.parse(bodies[0]).request_id).toMatch(/^[0-9a-f-]{36}$/)
    expect(
      await screen.findByText(
        'Creation was recovered. Rotate this key to receive a new secret.'
      )
    ).toBeVisible()
    expect(screen.queryByDisplayValue('sk-masked********1234')).toBeNull()
  })

  test('lets a known rejected creation be corrected and uses a new request ID', async () => {
    const payloads: Array<Record<string, unknown>> = []
    installApiFixtures(payloads)
    const fixture = apiClient.post
    const bodies: string[] = []
    apiClient.post = async (url, data) => {
      if (url === '/api/token/') {
        bodies.push(String(data))
        if (bodies.length === 1) {
          return {
            data: { success: false, message: 'The custom key is too weak' },
          }
        }
      }
      return fixture(url, data)
    }
    await renderCreateDialog(false)
    changeInput(getControlByLabel('Name'), 'rejected')
    fireEvent.click(screen.getByRole('button', { name: 'Create' }))
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Create' })).toBeEnabled()
    )
    changeInput(getControlByLabel('Name'), 'corrected')
    fireEvent.click(screen.getByRole('button', { name: 'Create' }))
    await waitFor(() => expect(bodies).toHaveLength(2))
    expect(JSON.parse(bodies[1]).request_id).not.toBe(
      JSON.parse(bodies[0]).request_id
    )
    expect(payloads[0].name).toBe('corrected')
  })

  test('inherits the root Auto order and sends an empty override for every batch-created key', async () => {
    const createdPayloads: Array<Record<string, unknown>> = []
    installApiFixtures(createdPayloads)
    await renderCreateDialog()

    expect(getControlByLabel('Group')).toHaveTextContent('Auto')
    expect(
      screen.getByText('Using the complete global Auto order (2 groups)')
    ).toBeInTheDocument()
    expect(
      [
        ...document.querySelectorAll('[data-slot="global-auto-order-name"]'),
      ].map((item) => item.textContent)
    ).toEqual(['vip', 'default'])
    expect(
      screen.getByRole('button', { name: 'Restore global Auto' })
    ).toBeDisabled()

    changeInput(getControlByLabel('Name'), 'batch')
    changeInput(getControlByLabel('Quantity'), '2')
    fireEvent.click(screen.getByRole('button', { name: 'Create' }))
    await waitFor(() => expect(createdPayloads).toHaveLength(2))

    expect(createdPayloads[0]?.name).toBe('batch')
    for (const payload of createdPayloads) {
      expect(payload.group).toBe('auto')
      expect(payload.auto_groups).toEqual([])
      expect(payload.cross_group_retry).toBe(true)
    }
  })

  test('preserves an unsaved custom order and mode after Auto to ordinary to Auto changes', async () => {
    const createdPayloads: Array<Record<string, unknown>> = []
    installApiFixtures(createdPayloads)
    await renderCreateDialog()

    const addGroupTrigger = getControlByLabel(
      'Auto group order'
    ).querySelector<HTMLButtonElement>('button[role="combobox"]')
    if (!addGroupTrigger) {
      throw new Error('Expected Auto group order combobox')
    }
    selectComboboxOption(addGroupTrigger, 'Priority access')
    expect(screen.getByRole('button', { name: 'Remove vip' })).toBeVisible()
    expect(screen.getByText('1 / 3 groups selected')).toBeInTheDocument()

    const groupTrigger = getControlByLabel('Group')
    selectComboboxOption(groupTrigger, 'Standard access')
    expect(screen.queryByRole('button', { name: 'Remove vip' })).toBeNull()
    selectComboboxOption(groupTrigger, 'Automatic routing')

    expect(screen.getByRole('button', { name: 'Remove vip' })).toBeVisible()
    expect(screen.getByText('1 / 3 groups selected')).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: 'Restore global Auto' })
    ).toBeEnabled()

    changeInput(getControlByLabel('Name'), 'custom')
    fireEvent.click(screen.getByRole('button', { name: 'Create' }))
    await waitFor(() => expect(createdPayloads).toHaveLength(1))
    expect(createdPayloads[0]?.auto_groups).toEqual(['vip'])
  })
})

describe('API key expiry presets', () => {
  test('sets the expiry 30 days from now with the 30 days preset', async () => {
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date('2026-06-01T10:00:00Z'))
    const payloads: Array<Record<string, unknown>> = []
    installApiFixtures(payloads)
    await renderCreateDialog()

    changeInput(getControlByLabel('Name'), 'thirty-days')
    fireEvent.click(screen.getByRole('button', { name: '30 days' }))
    expect(screen.getByRole('button', { name: '30 days' })).toHaveAttribute(
      'aria-pressed',
      'true'
    )
    fireEvent.click(screen.getByRole('button', { name: 'Create' }))

    await waitFor(() => expect(payloads).toHaveLength(1))
    expect(payloads[0]?.expired_time).toBe(utcSeconds('2026-07-01T10:00:00Z'))
  })

  test('extends a key that still has time left from its current expiry', async () => {
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date('2026-06-01T10:00:00Z'))
    installApiFixtures([])
    const { put } = await renderEditDialog(
      buildStoredKey({ expired_time: utcSeconds('2026-06-10T00:00:00Z') })
    )
    expect(
      screen.getByText('Currently expires', { exact: false })
    ).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Extend by 30 days' }))
    fireEvent.click(screen.getByRole('button', { name: 'Save changes' }))

    await waitFor(() => expect(put).toHaveBeenCalled())
    expect(put.mock.calls[0][1]).toMatchObject({
      id: 1,
      expired_time: utcSeconds('2026-07-10T00:00:00Z'),
    })
  })

  test('counts an already expired key from now instead of extending it', async () => {
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date('2026-06-01T10:00:00Z'))
    installApiFixtures([])
    const { put } = await renderEditDialog(
      buildStoredKey({ expired_time: utcSeconds('2026-05-01T00:00:00Z') })
    )
    expect(
      screen.queryByRole('button', { name: 'Extend by 7 days' })
    ).toBeNull()

    fireEvent.click(screen.getByRole('button', { name: '7 days' }))
    fireEvent.click(screen.getByRole('button', { name: 'Save changes' }))

    await waitFor(() => expect(put).toHaveBeenCalled())
    expect(put.mock.calls[0][1]).toMatchObject({
      expired_time: utcSeconds('2026-06-08T10:00:00Z'),
    })
  })

  test.each(['Never', 'Clear'])(
    'submits a non-expiring key when its date is cleared with %s',
    async (action) => {
      const payloads: Array<Record<string, unknown>> = []
      installApiFixtures(payloads)
      await renderCreateDialog()
      changeInput(getControlByLabel('Name'), 'no-expiry')
      fireEvent.click(screen.getByRole('button', { name: '90 days' }))
      expect(screen.getByLabelText('Time')).toBeEnabled()

      fireEvent.click(screen.getByRole('button', { name: action }))

      expect(screen.getByRole('button', { name: 'Never' })).toHaveAttribute(
        'aria-pressed',
        'true'
      )
      expect(screen.queryByLabelText('Time')).toBeNull()
      fireEvent.click(screen.getByRole('button', { name: 'Create' }))
      await waitFor(() => expect(payloads).toHaveLength(1))
      expect(payloads[0]?.expired_time).toBe(-1)
    }
  )

  test.each(['cancel', 'save'] as const)(
    'keeps an uncached key non-expiring after %s of a key with an expiry',
    async (finish) => {
      installApiFixtures([])
      const first = buildStoredKey({ expired_time: 2000000000 })
      const second = buildStoredKey({
        id: 2,
        name: 'non-expiring',
        expired_time: -1,
      })
      let resolveDetail!: (value: { data: unknown }) => void
      const detail = new Promise<{ data: unknown }>((resolve) => {
        resolveDetail = resolve
      })
      const getFixture = apiClient.get
      const get = vi.spyOn(apiClient, 'get').mockImplementation((url) => {
        if (url === '/api/token/1') {
          return Promise.resolve({ data: { success: true, data: first } })
        }
        if (url === '/api/token/2') return detail
        return getFixture(url)
      })
      const put = vi
        .spyOn(api, 'put')
        .mockResolvedValue({ data: { success: true } })
      const { close, view, tree } = renderDialog(first)
      await waitFor(() =>
        expect(
          screen.getByRole('button', { name: 'Save changes' })
        ).toBeEnabled()
      )
      await waitFor(() => expect(screen.getByLabelText('Time')).toBeEnabled())

      if (finish === 'save') {
        fireEvent.click(screen.getByRole('button', { name: 'Save changes' }))
        await waitFor(() => expect(put).toHaveBeenCalled())
        expect(put.mock.calls[0][1]).toMatchObject({
          id: 1,
          expired_time: 2000000000,
        })
      } else {
        fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
      }
      await waitFor(() => expect(close.mock.calls[0]?.[0]).toBe(false))
      view.rerender(tree(first, false))
      await waitFor(() =>
        expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
      )
      view.rerender(tree(second, true))
      await waitFor(() => expect(get).toHaveBeenCalledWith('/api/token/2'))
      expect(
        screen.getByRole('button', { name: 'Save changes' })
      ).toBeDisabled()
      await act(async () =>
        resolveDetail({ data: { success: true, data: second } })
      )
      await waitFor(() =>
        expect(
          screen.getByRole('button', { name: 'Save changes' })
        ).toBeEnabled()
      )
      expect(screen.getByRole('button', { name: 'Never' })).toHaveAttribute(
        'aria-pressed',
        'true'
      )
      expect(screen.queryByLabelText('Time')).toBeNull()
      fireEvent.click(screen.getByRole('button', { name: 'Save changes' }))
      await waitFor(() =>
        expect(put).toHaveBeenLastCalledWith(
          '/api/token/',
          expect.objectContaining({ id: 2, expired_time: -1 })
        )
      )
    }
  )
})

describe('API key dialog access limits', () => {
  test('starts with IP restriction on for a key that has addresses and clears them when switched off', async () => {
    installApiFixtures([])
    const { put } = await renderEditDialog(
      buildStoredKey({ allow_ips: '192.0.2.1\n2001:db8::1' })
    )
    const restriction = screen.getByRole('switch', { name: 'Restrict by IP' })
    expect(restriction).toBeChecked()
    expect(screen.getByDisplayValue(/192\.0\.2\.1/)).toBeVisible()

    fireEvent.click(restriction)
    expect(screen.queryByDisplayValue(/192\.0\.2\.1/)).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Save changes' }))

    await waitFor(() => expect(put).toHaveBeenCalled())
    expect(put.mock.calls[0][1]).toMatchObject({ id: 1, allow_ips: '' })
  })

  test('shows what an edited key has used next to its remaining quota', async () => {
    installApiFixtures([])
    await renderEditDialog(
      buildStoredKey({
        unlimited_quota: false,
        remain_quota: 1_000_000,
        used_quota: 500_000,
      })
    )

    const amount = screen.getByLabelText(/Remaining quota/)
    expect(amount).toHaveValue(2)
    expect(
      within(
        amount.closest('[data-slot="form-item"]') as HTMLElement
      ).getByText('Used so far: $1')
    ).toBeVisible()
  })

  test('sends false for a new key after the user quota query switch, which starts on, is turned off', async () => {
    const createdPayloads: Array<Record<string, unknown>> = []
    installApiFixtures(createdPayloads)
    await renderCreateDialog()

    const quotaQuerySwitch = screen.getByRole('switch', {
      name: 'Allow querying user quota',
    })
    expect(quotaQuerySwitch).toBeChecked()
    fireEvent.click(quotaQuerySwitch)
    expect(quotaQuerySwitch).not.toBeChecked()

    changeInput(getControlByLabel('Name'), 'no-user-quota')
    fireEvent.click(screen.getByRole('button', { name: 'Create' }))
    await waitFor(() => expect(createdPayloads).toHaveLength(1))
    expect(createdPayloads[0]?.allow_user_quota_query).toBe(false)
  })
})

describe('API key provider selection', () => {
  const categorizedGroups = {
    auto: { desc: 'Automatic routing', ratio: 'auto' },
    'renamed GPT route': {
      desc: 'Claude route',
      ratio: 0.4,
      platform: 'anthropic',
    },
    'line-two': { desc: 'GPT route', ratio: 0.09, platform: 'openai' },
  }

  test.each([false, true])(
    'preserves an existing custom Auto snapshot with a hidden route, and permits removal without readding it (remove: %s)',
    async (remove) => {
      installApiFixtures([])
      const { put } = await renderEditDialog(
        buildStoredKey({
          group: 'auto',
          auto_groups: ['old-route', 'default'],
          cross_group_retry: true,
        })
      )
      expect(
        screen.getByRole('button', { name: 'Remove old-route' })
      ).toBeVisible()
      if (remove) {
        fireEvent.click(
          screen.getByRole('button', { name: 'Remove old-route' })
        )
      }
      const order = getControlByLabel('Auto group order')
      fireEvent.click(within(order).getByRole('combobox'))
      expect(
        await screen.findByRole('option', { name: /Priority access/ })
      ).toBeVisible()
      expect(screen.queryByRole('option', { name: /old-route/ })).toBeNull()
      fireEvent.keyDown(screen.getByPlaceholderText('Search...'), {
        key: 'Escape',
      })
      changeInput(getControlByLabel('Name'), 'renamed Auto key')
      fireEvent.click(screen.getByRole('button', { name: 'Save changes' }))
      await waitFor(() =>
        expect(put).toHaveBeenCalledWith(
          '/api/token/',
          expect.objectContaining({
            id: 1,
            name: 'renamed Auto key',
            group: 'auto',
            auto_groups: remove ? ['default'] : ['old-route', 'default'],
            cross_group_retry: true,
          })
        )
      )
    }
  )

  test.each([true, false])(
    'keeps the existing group on save when omitted from the public catalog (display metadata: %s)',
    async (withDisplay) => {
      installApiFixtures([])
      const { put } = await renderEditDialog(
        buildStoredKey({
          group: 'old-route',
          ...(withDisplay
            ? {
                group_display: {
                  label: 'GPT',
                  desc: 'Existing route details',
                  platform: 'openai',
                  free_fast_enabled: true,
                },
              }
            : {}),
        })
      )
      const trigger = getControlByLabel('Group')
      expect(trigger).toHaveTextContent(withDisplay ? 'GPT' : 'old-route')
      if (withDisplay) {
        expect(trigger).toHaveTextContent('Existing route details')
        expect(
          trigger.querySelector('[data-slot="free-fast-availability"]')
        ).toBeVisible()
      }
      fireEvent.click(trigger)
      expect(
        await screen.findByRole('option', { name: /Standard access/ })
      ).toBeVisible()
      expect(
        screen.queryByRole('option', {
          name: /Existing route details|old-route/,
        })
      ).toBeNull()
      fireEvent.keyDown(screen.getByPlaceholderText('Search...'), {
        key: 'Escape',
      })
      changeInput(getControlByLabel('Name'), 'renamed key')
      fireEvent.click(screen.getByRole('button', { name: 'Save changes' }))
      await waitFor(() =>
        expect(put).toHaveBeenCalledWith(
          '/api/token/',
          expect.objectContaining({
            id: 1,
            name: 'renamed key',
            group: 'old-route',
          })
        )
      )
    }
  )

  test.each(['create', 'edit'])(
    '%s dialog shows Fast only for the configured group in the selected value and options',
    async (mode) => {
      installApiFixtures([], {
        default: {
          label: 'Main',
          desc: 'Main route',
          ratio: 1,
          platform: 'openai',
          free_fast_enabled: true,
        },
        standard: {
          label: 'Standard',
          desc: 'Standard route',
          ratio: 1,
          platform: 'openai',
        },
      })
      if (mode === 'edit') {
        await renderEditDialog(buildStoredKey())
      } else {
        await renderCreateDialog(false)
        fireEvent.click(screen.getByRole('radio', { name: 'OpenAI' }))
      }
      const trigger = getControlByLabel('Group')
      expect(
        trigger.querySelector('[data-slot="free-fast-availability"]')
      ).toBeVisible()
      fireEvent.click(trigger)
      expect(
        (
          await screen.findByRole('option', { name: /Main route/ })
        ).querySelector('[data-slot="free-fast-availability"]')
      ).toBeVisible()
      expect(
        screen
          .getByRole('option', { name: /Standard route/ })
          .querySelector('[data-slot="free-fast-availability"]')
      ).toBeNull()
    }
  )

  test.each(['create', 'edit'])(
    '%s dialog keeps the account price and the crossed-out original in the menu',
    async (mode) => {
      installApiFixtures([], {
        default: {
          desc: 'Preferred route',
          ratio: 0.22,
          original_ratio: 0.24,
          platform: 'openai',
        },
      })
      if (mode === 'edit') {
        await renderEditDialog(buildStoredKey())
      } else {
        await renderCreateDialog(false)
        fireEvent.click(screen.getByRole('radio', { name: 'OpenAI' }))
      }
      const trigger = getControlByLabel('Group')
      expect(trigger.querySelector('del')?.parentElement).toHaveTextContent(
        /^0[.]24x\s*0[.]22x$/
      )
      fireEvent.click(trigger)
      const option = await screen.findByRole('option', {
        name: /Preferred route/,
      })
      expect(
        within(option).getByText('0.24x', { selector: 'del' })
      ).toBeVisible()
      expect(option.querySelector('del')?.parentElement).toHaveTextContent(
        /^0[.]24x\s*0[.]22x$/
      )
    }
  )

  test.each(['create', 'edit'])(
    '%s dialog uses the server multiline description in its group menu',
    async (mode) => {
      const description = 'Priority access\nDetailed conditions for this route.'
      installApiFixtures([], {
        default: {
          label: description,
          desc: description,
          ratio: 0.4,
          platform: 'openai',
        },
      })
      if (mode === 'edit') {
        await renderEditDialog(buildStoredKey())
      } else {
        await renderCreateDialog(false)
        fireEvent.click(screen.getByRole('radio', { name: 'OpenAI' }))
      }
      const trigger = getControlByLabel('Group')
      expect(
        trigger.querySelector('[data-slot="group-description"]')?.textContent
      ).toBe(description)
      fireEvent.click(trigger)
      const option = await screen.findByRole('option', {
        name: /Detailed conditions/,
      })
      const detail = option.querySelector('[data-slot="group-description"]')
      expect(detail?.textContent).toBe(description)
      expect(detail).toHaveClass('whitespace-pre-line', 'wrap-anywhere')
      await waitFor(() =>
        expect(within(option).getByText('0.4x Multiplier')).toBeVisible()
      )
    }
  )

  test('does not offer or default to Auto when its display entry is hidden', async () => {
    installApiFixtures([], {
      ...categorizedGroups,
      auto: { ...categorizedGroups.auto, hidden: true },
    })
    await renderCreateDialog(false)

    expect(
      screen.queryByRole('switch', { name: 'Smart routing' })
    ).not.toBeInTheDocument()
    expect(getControlByLabel('Group')).toHaveTextContent('line-two')
  })

  test.each([true, false])(
    'preserves an existing hidden Auto key and its real custom routing order (catalog entry: %s)',
    async (withEntry) => {
      installApiFixtures(
        [],
        withEntry
          ? {
              ...categorizedGroups,
              auto: { ...categorizedGroups.auto, hidden: true },
            }
          : {
              'renamed GPT route': categorizedGroups['renamed GPT route'],
              'line-two': categorizedGroups['line-two'],
            }
      )
      const { put } = await renderEditDialog(
        buildStoredKey({
          group: 'auto',
          auto_groups: ['line-two', 'renamed GPT route'],
          cross_group_retry: true,
        })
      )
      expect(getControlByLabel('Group')).toHaveTextContent('Auto')
      fireEvent.click(screen.getByRole('button', { name: 'Save changes' }))

      await waitFor(() =>
        expect(put).toHaveBeenCalledWith(
          '/api/token/',
          expect.objectContaining({
            id: 1,
            group: 'auto',
            auto_groups: ['line-two', 'renamed GPT route'],
            cross_group_retry: true,
          })
        )
      )
    }
  )

  test('disables a provider when all its groups are hidden', async () => {
    installApiFixtures([], {
      ...categorizedGroups,
      'renamed GPT route': {
        ...categorizedGroups['renamed GPT route'],
        hidden: true,
      },
    })
    await renderCreateDialog(false)

    expect(screen.getByRole('radio', { name: 'Anthropic' })).toHaveAttribute(
      'aria-disabled',
      'true'
    )
    expect(screen.getByRole('radio', { name: 'OpenAI' })).not.toHaveAttribute(
      'aria-disabled',
      'true'
    )
  })

  test('selects the first visible provider route by its configured display order', async () => {
    installApiFixtures([], {
      auto: { desc: 'Automatic routing', ratio: 'auto' },
      hidden: {
        desc: 'Hidden route',
        platform: 'openai',
        ratio: 1,
        hidden: true,
      },
      later: { desc: 'Later route', platform: 'openai', ratio: 1, order: 20 },
      earlier: {
        desc: 'Earlier route',
        platform: 'openai',
        ratio: 1,
        order: 10,
      },
    })
    await renderCreateDialog(false)
    fireEvent.click(screen.getByRole('switch', { name: 'Smart routing' }))
    fireEvent.click(screen.getByRole('radio', { name: 'OpenAI' }))

    expect(getControlByLabel('Group')).toHaveTextContent('earlier')
  })

  test('collapses advanced controls for a new key and exposes them on demand', async () => {
    installApiFixtures([])
    await renderCreateDialog(false)
    expect(
      screen.queryByRole('button', { name: '30 days' })
    ).not.toBeInTheDocument()
    const more = screen.getByRole('button', { name: /More settings/ })
    expect(more).toHaveAttribute('aria-expanded', 'false')
    fireEvent.click(more)
    expect(screen.getByRole('button', { name: '30 days' })).toBeVisible()
    expect(more).toHaveAttribute('aria-expanded', 'true')
  })

  test('selects by configured platform even when the channel has another brand in its name', async () => {
    const payloads: Array<Record<string, unknown>> = []
    installApiFixtures(payloads, categorizedGroups)
    await renderCreateDialog(false)
    fireEvent.click(screen.getByRole('switch', { name: 'Smart routing' }))
    fireEvent.click(screen.getByRole('radio', { name: 'OpenAI' }))
    expect(getControlByLabel('Group')).toHaveTextContent('line-two')
    fireEvent.click(getControlByLabel('Group'))
    await waitFor(() =>
      expect(
        screen.getByText('GPT route', {
          selector: '[data-slot="command-item"] span',
        })
      ).toBeVisible()
    )
    expect(
      document.querySelector('[data-slot="command-item"]')?.textContent
    ).not.toContain('Claude route')
    fireEvent.click(
      document.querySelector('[data-slot="command-item"]') as HTMLElement
    )
    changeInput(getControlByLabel('Name'), 'chosen-route')
    fireEvent.click(screen.getByRole('button', { name: 'Create' }))
    await waitFor(() => expect(payloads).toHaveLength(1))
    expect(payloads[0]).toMatchObject({
      group: 'line-two',
      cross_group_retry: false,
    })
  })

  test('provider selection preserves inherited smart routing and offers restore-global', async () => {
    const payloads: Array<Record<string, unknown>> = []
    installApiFixtures(payloads, categorizedGroups)
    await renderCreateDialog(false)
    expect(
      screen.getByRole('radio', { name: 'Domestic models' })
    ).toHaveAttribute('aria-disabled', 'true')
    fireEvent.click(screen.getByRole('radio', { name: 'Anthropic' }))
    expect(screen.getByRole('radio', { name: 'Anthropic' })).toBeChecked()
    expect(
      screen.getByRole('button', { name: 'Restore global Auto' })
    ).toBeDisabled()
    changeInput(getControlByLabel('Name'), 'smart-claude')
    fireEvent.click(screen.getByRole('button', { name: 'Create' }))
    await waitFor(() => expect(payloads).toHaveLength(1))
    expect(payloads[0]).toMatchObject({
      group: 'auto',
      auto_groups: [],
      cross_group_retry: true,
    })
  })

  test('changing provider preserves the unsaved custom Auto order', async () => {
    const payloads: Array<Record<string, unknown>> = []
    installApiFixtures(payloads, categorizedGroups)
    await renderCreateDialog(false)
    const add = getControlByLabel(
      'Auto group order'
    ).querySelector<HTMLButtonElement>('button[role="combobox"]')
    if (!add) throw new Error('Expected Auto group order combobox')
    selectComboboxOption(add, 'line-two')
    fireEvent.click(screen.getByRole('radio', { name: 'Anthropic' }))
    expect(
      screen.getByRole('button', { name: 'Remove line-two' })
    ).toBeVisible()
    expect(
      screen.getByRole('button', { name: 'Restore global Auto' })
    ).toBeEnabled()
    changeInput(getControlByLabel('Name'), 'preserved-order')
    fireEvent.click(screen.getByRole('button', { name: 'Create' }))
    await waitFor(() => expect(payloads).toHaveLength(1))
    expect(payloads[0]?.auto_groups).toEqual(['line-two'])
  })
})
