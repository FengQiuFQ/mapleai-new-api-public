import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import {
  cryptoChainConfigDefaults,
  cryptoChainConfigRequest,
  cryptoChainConfigSchema,
  cryptoSharedConfigSchema,
} from '../lib/schema'
import { CryptoSharedAdminOrders } from '../shared-admin'
import { CryptoSharedWalletSection } from '../shared-orders'
import type { CryptoChainConfiguration, CryptoSharedOrder } from '../types'
import { renderChainUI, snapshotFixture } from './fixtures'

const token = '0x6666666666666666666666666666666666666666'
const config: CryptoChainConfiguration = {
  ...snapshotFixture.config,
  enabled: false,
  chains: snapshotFixture.config.chains.map((chain) => ({
    ...chain,
    assets: [
      {
        token,
        symbol: 'USDT',
        decimals: 6,
        usd_per_unit: '1',
        minimum: '1',
        maximum: '1000',
      },
    ],
  })),
  shared_address: {
    enabled: true,
    chains: {
      ethereum: {
        enabled: true,
        receive_address: '0x5555555555555555555555555555555555555555',
        tokens: [token],
      },
    },
    min_amount: '1',
    max_amount: '1000',
    order_ttl_minutes: 15,
    amount_step: '0.0001',
    max_active_orders_per_user: 1,
    user_cooldown_seconds: 30,
    slot_reuse_cooldown_minutes: 15,
    bonus_percent: '0',
  },
}
const now = Math.floor(Date.now() / 1000)
const order: CryptoSharedOrder = {
  id: 21,
  order_no: 'CSfixture',
  user_id: 2,
  chain: 'ethereum',
  token_symbol: 'USDT',
  token_contract: token,
  receive_address: '0x5555555555555555555555555555555555555555',
  base_amount: '10.12',
  payable_amount: '10.1201',
  payable_raw_units: '10120100',
  token_decimals: 6,
  credit_rate: '1',
  credit_base_rate: '1',
  credit_bonus_percent: '0',
  credit_rate_source: 'configured',
  credit_rate_at: now,
  expected_credit: '10.12',
  status: 'pending',
  tx_hash: '',
  log_index: -1,
  from_address: '',
  block_number: 0,
  block_timestamp: 0,
  confirmations: 0,
  required_confirmations: 64,
  manual_confirm_note: '',
  expires_at: now + 600,
  paid_at: 0,
  cancelled_at: 0,
  created_at: now,
  updated_at: now,
  version: 7,
}

afterEach(() => vi.restoreAllMocks())

function mockShared(items: CryptoSharedOrder[]) {
  const state = { items }
  vi.spyOn(api, 'get').mockImplementation(async () => ({
    data: {
      success: true,
      data: {
        items: state.items,
        total: state.items.length,
        server_time: now,
        summary: {},
      },
    },
  }))
  return state
}

it('restores a shared order while HD deposits are disabled and keeps exact decimal text', async () => {
  mockShared([order])
  const post = vi.spyOn(api, 'post')
  renderChainUI(<CryptoSharedWalletSection config={config} />)
  expect(await screen.findByText('10.1201 USDT')).toBeVisible()
  expect(screen.getByText('10:00')).toBeVisible()
  expect(
    screen.getByRole('button', { name: 'Copy exact amount' })
  ).toBeVisible()
  expect(screen.getByText('Shared-address deposits')).toBeVisible()
  expect(post).not.toHaveBeenCalled()
})

it('creates only on submit and sends the user decimal string without numeric conversion', async () => {
  const state = mockShared([])
  const post = vi.spyOn(api, 'post').mockImplementation(async () => {
    state.items = [order]
    return { data: { success: true, data: { order, server_time: now } } }
  })
  renderChainUI(<CryptoSharedWalletSection config={config} />)
  const amount = await screen.findByLabelText('Base amount')
  await userEvent.type(amount, '10.123')
  expect(
    screen.getByRole('button', { name: 'Create deposit order' })
  ).toBeDisabled()
  await userEvent.clear(amount)
  await userEvent.type(amount, '10.12')
  await userEvent.click(
    screen.getByRole('button', { name: 'Create deposit order' })
  )
  expect(await screen.findByText('10.1201 USDT')).toBeVisible()
  expect(post).toHaveBeenCalledWith(
    '/api/user/crypto-chain/shared-orders',
    { chain: 'ethereum', token, amount: '10.12' },
    expect.objectContaining({ singleUseAuthorization: true })
  )
})

it('keeps a confirming transfer visible while shared deposits are paused', async () => {
  mockShared([
    {
      ...order,
      status: 'confirming',
      tx_hash: `0x${'a'.repeat(64)}`,
      confirmations: 12,
    },
  ])
  renderChainUI(
    <CryptoSharedWalletSection
      config={{
        ...config,
        shared_address: config.shared_address && {
          ...config.shared_address,
          enabled: false,
        },
      }}
    />
  )
  expect(await screen.findByText('Shared deposit checkout')).toBeVisible()
  expect(
    screen.queryByRole('button', { name: 'Create deposit order' })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Cancel order' })
  ).not.toBeInTheDocument()
  expect(screen.getByText('12 / 64')).toBeVisible()
  expect(screen.queryByTitle('Deposit address QR code')).not.toBeInTheDocument()
})

it('binds manual confirmation to the selected order version and optional exact log index', async () => {
  mockShared([order])
  const run = vi.fn().mockResolvedValue({
    status: 'complete',
    value: { ...order, status: 'paid' },
  })
  renderChainUI(
    <CryptoSharedAdminOrders pending={false} verifying={false} onRun={run} />
  )
  await userEvent.click(
    await screen.findByRole('button', { name: 'Verify transfer' })
  )
  await userEvent.type(
    screen.getByLabelText('Transaction hash'),
    `0x${'b'.repeat(64)}`
  )
  await userEvent.type(screen.getByLabelText('Log index (optional)'), '3')
  await userEvent.type(screen.getByLabelText('Note'), 'exact receipt')
  await userEvent.click(
    screen.getByRole('button', { name: 'Verify and continue' })
  )
  await waitFor(() =>
    expect(run).toHaveBeenCalledWith({
      action: 'shared_confirm',
      resource: 'shared_order:21',
      order_id: 21,
      revision: 7,
      tx_hash: `0x${'b'.repeat(64)}`,
      log_index: 3,
      note: 'exact receipt',
    })
  )
})

it('preserves shared settings through HD configuration edits and rejects malformed money without throwing', () => {
  const values = cryptoChainConfigDefaults(config)
  const parsed = cryptoChainConfigSchema.parse(values)
  expect(cryptoChainConfigRequest(parsed).shared_address).toEqual(
    config.shared_address
  )
  for (const value of ['-1', '1e9', '', 'NaN', '1.234', '0']) {
    expect(() =>
      cryptoSharedConfigSchema.safeParse({
        ...config.shared_address,
        min_amount: value,
      })
    ).not.toThrow()
    expect(
      cryptoSharedConfigSchema.safeParse({
        ...config.shared_address,
        min_amount: value,
      }).success
    ).toBe(false)
  }
})
