import { useQuery } from '@tanstack/react-query'
import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { useAuthStore } from '@/stores/auth-store'

import { CRYPTO_CHAIN_QUERY_KEY, getCryptoSharedOrders } from './api'
import type { CryptoChainOperationOutcome } from './hooks/use-chain-operation'
import { cryptoSharedConfigSchema } from './lib/schema'
import { sharedOrderStatusLabel } from './lib/shared-order-status'
import { SharedOrderTable } from './shared-orders'
import type {
  CryptoChainConfiguration,
  CryptoChainOperation,
  CryptoSharedConfiguration,
  CryptoSharedOrder,
} from './types'

const defaultShared: CryptoSharedConfiguration = {
  enabled: false,
  chains: {},
  min_amount: '1',
  max_amount: '1000',
  order_ttl_minutes: 15,
  amount_step: '0.0001',
  max_active_orders_per_user: 1,
  user_cooldown_seconds: 30,
  slot_reuse_cooldown_minutes: 15,
  bonus_percent: '0',
}

export function CryptoSharedConfigForm({
  config,
  pending,
  onSave,
}: {
  config: CryptoChainConfiguration
  pending: boolean
  onSave: (config: CryptoChainConfiguration) => Promise<boolean>
}) {
  const { t } = useTranslation()
  const id = useId()
  const [value, setValue] = useState<CryptoSharedConfiguration>(() =>
    structuredClone(config.shared_address ?? defaultShared)
  )
  const [error, setError] = useState('')
  const stringFields = [
    ['min_amount', 'Minimum base amount'],
    ['max_amount', 'Maximum base amount'],
    ['bonus_percent', 'Bonus percent'],
  ] as const
  const numberFields = [
    ['order_ttl_minutes', 'Order lifetime (minutes)'],
    ['max_active_orders_per_user', 'Active orders per user'],
    ['user_cooldown_seconds', 'User cooldown (seconds)'],
    ['slot_reuse_cooldown_minutes', 'Amount slot cooldown (minutes)'],
  ] as const
  return (
    <form
      className='space-y-4'
      onSubmit={(event) => {
        event.preventDefault()
        const parsed = cryptoSharedConfigSchema.safeParse(value)
        if (!parsed.success) {
          setError(t('Check shared deposit settings and receiving addresses'))
          return
        }
        setError('')
        void onSave({
          ...config,
          chains: config.chains.map((chain) => ({ ...chain, rpc: [] })),
          shared_address: parsed.data,
        })
      }}
    >
      <div className='flex items-center gap-3'>
        <Switch
          id={`${id}-enabled`}
          checked={value.enabled}
          disabled={pending}
          onCheckedChange={(enabled) =>
            setValue((current) => ({ ...current, enabled }))
          }
        />
        <Label htmlFor={`${id}-enabled`}>
          {t('Enable shared-address deposits')}
        </Label>
      </div>
      <p className='text-muted-foreground text-sm'>
        {t(
          'Shared receiving addresses work independently of the HD wallet. They never use provisional credit. Keep RPC endpoints while existing orders finish draining.'
        )}
      </p>
      <div className='grid gap-4 sm:grid-cols-2'>
        {stringFields.map(([key, label]) => (
          <div className='space-y-2' key={key}>
            <Label htmlFor={`${id}-${key}`}>{t(label)}</Label>
            <Input
              id={`${id}-${key}`}
              disabled={pending}
              value={value[key]}
              inputMode='decimal'
              onChange={(event) =>
                setValue((current) => ({
                  ...current,
                  [key]: event.target.value,
                }))
              }
            />
          </div>
        ))}
        {numberFields.map(([key, label]) => (
          <div className='space-y-2' key={key}>
            <Label htmlFor={`${id}-${key}`}>{t(label)}</Label>
            <Input
              id={`${id}-${key}`}
              disabled={pending}
              type='number'
              value={value[key]}
              onChange={(event) =>
                setValue((current) => ({
                  ...current,
                  [key]: Number(event.target.value),
                }))
              }
            />
          </div>
        ))}
        <div className='space-y-2'>
          <Label htmlFor={`${id}-step`}>{t('Unique amount step')}</Label>
          <NativeSelect
            id={`${id}-step`}
            value={value.amount_step}
            disabled={pending}
            onChange={(event) => {
              const step = event.target.value
              if (step === '0.01' || step === '0.001' || step === '0.0001') {
                setValue((current) => ({ ...current, amount_step: step }))
              }
            }}
          >
            {['0.01', '0.001', '0.0001'].map((step) => (
              <NativeSelectOption key={step} value={step}>
                {step}
              </NativeSelectOption>
            ))}
          </NativeSelect>
        </div>
      </div>
      {config.chains.map((chain) => {
        const entry = value.chains[chain.name]
        const assets = chain.assets.filter((asset) => asset.token !== 'native')
        const update = (patch: Partial<NonNullable<typeof entry>>) =>
          setValue((current) => ({
            ...current,
            chains: {
              ...current.chains,
              [chain.name]: {
                ...(current.chains[chain.name] ?? {
                  enabled: false,
                  receive_address: '',
                  tokens: [],
                }),
                ...patch,
              },
            },
          }))
        return (
          <fieldset
            key={chain.name}
            className='space-y-3 rounded-xl border p-4'
          >
            <legend className='px-1 text-sm font-medium'>{chain.name}</legend>
            <div className='flex items-center gap-3'>
              <Switch
                id={`${id}-${chain.name}-enabled`}
                disabled={pending || !assets.length}
                checked={entry?.enabled ?? false}
                onCheckedChange={(enabled) => {
                  if (!enabled && entry?.receive_address === '') {
                    setValue((current) => {
                      const chains = { ...current.chains }
                      delete chains[chain.name]
                      return { ...current, chains }
                    })
                    return
                  }
                  update({ enabled })
                }}
              />
              <Label htmlFor={`${id}-${chain.name}-enabled`}>
                {t('Accept shared deposits on this network')}
              </Label>
            </div>
            {!assets.length && (
              <p className='text-muted-foreground text-xs'>
                {t('Configure an ERC-20 asset in the network settings first.')}
              </p>
            )}
            {entry && (
              <>
                <div className='space-y-2'>
                  <Label htmlFor={`${id}-${chain.name}-address`}>
                    {t('Receiving address')}
                  </Label>
                  <Input
                    id={`${id}-${chain.name}-address`}
                    disabled={pending}
                    autoComplete='off'
                    value={entry.receive_address}
                    onChange={(event) =>
                      update({ receive_address: event.target.value.trim() })
                    }
                  />
                </div>
                <div className='space-y-2'>
                  <p className='text-sm font-medium'>{t('Accepted tokens')}</p>
                  <div className='flex flex-wrap gap-4'>
                    {assets.map((asset) => {
                      const checked = entry.tokens.some(
                        (token) =>
                          token.toLowerCase() === asset.token.toLowerCase()
                      )
                      return (
                        <div
                          key={asset.token}
                          className='flex items-center gap-2'
                        >
                          <Checkbox
                            id={`${id}-${chain.name}-${asset.token}`}
                            disabled={pending}
                            checked={checked}
                            onCheckedChange={(next) =>
                              update({
                                tokens:
                                  next === true
                                    ? [
                                        ...entry.tokens.filter(
                                          (token) =>
                                            token.toLowerCase() !==
                                            asset.token.toLowerCase()
                                        ),
                                        asset.token,
                                      ]
                                    : entry.tokens.filter(
                                        (token) =>
                                          token.toLowerCase() !==
                                          asset.token.toLowerCase()
                                      ),
                              })
                            }
                          />
                          <Label htmlFor={`${id}-${chain.name}-${asset.token}`}>
                            {asset.symbol}
                          </Label>
                        </div>
                      )
                    })}
                  </div>
                </div>
              </>
            )}
          </fieldset>
        )
      })}
      {error && (
        <p className='text-destructive text-sm' role='alert'>
          {error}
        </p>
      )}
      <Button type='submit' disabled={pending}>
        {t('Verify and save shared deposits')}
      </Button>
    </form>
  )
}

export function CryptoSharedAdminOrders({
  pending,
  verifying,
  onRun,
}: {
  pending: boolean
  verifying: boolean
  onRun: (
    operation: CryptoChainOperation
  ) => Promise<CryptoChainOperationOutcome>
}) {
  const { t } = useTranslation()
  const id = useId()
  const [status, setStatus] = useState('')
  const [chain, setChain] = useState('')
  const [search, setSearch] = useState('')
  const [offset, setOffset] = useState(0)
  const [selection, setSelection] = useState<{
    order: CryptoSharedOrder
    action: 'shared_confirm' | 'shared_cancel'
  } | null>(null)
  const [hash, setHash] = useState('')
  const [index, setIndex] = useState('')
  const [note, setNote] = useState('')
  const actor = useAuthStore(
    (state) =>
      `${state.auth.user?.id}:${state.auth.session?.sid}:${state.auth.user?.role}:${state.auth.user?.subsite_id}`
  )
  const orders = useQuery({
    queryKey: [
      ...CRYPTO_CHAIN_QUERY_KEY,
      'admin',
      actor,
      'shared',
      status,
      chain,
      search,
      offset,
    ],
    queryFn: ({ signal }) =>
      getCryptoSharedOrders(
        true,
        { status, chain, search, offset, limit: 20 },
        signal
      ),
  })
  const select = (
    order: CryptoSharedOrder,
    action: 'shared_confirm' | 'shared_cancel'
  ) => {
    setSelection({ order, action })
    setHash(order.tx_hash)
    setIndex(order.log_index >= 0 ? String(order.log_index) : '')
    setNote('')
  }
  const valid =
    selection?.action === 'shared_cancel' ||
    (/^0x[0-9a-fA-F]{64}$/.test(hash) &&
      (index === '' ||
        (/^\d+$/.test(index) && Number.isSafeInteger(Number(index)))))
  const submit = async () => {
    if (!selection || !valid || [...note].length > 200) return
    const base = {
      resource: `shared_order:${selection.order.id}` as const,
      order_id: selection.order.id,
      revision: selection.order.version,
      note,
    }
    const result = await onRun(
      selection.action === 'shared_cancel'
        ? { ...base, action: 'shared_cancel' }
        : {
            ...base,
            action: 'shared_confirm',
            tx_hash: hash,
            ...(index === '' ? {} : { log_index: Number(index) }),
          }
    )
    if (
      result.status === 'complete' ||
      (result.status === 'failed' && result.submitted)
    ) {
      setSelection(null)
    }
  }
  return (
    <section className='space-y-4'>
      <h3 className='font-medium'>{t('Shared deposit orders')}</h3>
      <div className='grid gap-3 sm:grid-cols-3'>
        <div className='space-y-2'>
          <Label htmlFor={`${id}-status`}>{t('Status')}</Label>
          <NativeSelect
            id={`${id}-status`}
            value={status}
            onChange={(event) => {
              setStatus(event.target.value)
              setOffset(0)
            }}
          >
            <NativeSelectOption value=''>
              {t('All statuses')}
            </NativeSelectOption>
            {[
              'pending',
              'confirming',
              'paid',
              'expired',
              'cancelled',
              'manual_review',
            ].map((value) => (
              <NativeSelectOption key={value} value={value}>
                {sharedOrderStatusLabel(value, t)}
              </NativeSelectOption>
            ))}
          </NativeSelect>
        </div>
        <div className='space-y-2'>
          <Label htmlFor={`${id}-chain`}>{t('Network')}</Label>
          <Input
            id={`${id}-chain`}
            value={chain}
            onChange={(event) => {
              setChain(event.target.value)
              setOffset(0)
            }}
          />
        </div>
        <div className='space-y-2'>
          <Label htmlFor={`${id}-search`}>
            {t('Order, transaction or address')}
          </Label>
          <Input
            id={`${id}-search`}
            value={search}
            maxLength={128}
            onChange={(event) => {
              setSearch(event.target.value)
              setOffset(0)
            }}
          />
        </div>
      </div>
      {orders.isPending && <LoadingState />}
      {orders.isError && (
        <ErrorState
          title={t('Failed to load shared deposit orders')}
          onRetry={() => {
            void orders.refetch()
          }}
        />
      )}
      {orders.data && !orders.isError && (
        <>
          {orders.data.summary && (
            <div className='text-muted-foreground flex flex-wrap gap-4 text-sm'>
              <span>
                {t('Total credited')}:{' '}
                {orders.data.summary.total_paid_usd ?? '0'} USD
              </span>
              <span>
                {t('Pending orders')}: {orders.data.summary.pending_count ?? 0}
              </span>
              <span>
                {t('Confirming orders')}:{' '}
                {orders.data.summary.confirming_count ?? 0}
              </span>
            </div>
          )}
          <SharedOrderTable
            items={orders.data.items}
            onCancel={(order) => select(order, 'shared_cancel')}
            onConfirm={(order) => select(order, 'shared_confirm')}
            busy={pending}
          />
          <div className='flex justify-end gap-2'>
            <Button
              size='sm'
              variant='outline'
              disabled={!offset}
              onClick={() => setOffset((value) => Math.max(0, value - 20))}
            >
              {t('Previous')}
            </Button>
            <Button
              size='sm'
              variant='outline'
              disabled={offset + 20 >= orders.data.total}
              onClick={() => setOffset((value) => value + 20)}
            >
              {t('Next')}
            </Button>
          </div>
        </>
      )}
      <Dialog
        open={!!selection && !verifying}
        onOpenChange={(open) => {
          if (!open && !pending) setSelection(null)
        }}
        title={
          selection?.action === 'shared_cancel'
            ? t('Cancel deposit order')
            : t('Verify shared deposit transfer')
        }
        description={t(
          'Receipt, token contract, exact amount, receiving address, canonical block time and finality are verified before any wallet credit.'
        )}
        footer={
          <Button
            disabled={pending || !valid || [...note].length > 200}
            onClick={() => {
              void submit()
            }}
          >
            {t('Verify and continue')}
          </Button>
        }
      >
        <div className='space-y-4'>
          <code className='text-xs break-all'>{selection?.order.order_no}</code>
          {selection?.action === 'shared_confirm' && (
            <>
              <div className='space-y-2'>
                <Label htmlFor={`${id}-hash`}>{t('Transaction hash')}</Label>
                <Input
                  id={`${id}-hash`}
                  value={hash}
                  onChange={(event) => setHash(event.target.value.trim())}
                  disabled={pending}
                  autoComplete='off'
                />
              </div>
              <div className='space-y-2'>
                <Label htmlFor={`${id}-index`}>
                  {t('Log index (optional)')}
                </Label>
                <Input
                  id={`${id}-index`}
                  value={index}
                  onChange={(event) => setIndex(event.target.value)}
                  disabled={pending}
                  inputMode='numeric'
                />
                <p className='text-muted-foreground text-xs'>
                  {t(
                    'Specify the exact log index when one transaction contains multiple matching transfers.'
                  )}
                </p>
              </div>
            </>
          )}
          <div className='space-y-2'>
            <Label htmlFor={`${id}-note`}>{t('Note')}</Label>
            <Textarea
              id={`${id}-note`}
              value={note}
              onChange={(event) => setNote(event.target.value)}
              disabled={pending}
            />
            <p className='text-muted-foreground text-xs'>
              {[...note].length} / 200
            </p>
          </div>
        </div>
      </Dialog>
    </section>
  )
}
