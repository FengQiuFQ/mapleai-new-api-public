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

import type { CryptoChainConfiguration } from '../types'

export const CRYPTO_CHAIN_NETWORKS = {
  ethereum: 1,
  bsc: 56,
  polygon: 137,
  plasma: 9745,
  arbitrum: 42161,
  base: 8453,
  xlayer: 196,
} as const
const networkNames = Object.keys(CRYPTO_CHAIN_NETWORKS) as [
  keyof typeof CRYPTO_CHAIN_NETWORKS,
  ...Array<keyof typeof CRYPTO_CHAIN_NETWORKS>,
]
const address = z
  .string()
  .regex(/^0x[0-9a-fA-F]{40}$/, 'Enter a valid EVM address')
  .refine((value) => !/^0x0{40}$/i.test(value), 'Enter a nonzero address')
const positiveDecimal = z
  .string()
  .max(64)
  .regex(/^\d+(\.\d{1,36})?$/, 'Enter a positive decimal amount')
  .refine((value) => /[1-9]/.test(value), 'Enter a positive decimal amount')
const positiveWei = z
  .string()
  .regex(/^\d{1,39}$/, 'Enter a positive integer in wei')
  .refine(
    (value) =>
      /^\d+$/.test(value) && BigInt(value) > 0n && BigInt(value) < 2n ** 128n,
    'Enter a positive integer in wei'
  )

function compareDecimal(left: string, right: string): number {
  const [leftWhole = '', leftFraction = ''] = left.split('.')
  const [rightWhole = '', rightFraction = ''] = right.split('.')
  const precision = Math.max(leftFraction.length, rightFraction.length)
  const a = BigInt(leftWhole + leftFraction.padEnd(precision, '0'))
  const b = BigInt(rightWhole + rightFraction.padEnd(precision, '0'))
  if (a < b) return -1
  if (a > b) return 1
  return 0
}

const assetSchema = z
  .object({
    token: z
      .string()
      .refine(
        (value) => value === 'native' || address.safeParse(value).success,
        'Enter native or a valid token contract'
      ),
    symbol: z.string().trim().min(1).max(20),
    decimals: z.number().int().min(0).max(36),
    usd_per_unit: positiveDecimal,
    minimum: positiveDecimal,
    maximum: positiveDecimal,
  })
  .superRefine((asset, context) => {
    if (asset.token === 'native' && asset.decimals !== 18) {
      context.addIssue({
        code: 'custom',
        path: ['decimals'],
        message: 'Native assets require eighteen decimals',
      })
    }
    if (
      positiveDecimal.safeParse(asset.usd_per_unit).success &&
      compareDecimal(asset.usd_per_unit, '1000000000') > 0
    ) {
      context.addIssue({
        code: 'custom',
        path: ['usd_per_unit'],
        message: 'The asset unit price must be at most one billion USD',
      })
    }
    if (
      !positiveDecimal.safeParse(asset.minimum).success ||
      !positiveDecimal.safeParse(asset.maximum).success
    ) {
      return
    }
    if (
      compareDecimal(asset.maximum, asset.minimum) < 0 ||
      compareDecimal(asset.maximum, '1000000000') > 0
    ) {
      context.addIssue({
        code: 'custom',
        path: ['maximum'],
        message: 'Maximum must cover the minimum and be at most one billion',
      })
    }
  })

export const cryptoSharedConfigSchema = z
  .object({
    enabled: z.boolean(),
    chains: z.record(
      z.string(),
      z.object({
        enabled: z.boolean(),
        receive_address: address,
        tokens: z.array(address).min(1).max(32),
      })
    ),
    min_amount: positiveDecimal.refine(
      (value) =>
        positiveDecimal.safeParse(value).success &&
        compareDecimal(value, '0.1') >= 0 &&
        compareDecimal(value, '100000') <= 0 &&
        (value.split('.')[1]?.length ?? 0) <= 2
    ),
    max_amount: positiveDecimal.refine(
      (value) =>
        positiveDecimal.safeParse(value).success &&
        compareDecimal(value, '1000000') <= 0 &&
        (value.split('.')[1]?.length ?? 0) <= 2
    ),
    order_ttl_minutes: z.number().int().min(5).max(120),
    amount_step: z.enum(['0.01', '0.001', '0.0001']),
    max_active_orders_per_user: z.number().int().min(1).max(5),
    user_cooldown_seconds: z.number().int().min(0).max(3600),
    slot_reuse_cooldown_minutes: z.number().int().min(5).max(120),
    bonus_percent: z
      .string()
      .regex(/^\d+(\.\d{1,4})?$/)
      .refine(
        (value) =>
          /^\d+(\.\d{1,4})?$/.test(value) && compareDecimal(value, '100') <= 0
      ),
  })
  .superRefine((config, context) => {
    if (
      positiveDecimal.safeParse(config.max_amount).success &&
      positiveDecimal.safeParse(config.min_amount).success &&
      compareDecimal(config.max_amount, config.min_amount) < 0
    ) {
      context.addIssue({
        code: 'custom',
        path: ['max_amount'],
        message: 'Maximum must cover the minimum',
      })
    }
    if (
      config.enabled &&
      !Object.values(config.chains).some((chain) => chain.enabled)
    ) {
      context.addIssue({
        code: 'custom',
        path: ['enabled'],
        message: 'Enable a shared deposit network first',
      })
    }
  })

export const cryptoChainConfigSchema = z
  .object({
    enabled: z.boolean(),
    revision: z.number().int().min(0),
    shared_address: cryptoSharedConfigSchema.optional(),
    chains: z
      .array(
        z
          .object({
            name: z.enum(networkNames),
            chain_id: z.number().int(),
            rpc_input: z.string().max(32768),
            rpc_configured: z.boolean(),
            confirmations: z.number().int().min(1).max(10000),
            reorg_window: z.number().int().min(1).max(10000),
            start_block: z.number().int().min(0).max(Number.MAX_SAFE_INTEGER),
            max_range: z.number().int().min(1).max(2000),
            assets: z.array(assetSchema).min(1).max(32),
            sweep_to: address,
            max_gas_price_wei: positiveWei,
            max_gas_units: z.number().int().min(21000).max(1000000),
            auto_sweep: z.boolean(),
            max_daily_gas_wei: positiveWei,
            instant_credit: z.boolean(),
            instant_credit_usd_max: z.string().max(64),
          })
          .superRefine((chain, context) => {
            if (
              chain.instant_credit &&
              (!positiveDecimal.safeParse(chain.instant_credit_usd_max)
                .success ||
                compareDecimal(chain.instant_credit_usd_max, '1000000000') > 0)
            ) {
              context.addIssue({
                code: 'custom',
                path: ['instant_credit_usd_max'],
                message:
                  'Set a positive provisional credit limit of at most one billion USD',
              })
            }
            if (chain.chain_id !== CRYPTO_CHAIN_NETWORKS[chain.name]) {
              context.addIssue({
                code: 'custom',
                path: ['name'],
                message: 'Network and chain ID must match',
              })
            }
            if (chain.reorg_window < chain.confirmations) {
              context.addIssue({
                code: 'custom',
                path: ['reorg_window'],
                message: 'Reorg window must cover required confirmations',
              })
            }
            const rpc = chain.rpc_input.split(/[\s,]+/).filter(Boolean)
            if ((!rpc.length && !chain.rpc_configured) || rpc.length > 16) {
              context.addIssue({
                code: 'custom',
                path: ['rpc_input'],
                message: 'Provide one to sixteen HTTPS RPC endpoints',
              })
            }
            for (const value of rpc) {
              try {
                const url = new URL(value)
                if (
                  url.protocol !== 'https:' ||
                  url.username ||
                  url.password ||
                  url.hash
                ) {
                  throw new Error()
                }
              } catch {
                context.addIssue({
                  code: 'custom',
                  path: ['rpc_input'],
                  message:
                    'RPC endpoints must use HTTPS without userinfo or fragments',
                })
                break
              }
            }
            const tokens = chain.assets.map((asset) =>
              asset.token.toLowerCase()
            )
            if (new Set(tokens).size !== tokens.length) {
              context.addIssue({
                code: 'custom',
                path: ['assets'],
                message: 'Each asset must be unique within a network',
              })
            }
          })
      )
      .max(16),
  })
  .superRefine((config, context) => {
    if (config.enabled && config.chains.length === 0) {
      context.addIssue({
        code: 'custom',
        path: ['enabled'],
        message: 'Configure a network before enabling deposits',
      })
    }
    if (
      new Set(config.chains.map((chain) => chain.name)).size !==
      config.chains.length
    ) {
      context.addIssue({
        code: 'custom',
        path: ['chains'],
        message: 'Each network can only be configured once',
      })
    }
  })

export type CryptoChainConfigValues = z.infer<typeof cryptoChainConfigSchema>

export function cryptoChainConfigDefaults(
  config: CryptoChainConfiguration
): CryptoChainConfigValues {
  return {
    ...config,
    chains: config.chains.map((chain) => ({
      ...chain,
      assets: chain.assets.map((asset) => ({ ...asset })),
      name: chain.name as keyof typeof CRYPTO_CHAIN_NETWORKS,
      rpc_input: '',
      rpc_configured: (chain.rpc?.length ?? 0) > 0,
      auto_sweep: chain.auto_sweep ?? false,
      max_daily_gas_wei: chain.max_daily_gas_wei ?? '',
      instant_credit: chain.instant_credit ?? false,
      instant_credit_usd_max: chain.instant_credit_usd_max ?? '',
    })),
  }
}

export function cryptoChainConfigRequest(
  values: CryptoChainConfigValues
): CryptoChainConfiguration {
  return {
    enabled: values.enabled,
    revision: values.revision,
    shared_address: values.shared_address,
    chains: values.chains.map(
      ({ rpc_input, rpc_configured: _configured, ...chain }) => ({
        ...chain,
        rpc: rpc_input.split(/[\s,]+/).filter(Boolean),
      })
    ),
  }
}

export const cryptoChainVaultSchema = z
  .object({
    deposit_mnemonic: z
      .string()
      .trim()
      .min(1, 'Enter the deposit wallet mnemonic')
      .max(1024),
    hot_mnemonic: z
      .string()
      .trim()
      .min(1, 'Enter the gas wallet mnemonic')
      .max(1024),
  })
  .refine((value) => value.deposit_mnemonic !== value.hot_mnemonic, {
    path: ['hot_mnemonic'],
    message: 'Use different mnemonics for deposit and gas wallets',
  })

export const cryptoChainUnlockSchema = z.object({
  recovery_share: z.string().trim().min(1, 'Enter a recovery share').max(4096),
  ttl_minutes: z.number().int().min(1).max(30),
})
