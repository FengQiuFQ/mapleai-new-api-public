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
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { ErrorState } from '@/components/error-state'
import { SectionPageLayout } from '@/components/layout/components/section-page-layout'
import { LoadingState } from '@/components/loading-state'
import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { SecureVerificationDialog } from '@/features/auth/secure-verification'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import {
  CRYPTO_CHAIN_QUERY_KEY,
  getCryptoChainAddresses,
  getCryptoChainDeposits,
  getCryptoChainSnapshot,
  getCryptoChainSweeps,
} from './api'
import { CryptoChainConfigForm } from './components/config-form'
import {
  ChainReference,
  CryptoChainAddressTable,
  CryptoChainDepositTable,
  CryptoChainSweepTable,
} from './components/records'
import { CryptoChainSweepDialog } from './components/sweep-dialog'
import {
  CryptoChainRecoveryShares,
  CryptoChainVaultDialog,
} from './components/vault-dialog'
import { useCryptoChainOperation } from './hooks/use-chain-operation'
import { CryptoSharedAdminOrders, CryptoSharedConfigForm } from './shared-admin'
import type { CryptoChainAddress, CryptoChainOperation } from './types'

function RootChainManagement(props: { actor: string }) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const operation = useCryptoChainOperation()
  const [vaultMode, setVaultMode] = useState<
    'wallet_import' | 'wallet_rotate' | 'wallet_unlock' | null
  >(null)
  const [shares, setShares] = useState<string[]>([])
  const [sweepAddress, setSweepAddress] = useState<CryptoChainAddress | null>(
    null
  )
  const [confirming, setConfirming] = useState<CryptoChainOperation | null>(
    null
  )
  const snapshot = useQuery({
    queryKey: [...CRYPTO_CHAIN_QUERY_KEY, 'admin', props.actor, 'config'],
    queryFn: ({ signal }) => getCryptoChainSnapshot(true, signal),
  })
  const addresses = useQuery({
    queryKey: [...CRYPTO_CHAIN_QUERY_KEY, 'admin', props.actor, 'addresses'],
    queryFn: ({ signal }) => getCryptoChainAddresses(signal),
  })
  const deposits = useQuery({
    queryKey: [...CRYPTO_CHAIN_QUERY_KEY, 'admin', props.actor, 'deposits'],
    queryFn: ({ signal }) => getCryptoChainDeposits(true, signal),
  })
  const sweeps = useQuery({
    queryKey: [...CRYPTO_CHAIN_QUERY_KEY, 'admin', props.actor, 'sweeps'],
    queryFn: ({ signal }) => getCryptoChainSweeps(signal),
  })
  function refresh() {
    void client.invalidateQueries({ queryKey: CRYPTO_CHAIN_QUERY_KEY })
  }
  if (
    snapshot.isPending ||
    addresses.isPending ||
    deposits.isPending ||
    sweeps.isPending
  ) {
    return <LoadingState />
  }
  if (
    snapshot.isError ||
    addresses.isError ||
    deposits.isError ||
    sweeps.isError ||
    !snapshot.data
  ) {
    return (
      <ErrorState
        title={t('Failed to load chain management')}
        onRetry={refresh}
      />
    )
  }
  const data = snapshot.data
  let vaultStatus = t('Not initialized')
  if (data.vault.initialized) {
    vaultStatus = data.vault.unlocked ? t('Unlocked') : t('Locked')
  }
  let confirmationTitle = t('Confirm wallet operation')
  if (confirming?.action === 'wallet_lock') confirmationTitle = t('Lock vault')
  if (confirming?.action === 'reconcile' && 'chain' in confirming) {
    confirmationTitle = t('Scan {{network}}', { network: confirming.chain })
  }
  if (confirming?.action === 'reconcile' && 'job_id' in confirming) {
    confirmationTitle = t('Resume sweep job {{id}}', { id: confirming.job_id })
  }
  if (confirming?.action === 'revoke') {
    confirmationTitle = t('Cancel unsigned sweep')
  }
  return (
    <div className='space-y-6'>
      <div className='flex justify-end'>
        <Button
          variant='outline'
          size='sm'
          disabled={operation.pending || snapshot.isFetching}
          onClick={refresh}
        >
          {t('Refresh')}
        </Button>
      </div>
      <section className='space-y-3 border-b pb-6'>
        <div className='flex flex-wrap items-center gap-3'>
          <h3 className='font-medium'>{t('Wallet vault')}</h3>
          <StatusBadge variant='neutral' label={vaultStatus} />
        </div>
        <p className='text-muted-foreground text-sm'>
          {t(
            'Wallet seeds and RPC credentials stay on the server. Each management action requires a new security verification.'
          )}
        </p>
        {data.vault.hot_address && (
          <div className='space-y-1 text-sm'>
            <p>{t('Gas wallet funding address')}</p>
            <ChainReference value={data.vault.hot_address} />
          </div>
        )}
        <div className='flex flex-wrap gap-2'>
          {!data.vault.initialized && (
            <Button
              variant='outline'
              disabled={operation.pending}
              onClick={() => setVaultMode('wallet_import')}
            >
              {t('Import wallets')}
            </Button>
          )}
          {data.vault.initialized && (
            <>
              {data.vault.unlocked ? (
                <Button
                  variant='outline'
                  disabled={operation.pending}
                  onClick={() =>
                    setConfirming({
                      action: 'wallet_lock',
                      resource: 'global',
                      revision: data.vault.revision,
                    })
                  }
                >
                  {t('Lock vault')}
                </Button>
              ) : (
                <Button
                  variant='outline'
                  disabled={operation.pending}
                  onClick={() => setVaultMode('wallet_unlock')}
                >
                  {t('Unlock vault')}
                </Button>
              )}
              <Button
                variant='outline'
                disabled={operation.pending}
                onClick={() => setVaultMode('wallet_rotate')}
              >
                {t('Rotate vault protection')}
              </Button>
            </>
          )}
        </div>
      </section>
      <section className='space-y-4 border-b pb-6'>
        <h3 className='font-medium'>{t('Chain configuration')}</h3>
        <CryptoChainConfigForm
          key={data.config.revision}
          config={data.config}
          pending={operation.pending}
          onSave={async (config) =>
            (
              await operation.run({
                action: 'configure',
                resource: 'global',
                revision: config.revision,
                config,
              })
            ).status === 'complete'
          }
        />
      </section>
      {data.config.chains.length > 0 && (
        <section className='space-y-3 border-b pb-6'>
          <h3 className='font-medium'>{t('Scan configured networks')}</h3>
          <p className='text-muted-foreground text-sm'>
            {t(
              'Resume each network from its persisted cursor and reconcile deposit confirmations.'
            )}
          </p>
          <div className='flex flex-wrap gap-2'>
            {data.config.chains.map((chain) => (
              <Button
                key={chain.name}
                variant='outline'
                disabled={operation.pending}
                onClick={() =>
                  setConfirming({
                    action: 'reconcile',
                    resource: `chain:${chain.name}`,
                    revision: data.config.revision,
                    chain: chain.name,
                  })
                }
              >
                {t('Scan {{network}}', { network: chain.name })}
              </Button>
            ))}
          </div>
        </section>
      )}
      <section className='space-y-3 border-b pb-6'>
        <h3 className='font-medium'>{t('Shared-address deposits')}</h3>
        <CryptoSharedConfigForm
          key={`shared-${data.config.revision}`}
          config={data.config}
          pending={operation.pending}
          onSave={async (config) =>
            (
              await operation.run({
                action: 'configure',
                resource: 'global',
                revision: config.revision,
                config,
              })
            ).status === 'complete'
          }
        />
      </section>
      <CryptoSharedAdminOrders
        pending={operation.pending}
        verifying={operation.verification.isActive}
        onRun={operation.run}
      />
      <section className='space-y-3'>
        <h3 className='font-medium'>{t('Allocated deposit addresses')}</h3>
        <CryptoChainAddressTable
          addresses={addresses.data}
          busy={
            operation.pending || !data.config.enabled || !data.vault.unlocked
          }
          onSweep={setSweepAddress}
        />
      </section>
      <section className='space-y-3'>
        <h3 className='font-medium'>{t('On-chain deposits')}</h3>
        <p className='text-muted-foreground text-xs'>
          {t('Latest 100 on-chain deposits')}
        </p>
        <CryptoChainDepositTable
          deposits={deposits.data}
          chains={data.config.chains}
          admin
        />
      </section>
      <section className='space-y-3'>
        <h3 className='font-medium'>{t('Sweep jobs')}</h3>
        <p className='text-muted-foreground text-xs'>
          {t(
            'After an uncertain broadcast, resume the original job to reuse its signed transaction. Do not create another sweep.'
          )}
        </p>
        <CryptoChainSweepTable
          sweeps={sweeps.data}
          busy={operation.pending}
          resumeEnabled={data.config.enabled && data.vault.unlocked}
          onResume={(job) =>
            setConfirming({
              action: 'reconcile',
              resource: `sweep:${job.id}`,
              revision: job.version,
              job_id: job.id,
            })
          }
          onRevoke={(job) =>
            setConfirming({
              action: 'revoke',
              resource: `sweep:${job.id}`,
              revision: job.version,
              job_id: job.id,
            })
          }
        />
      </section>
      {vaultMode && (
        <CryptoChainVaultDialog
          key={vaultMode}
          mode={vaultMode}
          revision={data.vault.revision}
          pending={operation.pending}
          verifying={operation.verification.isActive}
          onClose={() => setVaultMode(null)}
          onRun={operation.run}
          onShares={setShares}
        />
      )}
      {shares.length > 0 && (
        <CryptoChainRecoveryShares
          shares={shares}
          onClose={() => setShares([])}
        />
      )}
      {sweepAddress && (
        <CryptoChainSweepDialog
          address={sweepAddress}
          snapshot={data}
          pending={operation.pending}
          verifying={operation.verification.isActive}
          onRun={operation.run}
          onClose={() => setSweepAddress(null)}
        />
      )}
      <ConfirmDialog
        open={confirming !== null && !operation.verification.isActive}
        onOpenChange={(open) => {
          if (!open && !operation.pending) setConfirming(null)
        }}
        title={confirmationTitle}
        desc={t(
          'Review this operation, then complete a new security verification. Existing persisted jobs are resumed without creating replacements.'
        )}
        confirmText={t('Verify and continue')}
        isLoading={operation.pending}
        handleConfirm={() => {
          if (!confirming) return
          void operation.run(confirming).then((outcome) => {
            if (
              outcome.status === 'complete' ||
              (outcome.status === 'failed' && outcome.submitted)
            ) {
              setConfirming(null)
            }
          })
        }}
      />
      <SecureVerificationDialog {...operation.verification.dialogProps} />
    </div>
  )
}

export function CryptoChainAdminSection() {
  const { t } = useTranslation()
  const isRoot = useAuthStore(
    (state) => (state.auth.user?.role ?? 0) >= ROLE.SUPER_ADMIN
  )
  const activation = useAuthStore(
    (state) =>
      `${state.auth.user?.id ?? ''}:${state.auth.session?.sid ?? ''}:${state.auth.user?.role ?? ''}:${state.auth.user?.subsite_id ?? ''}`
  )
  if (!isRoot) {
    return (
      <p className='text-muted-foreground text-sm'>
        {t('Only super administrators can manage chain wallets.')}
      </p>
    )
  }
  return <RootChainManagement key={activation} actor={activation} />
}

export function CryptoChainAdminPage() {
  const { t } = useTranslation()
  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>
        {t('On-chain deposit management')}
      </SectionPageLayout.Title>
      <SectionPageLayout.Content>
        <CryptoChainAdminSection />
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
