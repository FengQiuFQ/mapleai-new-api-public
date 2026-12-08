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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { QRCodeSVG } from 'qrcode.react'
import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { WalletSection } from '@/features/wallet/components/wallet-section'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { useAuthStore } from '@/stores/auth-store'

import {
  allocateCryptoChainAddress,
  CRYPTO_CHAIN_QUERY_KEY,
  getCryptoChainDeposits,
  getCryptoChainSnapshot,
} from './api'
import { CryptoChainDepositTable } from './components/records'
import { CryptoSharedWalletSection } from './shared-orders'

export function CryptoChainWalletSection() {
  const actor = useAuthStore(
    (state) =>
      `${state.auth.user?.id ?? ''}:${state.auth.session?.sid ?? ''}:${state.auth.user?.role ?? ''}:${state.auth.user?.subsite_id ?? ''}`
  )
  const options = useQuery({
    queryKey: [...CRYPTO_CHAIN_QUERY_KEY, 'user', actor, 'options'],
    queryFn: ({ signal }) => getCryptoChainSnapshot(false, signal),
  })
  return (
    <>
      {options.data && (
        <CryptoSharedWalletSection key={actor} config={options.data.config} />
      )}
      <CryptoHDWalletSection key={actor} actor={actor} />
    </>
  )
}

function CryptoHDWalletSection(props: { actor: string }) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const id = useId()
  const client = useQueryClient()
  const [network, setNetwork] = useState('')
  const [token, setToken] = useState('')
  const options = useQuery({
    queryKey: [...CRYPTO_CHAIN_QUERY_KEY, 'user', props.actor, 'options'],
    queryFn: ({ signal }) => getCryptoChainSnapshot(false, signal),
  })
  const deposits = useQuery({
    queryKey: [...CRYPTO_CHAIN_QUERY_KEY, 'user', props.actor, 'deposits'],
    queryFn: ({ signal }) => getCryptoChainDeposits(false, signal),
  })
  const allocate = useMutation({
    mutationFn: allocateCryptoChainAddress,
    retry: false,
    onSuccess: async () => {
      await client.invalidateQueries({
        queryKey: [...CRYPTO_CHAIN_QUERY_KEY, 'user'],
      })
    },
  })
  const refresh = () => {
    void options.refetch()
    void deposits.refetch()
  }

  if (options.isPending || deposits.isPending) return <LoadingState />
  if (options.isError || deposits.isError || !options.data) {
    return (
      <ErrorState
        title={t('Failed to load on-chain deposits')}
        onRetry={refresh}
      />
    )
  }
  const snapshot = options.data
  const chains = snapshot.config.chains
  const chain = chains.find((item) => item.name === network) ?? chains[0]
  const asset =
    chain?.assets.find((item) => item.token === token) ?? chain?.assets[0]
  const address = snapshot.address
  if (!snapshot.config.enabled && !address && deposits.data.length === 0) {
    return null
  }

  return (
    <WalletSection
      headingId={`${id}-heading`}
      title={t('On-chain deposits')}
      description={t(
        'Send only the selected asset on the selected network. Confirmed deposits are credited automatically.'
      )}
    >
      {!snapshot.config.enabled && (
        <p className='text-muted-foreground text-sm' role='status'>
          {t(
            'On-chain deposits are currently paused. Do not send new deposits.'
          )}
        </p>
      )}
      <div className='space-y-4 rounded-xl border p-4'>
        {chain && asset && (
          <>
            <div className='grid gap-4 sm:grid-cols-2'>
              <div className='space-y-2'>
                <Label htmlFor={`${id}-network`}>{t('Network')}</Label>
                <NativeSelect
                  id={`${id}-network`}
                  className='w-full'
                  value={chain.name}
                  onChange={(event) => {
                    setNetwork(event.target.value)
                    setToken('')
                  }}
                >
                  {chains.map((item) => (
                    <NativeSelectOption key={item.name} value={item.name}>
                      {item.name}
                    </NativeSelectOption>
                  ))}
                </NativeSelect>
              </div>
              <div className='space-y-2'>
                <Label htmlFor={`${id}-asset`}>{t('Asset')}</Label>
                <NativeSelect
                  id={`${id}-asset`}
                  className='w-full'
                  value={asset.token}
                  onChange={(event) => setToken(event.target.value)}
                >
                  {chain.assets.map((item) => (
                    <NativeSelectOption key={item.token} value={item.token}>
                      {item.symbol}
                    </NativeSelectOption>
                  ))}
                </NativeSelect>
              </div>
            </div>
            <div className='text-muted-foreground space-y-1 text-xs'>
              <p>
                {t('Deposit range')}:{' '}
                <span className='tabular-nums'>
                  {asset.minimum} – {asset.maximum} {asset.symbol}
                </span>
              </p>
              <p>
                {t('USD credit per asset unit')}:{' '}
                <span className='tabular-nums'>{asset.usd_per_unit} USD</span>
              </p>
              <p>
                {t('Required confirmations')}:{' '}
                {formatNumber(chain.confirmations, locale)}
              </p>
              <p className='break-all'>
                {t('Token contract')}:{' '}
                {asset.token === 'native' ? t('Native asset') : asset.token}
              </p>
            </div>
          </>
        )}
        {address ? (
          <div className='flex flex-col gap-4 sm:flex-row sm:items-center'>
            <QRCodeSVG
              value={address.address}
              size={128}
              bgColor='transparent'
              fgColor='currentColor'
              title={t('Deposit address QR code')}
            />
            <div className='min-w-0 flex-1 space-y-2'>
              <Label>{t('Your deposit address')}</Label>
              <code className='block text-sm break-all'>{address.address}</code>
              <CopyButton value={address.address} variant='outline' size='sm'>
                {t('Copy address')}
              </CopyButton>
            </div>
          </div>
        ) : (
          <>
            <Button
              disabled={
                allocate.isPending ||
                !snapshot.config.enabled ||
                !chain ||
                !asset ||
                !snapshot.vault.initialized ||
                !snapshot.vault.unlocked
              }
              onClick={() => allocate.mutate()}
            >
              {allocate.isPending
                ? t('Allocating address')
                : t('Get deposit address')}
            </Button>
            {snapshot.config.enabled && !snapshot.vault.unlocked && (
              <p className='text-muted-foreground text-xs' role='status'>
                {t(
                  'Address allocation is temporarily unavailable. Please try again later.'
                )}
              </p>
            )}
          </>
        )}
      </div>
      <div className='flex items-center justify-between gap-2'>
        <p className='text-muted-foreground text-xs'>
          {t('Latest 100 on-chain deposits')}
        </p>
        <Button
          size='sm'
          variant='outline'
          disabled={options.isFetching || deposits.isFetching}
          onClick={refresh}
        >
          {t('Refresh')}
        </Button>
      </div>
      <CryptoChainDepositTable deposits={deposits.data} chains={chains} />
    </WalletSection>
  )
}
