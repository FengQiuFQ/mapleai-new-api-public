import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { QRCodeSVG } from 'qrcode.react'
import { useEffect, useId, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { CopyButton } from '@/components/copy-button'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { WalletSection } from '@/features/wallet/components/wallet-section'
import { handleServerError } from '@/lib/handle-server-error'
import { useAuthStore } from '@/stores/auth-store'

import {
  cancelCryptoSharedOrder,
  createCryptoSharedOrder,
  CRYPTO_CHAIN_QUERY_KEY,
  getCryptoSharedOrders,
  getCryptoSharedOrder,
} from './api'
import { sharedOrderStatusLabel } from './lib/shared-order-status'
import type { CryptoChainConfiguration, CryptoSharedOrder } from './types'

export function SharedOrderTable({
  items,
  onSelect,
  onCancel,
  onConfirm,
  busy = false,
}: {
  items: CryptoSharedOrder[]
  onSelect?: (order: CryptoSharedOrder) => void
  onCancel?: (order: CryptoSharedOrder) => void
  onConfirm?: (order: CryptoSharedOrder) => void
  busy?: boolean
}) {
  const { t } = useTranslation()
  if (!items.length) {
    return (
      <p className='text-muted-foreground text-sm'>
        {t('No shared deposit orders')}
      </p>
    )
  }
  return (
    <div className='overflow-x-auto rounded-xl border'>
      <table className='w-full text-left text-sm'>
        <thead className='bg-muted/40 text-muted-foreground'>
          <tr>
            {[
              t('Order'),
              t('Network / asset'),
              t('Exact amount'),
              t('Credit'),
              t('Status'),
              t('Actions'),
            ].map((label) => (
              <th key={label} className='px-3 py-2 font-medium'>
                {label}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {items.map((row) => (
            <tr key={row.id} className='border-t align-top'>
              <td className='max-w-52 px-3 py-3'>
                <span className='block font-mono text-xs break-all'>
                  {row.order_no}
                </span>
                {row.tx_hash && (
                  <span className='text-muted-foreground mt-1 block font-mono text-xs break-all'>
                    {row.tx_hash}
                  </span>
                )}
              </td>
              <td className='px-3 py-3'>
                {row.chain}
                <span className='text-muted-foreground block text-xs'>
                  {row.token_symbol}
                </span>
              </td>
              <td className='px-3 py-3 font-mono tabular-nums'>
                {row.payable_amount}
              </td>
              <td className='px-3 py-3 tabular-nums'>
                {row.expected_credit} USD
              </td>
              <td className='px-3 py-3'>
                <span>{sharedOrderStatusLabel(row.status, t)}</span>
                {row.status === 'confirming' && (
                  <span className='text-muted-foreground block text-xs'>
                    {row.confirmations} / {row.required_confirmations}
                  </span>
                )}
              </td>
              <td className='px-3 py-3'>
                <div className='flex flex-wrap gap-2'>
                  {onSelect && (
                    <Button
                      size='sm'
                      variant='outline'
                      onClick={() => onSelect(row)}
                    >
                      {t('View')}
                    </Button>
                  )}
                  {onCancel && row.status === 'pending' && !row.tx_hash && (
                    <Button
                      size='sm'
                      variant='outline'
                      disabled={busy}
                      onClick={() => onCancel(row)}
                    >
                      {t('Cancel order')}
                    </Button>
                  )}
                  {onConfirm &&
                    row.status !== 'paid' &&
                    row.status !== 'manual_review' && (
                      <Button
                        size='sm'
                        variant='outline'
                        disabled={busy}
                        onClick={() => onConfirm(row)}
                      >
                        {t('Verify transfer')}
                      </Button>
                    )}
                </div>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

function SharedCheckout({
  order,
  serverTime,
}: {
  order: CryptoSharedOrder
  serverTime: number
}) {
  const { t } = useTranslation()
  const [elapsed, setElapsed] = useState(0)
  useEffect(() => {
    const start = performance.now()
    setElapsed(0)
    const timer = window.setInterval(
      () => setElapsed(Math.floor((performance.now() - start) / 1000)),
      1000
    )
    return () => window.clearInterval(timer)
  }, [serverTime, order.id])
  const remaining = Math.max(0, order.expires_at - serverTime - elapsed)
  const canPay = order.status === 'pending' && !order.tx_hash && remaining > 0
  return (
    <div className='space-y-4 rounded-xl border p-4' aria-live='polite'>
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <h4 className='font-medium'>{t('Shared deposit checkout')}</h4>
        <span className='text-muted-foreground text-sm tabular-nums'>
          {canPay
            ? `${Math.floor(remaining / 60)}:${String(remaining % 60).padStart(2, '0')}`
            : sharedOrderStatusLabel(order.status, t)}
        </span>
      </div>
      {canPay && (
        <p className='text-sm'>
          {t(
            'Send the exact amount below before this order expires. Do not round the amount or reuse an earlier order.'
          )}
        </p>
      )}
      {!canPay && (
        <p className='text-muted-foreground text-sm'>
          {t(
            'Do not send a new transfer for this order. Submitted transfers are checked automatically.'
          )}
        </p>
      )}
      <div className='grid gap-5 sm:grid-cols-[128px_1fr]'>
        {canPay && (
          <QRCodeSVG
            value={order.receive_address}
            size={128}
            bgColor='transparent'
            fgColor='currentColor'
            title={t('Deposit address QR code')}
          />
        )}
        <div className='min-w-0 space-y-3'>
          <div>
            <p className='text-muted-foreground text-xs'>
              {order.chain} · {order.token_symbol}
            </p>
            <p className='mt-1 font-mono text-xl tabular-nums'>
              {order.payable_amount} {order.token_symbol}
            </p>
            <CopyButton
              value={order.payable_amount}
              variant='outline'
              size='sm'
              aria-label={t('Copy exact amount')}
            >
              {t('Copy exact amount')}
            </CopyButton>
          </div>
          <div>
            <p className='text-muted-foreground text-xs'>
              {t('Receiving address')}
            </p>
            <code className='block text-xs break-all'>
              {order.receive_address}
            </code>
            <CopyButton
              value={order.receive_address}
              variant='outline'
              size='sm'
              aria-label={t('Copy address')}
            >
              {t('Copy address')}
            </CopyButton>
          </div>
        </div>
      </div>
      <p className='text-muted-foreground text-xs break-all'>
        {t('Token contract')}: {order.token_contract}
      </p>
      <div className='grid gap-2 text-sm sm:grid-cols-2'>
        <p>
          {t('Expected wallet credit')}:{' '}
          <span className='tabular-nums'>{order.expected_credit} USD</span>
        </p>
        <p>
          {t('Required confirmations')}: {order.required_confirmations}
        </p>
        <p>
          {t('Frozen credit rate')}: {order.credit_rate}
        </p>
        <p>
          {t('Bonus')}: {order.credit_bonus_percent}%
        </p>
      </div>
      {order.tx_hash && (
        <p className='text-muted-foreground font-mono text-xs break-all'>
          {order.tx_hash}
        </p>
      )}
    </div>
  )
}

export function CryptoSharedWalletSection({
  config,
}: {
  config: CryptoChainConfiguration
}) {
  const { t } = useTranslation()
  const id = useId()
  const client = useQueryClient()
  const actor = useAuthStore(
    (state) =>
      `${state.auth.user?.id ?? ''}:${state.auth.session?.sid ?? ''}:${state.auth.user?.role ?? ''}:${state.auth.user?.subsite_id ?? ''}`
  )
  const [network, setNetwork] = useState('')
  const [token, setToken] = useState('')
  const [amount, setAmount] = useState('')
  const [page, setPage] = useState(0)
  const [selected, setSelected] = useState<number | null>(null)
  const [cancelling, setCancelling] = useState<CryptoSharedOrder | null>(null)
  const orders = useQuery({
    queryKey: [...CRYPTO_CHAIN_QUERY_KEY, 'user', actor, 'shared', page],
    queryFn: ({ signal }) =>
      getCryptoSharedOrders(false, { offset: page * 20, limit: 20 }, signal),
    refetchInterval: 15000,
  })
  const active = useQuery({
    queryKey: [...CRYPTO_CHAIN_QUERY_KEY, 'user', actor, 'shared-active'],
    queryFn: ({ signal }) =>
      getCryptoSharedOrders(false, { active: true }, signal),
    refetchInterval: 10000,
  })
  const checkoutId = selected ?? active.data?.items[0]?.id
  const details = useQuery({
    queryKey: [
      ...CRYPTO_CHAIN_QUERY_KEY,
      'user',
      actor,
      'shared-order',
      checkoutId,
    ],
    queryFn: ({ signal }) => getCryptoSharedOrder(checkoutId ?? 0, signal),
    enabled: checkoutId !== undefined && checkoutId !== null,
    refetchInterval: 5000,
  })
  const refresh = () =>
    client.invalidateQueries({ queryKey: CRYPTO_CHAIN_QUERY_KEY })
  const create = useMutation({
    mutationFn: createCryptoSharedOrder,
    retry: false,
    onError: (error) => handleServerError(error),
    onSuccess: async ({ order }) => {
      setSelected(order.id)
      setPage(0)
      await refresh()
    },
  })
  const cancel = useMutation({
    mutationFn: cancelCryptoSharedOrder,
    retry: false,
    onError: (error) => handleServerError(error),
    onSuccess: async () => {
      setCancelling(null)
      await refresh()
    },
  })
  if (orders.isPending || active.isPending) return <LoadingState />
  if (orders.isError || active.isError) {
    return (
      <ErrorState
        title={t('Failed to load shared deposit orders')}
        onRetry={() => {
          void refresh()
        }}
      />
    )
  }
  const shared = config.shared_address
  const networks = config.chains.filter(
    (chain) => shared?.enabled && shared.chains[chain.name]?.enabled
  )
  const chain = networks.find((item) => item.name === network) ?? networks[0]
  const assets =
    chain?.assets.filter((asset) =>
      shared?.chains[chain.name]?.tokens.some(
        (item) => item.toLowerCase() === asset.token.toLowerCase()
      )
    ) ?? []
  const asset = assets.find((item) => item.token === token) ?? assets[0]
  const all = [...active.data.items, ...orders.data.items]
  const checkout =
    details.data?.order ??
    all.find((item) => item.id === selected) ??
    active.data.items[0]
  if (!shared?.enabled && !orders.data.total && !active.data.total) return null
  return (
    <WalletSection
      headingId={`${id}-title`}
      title={t('Shared-address deposits')}
      description={t(
        'Create an order and pay its exact token amount. Wallet credit follows final chain confirmation.'
      )}
    >
      {shared?.enabled && chain && asset && (
        <form
          className='space-y-4 rounded-xl border p-4'
          onSubmit={(event) => {
            event.preventDefault()
            if (/^\d+(\.\d{1,2})?$/.test(amount)) {
              create.mutate({ chain: chain.name, token: asset.token, amount })
            }
          }}
        >
          <div className='grid gap-3 sm:grid-cols-3'>
            <div className='space-y-2'>
              <Label htmlFor={`${id}-network`}>{t('Network')}</Label>
              <NativeSelect
                id={`${id}-network`}
                value={chain.name}
                onChange={(event) => {
                  setNetwork(event.target.value)
                  setToken('')
                }}
              >
                {networks.map((item) => (
                  <NativeSelectOption key={item.name} value={item.name}>
                    {item.name}
                  </NativeSelectOption>
                ))}
              </NativeSelect>
            </div>
            <div className='space-y-2'>
              <Label htmlFor={`${id}-token`}>{t('Asset')}</Label>
              <NativeSelect
                id={`${id}-token`}
                value={asset.token}
                onChange={(event) => setToken(event.target.value)}
              >
                {assets.map((item) => (
                  <NativeSelectOption key={item.token} value={item.token}>
                    {item.symbol}
                  </NativeSelectOption>
                ))}
              </NativeSelect>
            </div>
            <div className='space-y-2'>
              <Label htmlFor={`${id}-amount`}>{t('Base amount')}</Label>
              <Input
                id={`${id}-amount`}
                value={amount}
                onChange={(event) => setAmount(event.target.value)}
                inputMode='decimal'
                pattern='\d+(\.\d{1,2})?'
                required
                autoComplete='off'
                placeholder={`${shared.min_amount} – ${shared.max_amount}`}
              />
            </div>
          </div>
          <p className='text-muted-foreground text-xs'>
            {t(
              'The checkout assigns a small unique fractional amount. Transfer only the displayed final amount.'
            )}
          </p>
          <Button
            disabled={create.isPending || !/^\d+(\.\d{1,2})?$/.test(amount)}
            type='submit'
          >
            {create.isPending ? t('Creating order') : t('Create deposit order')}
          </Button>
        </form>
      )}
      {checkout && (
        <SharedCheckout
          key={checkout.id}
          order={checkout}
          serverTime={Math.max(
            active.data.server_time,
            orders.data.server_time,
            details.data?.server_time ?? 0
          )}
        />
      )}
      <div className='flex items-center justify-between gap-2'>
        <h4 className='font-medium'>{t('Deposit order history')}</h4>
        <Button
          size='sm'
          variant='outline'
          onClick={() => {
            void refresh()
          }}
          disabled={orders.isFetching || active.isFetching}
        >
          {t('Refresh')}
        </Button>
      </div>
      <SharedOrderTable
        items={orders.data.items}
        busy={cancel.isPending}
        onSelect={(row) => setSelected(row.id)}
        onCancel={setCancelling}
      />
      <div className='flex justify-end gap-2'>
        <Button
          size='sm'
          variant='outline'
          disabled={page === 0}
          onClick={() => setPage((value) => value - 1)}
        >
          {t('Previous')}
        </Button>
        <Button
          size='sm'
          variant='outline'
          disabled={(page + 1) * 20 >= orders.data.total}
          onClick={() => setPage((value) => value + 1)}
        >
          {t('Next')}
        </Button>
      </div>
      <ConfirmDialog
        open={!!cancelling}
        onOpenChange={(open) => {
          if (!open && !cancel.isPending) setCancelling(null)
        }}
        title={t('Cancel deposit order')}
        desc={t(
          'Only an order without a detected transfer can be cancelled. Its payment amount stays reserved until the original expiry and cooldown end.'
        )}
        isLoading={cancel.isPending}
        handleConfirm={() => {
          if (cancelling) cancel.mutate(cancelling.id)
        }}
      />
    </WalletSection>
  )
}
