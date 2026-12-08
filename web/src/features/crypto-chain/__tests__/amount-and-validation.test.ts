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

import { formatCryptoChainAmount } from '../lib/amount'
import {
  cryptoChainConfigDefaults,
  cryptoChainConfigRequest,
  cryptoChainConfigSchema,
} from '../lib/schema'
import { snapshotFixture } from './fixtures'

it('preserves uint256 precision when displaying base-unit amounts', () => {
  expect(
    formatCryptoChainAmount(
      '115792089237316195423570985008687907853269984665640564039457584007913129639935',
      18
    )
  ).toBe(
    '115792089237316195423570985008687907853269984665640564039457.584007913129639935'
  )
  expect(formatCryptoChainAmount('1000000000000000001', 18)).toBe(
    '1.000000000000000001'
  )
  expect(formatCryptoChainAmount('1', 36)).toBe(
    '0.000000000000000000000000000000000001'
  )
})

it('retains configured RPC endpoints through empty credential fields', () => {
  const values = cryptoChainConfigDefaults(snapshotFixture.config)
  expect(cryptoChainConfigSchema.safeParse(values).success).toBe(true)
  expect(cryptoChainConfigRequest(values).chains[0]?.rpc).toEqual([])
  values.chains[0].rpc_configured = false
  expect(cryptoChainConfigSchema.safeParse(values).success).toBe(false)
})

it('does not modify the server snapshot when an asset draft changes', () => {
  const source = structuredClone(snapshotFixture.config)
  const values = cryptoChainConfigDefaults(source)
  values.chains[0].assets[0].minimum = '2'
  expect(source.chains[0].assets[0].minimum).toBe('0.001')
})

it('rejects decimal ranges that differ beyond floating-point precision', () => {
  const values = cryptoChainConfigDefaults(snapshotFixture.config)
  values.chains[0].assets[0].minimum = '1.000000000000000002'
  values.chains[0].assets[0].maximum = '1.000000000000000001'
  const result = cryptoChainConfigSchema.safeParse(values)
  expect(result.success).toBe(false)
  expect(result.error?.issues[0]?.path).toEqual([
    'chains',
    0,
    'assets',
    0,
    'maximum',
  ])
})

it('requires an explicit daily gas budget and rejects duplicate network entries', () => {
  const values = cryptoChainConfigDefaults(snapshotFixture.config)
  values.chains[0].max_daily_gas_wei = ''
  expect(cryptoChainConfigSchema.safeParse(values).success).toBe(false)
  values.chains[0].max_daily_gas_wei = '1000'
  values.chains.push(structuredClone(values.chains[0]))
  expect(cryptoChainConfigSchema.safeParse(values).success).toBe(false)
})

it('rejects embedded RPC credentials and reorg windows below the confirmation depth', () => {
  const values = cryptoChainConfigDefaults(snapshotFixture.config)
  values.chains[0].rpc_input = 'https://secret:fixture@rpc.example'
  values.chains[0].reorg_window = 1
  const result = cryptoChainConfigSchema.safeParse(values)
  expect(result.error?.issues.map((issue) => issue.path.at(-1))).toEqual(
    expect.arrayContaining(['rpc_input', 'reorg_window'])
  )
})

it('requires an explicit provisional credit limit only when early credit is enabled', () => {
  const values = cryptoChainConfigDefaults(snapshotFixture.config)
  values.chains[0].instant_credit = true
  expect(cryptoChainConfigSchema.safeParse(values).success).toBe(false)
  values.chains[0].instant_credit_usd_max = '10.000000000000000001'
  expect(cryptoChainConfigSchema.safeParse(values).success).toBe(true)
})

it('requires native EVM assets to use eighteen decimals', () => {
  const values = cryptoChainConfigDefaults(snapshotFixture.config)
  values.chains[0].assets[0].decimals = 6
  const result = cryptoChainConfigSchema.safeParse(values)
  expect(result.error?.issues[0]?.path).toEqual([
    'chains',
    0,
    'assets',
    0,
    'decimals',
  ])
})
