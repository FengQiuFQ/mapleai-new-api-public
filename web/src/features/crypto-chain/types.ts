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
export interface CryptoChainAsset {
  token: string
  symbol: string
  decimals: number
  usd_per_unit: string
  minimum: string
  maximum: string
}

export interface CryptoChainNetwork {
  name: string
  chain_id: number
  rpc: string[] | null
  confirmations: number
  reorg_window: number
  start_block: number
  max_range: number
  assets: CryptoChainAsset[]
  sweep_to: string
  max_gas_price_wei: string
  max_gas_units: number
  auto_sweep: boolean
  max_daily_gas_wei: string
  instant_credit: boolean
  instant_credit_usd_max: string
}

export interface CryptoChainConfiguration {
  enabled: boolean
  revision: number
  chains: CryptoChainNetwork[]
  shared_address?: CryptoSharedConfiguration
}

export interface CryptoSharedConfiguration {
  enabled: boolean
  chains: Record<
    string,
    { enabled: boolean; receive_address: string; tokens: string[] }
  >
  min_amount: string
  max_amount: string
  order_ttl_minutes: number
  amount_step: '0.01' | '0.001' | '0.0001'
  max_active_orders_per_user: number
  user_cooldown_seconds: number
  slot_reuse_cooldown_minutes: number
  bonus_percent: string
}

export interface CryptoSharedOrder {
  id: number
  order_no: string
  user_id: number
  chain: string
  token_symbol: string
  token_contract: string
  receive_address: string
  base_amount: string
  payable_amount: string
  payable_raw_units: string
  token_decimals: number
  credit_rate: string
  credit_base_rate: string
  credit_bonus_percent: string
  credit_rate_source: string
  credit_rate_at: number
  expected_credit: string
  status: string
  tx_hash: string
  log_index: number
  from_address: string
  block_number: number
  block_timestamp: number
  confirmations: number
  required_confirmations: number
  manual_confirm_note: string
  expires_at: number
  paid_at: number
  cancelled_at: number
  created_at: number
  updated_at: number
  version: number
}

export interface CryptoSharedOrderList {
  items: CryptoSharedOrder[]
  total: number
  server_time: number
  summary?: Record<string, string | number>
}

export interface CryptoChainAddress {
  id: number
  user_id: number
  address: string
  active: boolean
  created_at: number
}

export interface CryptoChainSnapshot {
  config: CryptoChainConfiguration
  vault: {
    revision: number
    initialized: boolean
    unlocked: boolean
    hot_address?: string
  }
  address?: CryptoChainAddress | null
}

export interface CryptoChainDeposit {
  id: number
  chain: string
  tx_hash: string
  log_index: number
  from: string
  to: string
  token: string
  raw: string
  decimals: number
  block_number: number
  block_hash: string
  user_id: number
  state: string
  credit_usd: string
  credit_quota: number
  debt_quota: number
  provisional: boolean
  reason: string
  version: number
  created_at: number
  updated_at: number
}

export interface CryptoChainSweep {
  id: number
  chain: string
  chain_id: number
  kind: string
  parent_id: number
  source: string
  destination: string
  token: string
  raw: string
  nonce: number
  gas_price: string
  gas_limit: number
  gas_spent: string
  tx_hash: string
  state: string
  version: number
  config_revision: number
  vault_revision: number
  can_revoke?: boolean
  reason: string
  created_at: number
  updated_at: number
}

export type CryptoChainOperation =
  | {
      action: 'configure'
      resource: 'global'
      revision: number
      config: CryptoChainConfiguration
    }
  | {
      action: 'wallet_import' | 'wallet_rotate'
      resource: 'global'
      revision: number
      deposit_mnemonic: string
      hot_mnemonic: string
    }
  | {
      action: 'wallet_unlock'
      resource: 'global'
      revision: number
      recovery_share: string
      ttl_minutes: number
    }
  | { action: 'wallet_lock'; resource: 'global'; revision: number }
  | {
      action: 'sweep'
      resource: `chain:${string}`
      revision: number
      chain: string
      address_id: number
      token: string
      dry_run: boolean
    }
  | {
      action: 'reconcile'
      resource: `chain:${string}`
      revision: number
      chain: string
    }
  | {
      action: 'reconcile' | 'revoke'
      resource: `sweep:${number}`
      revision: number
      job_id: number
    }
  | {
      action: 'shared_cancel'
      resource: `shared_order:${number}`
      revision: number
      order_id: number
      note: string
    }
  | {
      action: 'shared_confirm'
      resource: `shared_order:${number}`
      revision: number
      order_id: number
      tx_hash: string
      log_index?: number
      note: string
    }

export interface CryptoChainPrepared {
  scope: 'crypto.wallet.manage'
  context: {
    action: CryptoChainOperation['action']
    resource: string
    revision: number
    digest: string
  }
}

export type CryptoChainOperationResult =
  | CryptoChainSnapshot
  | CryptoChainSweep
  | CryptoSharedOrder
  | { recovery_shares: string[] }
