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
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import {
  StaticDataTable,
  type StaticDataTableColumn,
} from '@/components/data-table'
import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { toIntlLocale } from '@/i18n/languages'
import { formatQuotaWithCurrency } from '@/lib/currency'
import { formatNumber, formatTimestampToDate } from '@/lib/format'

import { formatCryptoChainAmount } from '../lib/amount'
import type {
  CryptoChainAddress,
  CryptoChainDeposit,
  CryptoChainNetwork,
  CryptoChainSweep,
} from '../types'

export function ChainReference(props: { value: string }) {
  return (
    <span className='inline-flex min-w-0 items-center gap-1'>
      <code className='max-w-44 truncate text-xs' title={props.value}>
        {props.value || '—'}
      </code>
      {props.value && <CopyButton value={props.value} size='sm' />}
    </span>
  )
}

export function CryptoChainStatus(props: { state: string }) {
  const { t } = useTranslation()
  const labels: Record<string, string> = {
    pending: t('Awaiting confirmations'),
    credited: t('Credited'),
    revoked: t('Reversed'),
    dry_run: t('Preview only'),
    prepared: t('Prepared'),
    signed: t('Signed'),
    broadcast: t('Broadcast pending confirmation'),
    swept: t('Swept'),
    funding: t('Awaiting gas funding'),
    reverted: t('Reorganization detected'),
    cancelled: t('Cancelled'),
    manual_review: t('Manual review required'),
  }
  return (
    <StatusBadge
      variant={
        ['credited', 'swept'].includes(props.state) ? 'success' : 'neutral'
      }
      label={labels[props.state] ?? t('Unknown')}
    />
  )
}

export function CryptoChainDepositTable(props: {
  deposits: CryptoChainDeposit[]
  chains: CryptoChainNetwork[]
  admin?: boolean
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const columns: StaticDataTableColumn<CryptoChainDeposit>[] = [
    {
      id: 'transaction',
      header: t('Transaction'),
      cell: (row) => (
        <div className='space-y-1'>
          <ChainReference value={row.tx_hash} />
          <p className='text-muted-foreground text-xs'>
            {row.chain} · {formatTimestampToDate(row.created_at)}
          </p>
          {props.admin && (
            <p className='text-muted-foreground text-xs'>
              {t('User ID')}: {formatNumber(row.user_id, locale)}
            </p>
          )}
        </div>
      ),
    },
    {
      id: 'amount',
      header: t('Deposit amount'),
      cell: (row) => {
        const asset = props.chains
          .find((chain) => chain.name === row.chain)
          ?.assets.find(
            (item) => item.token.toLowerCase() === row.token.toLowerCase()
          )
        return (
          <div className='max-w-64 space-y-1 break-all'>
            <span className='tabular-nums'>
              {formatCryptoChainAmount(row.raw, row.decimals)} {asset?.symbol}
            </span>
            <div>
              <ChainReference value={row.token} />
            </div>
          </div>
        )
      },
    },
    {
      id: 'credit',
      header: t('Wallet credit'),
      cell: (row) => (
        <div className='space-y-1 tabular-nums'>
          <span>{formatQuotaWithCurrency(row.credit_quota, { locale })}</span>
          {row.provisional && (
            <p className='text-muted-foreground text-xs'>
              {t('Provisional credit')}
            </p>
          )}
          {props.admin && row.debt_quota > 0 && (
            <p className='text-destructive text-xs'>
              {t('Outstanding reversal')}:{' '}
              {formatQuotaWithCurrency(row.debt_quota, { locale })}
            </p>
          )}
        </div>
      ),
    },
    {
      id: 'state',
      header: t('Status'),
      cell: (row) => <CryptoChainStatus state={row.state} />,
    },
  ]
  return (
    <StaticDataTable
      columns={columns}
      data={props.deposits}
      getRowKey={(row) => row.id}
      tableProps={{ 'aria-label': t('On-chain deposits') }}
      emptyContent={t('No on-chain deposits yet')}
    />
  )
}

export function CryptoChainAddressTable(props: {
  addresses: CryptoChainAddress[]
  busy: boolean
  onSweep: (address: CryptoChainAddress) => void
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const columns: StaticDataTableColumn<CryptoChainAddress>[] = [
    {
      id: 'user',
      header: t('User ID'),
      cell: (row) => formatNumber(row.user_id, locale),
    },
    {
      id: 'address',
      header: t('Deposit address'),
      cell: (row) => <ChainReference value={row.address} />,
    },
    {
      id: 'state',
      header: t('Status'),
      cell: (row) => (
        <StatusBadge
          variant='neutral'
          label={row.active ? t('Active') : t('Inactive')}
        />
      ),
    },
    {
      id: 'created',
      header: t('Created'),
      cell: (row) => formatTimestampToDate(row.created_at),
    },
    {
      id: 'actions',
      header: t('Actions'),
      cell: (row) => (
        <Button
          variant='outline'
          size='sm'
          disabled={props.busy || !row.active}
          onClick={() => props.onSweep(row)}
        >
          {t('Preview sweep')}
        </Button>
      ),
    },
  ]
  return (
    <StaticDataTable
      columns={columns}
      data={props.addresses}
      getRowKey={(row) => row.id}
      tableProps={{ 'aria-label': t('Allocated deposit addresses') }}
      emptyContent={t('No deposit addresses yet')}
    />
  )
}

export function CryptoChainSweepTable(props: {
  sweeps: CryptoChainSweep[]
  busy: boolean
  resumeEnabled: boolean
  onResume: (job: CryptoChainSweep) => void
  onRevoke: (job: CryptoChainSweep) => void
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const columns: StaticDataTableColumn<CryptoChainSweep>[] = [
    {
      id: 'job',
      header: t('Sweep job'),
      cell: (row) => (
        <div className='space-y-1'>
          <span>
            {formatNumber(row.id, locale)} · {row.chain}
          </span>
          <p className='text-muted-foreground text-xs'>
            {row.kind === 'gas' ? t('Gas funding') : t('Deposit sweep')}
          </p>
          <ChainReference value={row.tx_hash} />
        </div>
      ),
    },
    {
      id: 'source',
      header: t('Source and destination'),
      cell: (row) => (
        <div className='space-y-1'>
          <div>
            <ChainReference value={row.source} />
          </div>
          <div>
            <ChainReference value={row.destination} />
          </div>
        </div>
      ),
    },
    {
      id: 'amount',
      header: t('Base-unit amount'),
      cell: (row) => (
        <div className='max-w-64 space-y-1 break-all'>
          <code className='text-xs'>{row.raw}</code>
          <div>
            <ChainReference value={row.token} />
          </div>
          <p className='text-muted-foreground text-xs'>
            {t('Gas spent (wei)')}: {row.gas_spent || '0'}
          </p>
        </div>
      ),
    },
    {
      id: 'state',
      header: t('Status'),
      cell: (row) => <CryptoChainStatus state={row.state} />,
    },
    {
      id: 'actions',
      header: t('Actions'),
      cell: (row) => (
        <div className='flex flex-wrap gap-2'>
          {['prepared', 'funding', 'signed', 'broadcast'].includes(
            row.state
          ) && (
            <Button
              variant='outline'
              size='sm'
              disabled={props.busy || !props.resumeEnabled}
              onClick={() => props.onResume(row)}
            >
              {t('Resume original sweep')}
            </Button>
          )}
          {row.can_revoke && (
            <Button
              variant='outline'
              size='sm'
              disabled={props.busy}
              onClick={() => props.onRevoke(row)}
            >
              {t('Cancel unsigned sweep')}
            </Button>
          )}
        </div>
      ),
    },
  ]
  return (
    <StaticDataTable
      columns={columns}
      data={props.sweeps}
      getRowKey={(row) => row.id}
      tableProps={{ 'aria-label': t('Sweep jobs') }}
      emptyContent={t('No sweep jobs yet')}
    />
  )
}
