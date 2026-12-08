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
import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import type { CryptoChainOperationOutcome } from '../hooks/use-chain-operation'
import type {
  CryptoChainAddress,
  CryptoChainOperation,
  CryptoChainSnapshot,
  CryptoChainSweep,
} from '../types'
import { ChainReference } from './records'

export function CryptoChainSweepDialog(props: {
  address: CryptoChainAddress
  snapshot: CryptoChainSnapshot
  pending: boolean
  verifying: boolean
  onRun: (request: CryptoChainOperation) => Promise<CryptoChainOperationOutcome>
  onClose: () => void
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const id = useId()
  const [network, setNetwork] = useState('')
  const [token, setToken] = useState('')
  const [plan, setPlan] = useState<CryptoChainSweep | null>(null)
  const chain =
    props.snapshot.config.chains.find((item) => item.name === network) ??
    props.snapshot.config.chains[0]
  const asset =
    chain?.assets.find((item) => item.token === token) ?? chain?.assets[0]
  async function run(dry: boolean) {
    if (!chain || !asset) return
    const outcome = await props.onRun({
      action: 'sweep',
      resource: `chain:${chain.name}`,
      revision: plan?.config_revision ?? props.snapshot.config.revision,
      chain: chain.name,
      address_id: props.address.id,
      token: asset.token,
      dry_run: dry,
    })
    if (outcome.status === 'complete' && 'state' in outcome.value) {
      if (dry) setPlan(outcome.value)
      else props.onClose()
    }
    // Once execution was submitted, recover its persisted job rather than replaying a fresh sweep.
    if (!dry && outcome.status === 'failed' && outcome.submitted) {
      props.onClose()
    }
  }
  return (
    <Dialog
      open={!props.verifying}
      onOpenChange={(open) => {
        if (!open && !props.pending) props.onClose()
      }}
      title={t('Preview and execute sweep')}
      description={t(
        'A preview does not sign or broadcast a transaction. Execution requires a separate verification and checks the final amount, nonce and gas again.'
      )}
      footer={
        <>
          <Button
            variant='outline'
            disabled={props.pending}
            onClick={props.onClose}
          >
            {t('Cancel')}
          </Button>
          {plan ? (
            <Button
              disabled={props.pending || !props.snapshot.vault.unlocked}
              onClick={() => {
                void run(false)
              }}
            >
              {t('Verify and execute sweep')}
            </Button>
          ) : (
            <Button
              disabled={props.pending || !chain || !asset}
              onClick={() => {
                void run(true)
              }}
            >
              {t('Preview sweep')}
            </Button>
          )}
        </>
      }
    >
      <div className='space-y-4'>
        <div className='space-y-1 text-sm'>
          <p>{t('Source address')}</p>
          <ChainReference value={props.address.address} />
        </div>
        {chain && asset && (
          <div className='grid gap-4 sm:grid-cols-2'>
            <div className='space-y-2'>
              <Label htmlFor={`${id}-network`}>{t('Network')}</Label>
              <NativeSelect
                id={`${id}-network`}
                className='w-full'
                value={chain.name}
                disabled={props.pending}
                onChange={(event) => {
                  setNetwork(event.target.value)
                  setToken('')
                  setPlan(null)
                }}
              >
                {props.snapshot.config.chains.map((item) => (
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
                disabled={props.pending}
                onChange={(event) => {
                  setToken(event.target.value)
                  setPlan(null)
                }}
              >
                {chain.assets.map((item) => (
                  <NativeSelectOption key={item.token} value={item.token}>
                    {item.symbol}
                  </NativeSelectOption>
                ))}
              </NativeSelect>
            </div>
          </div>
        )}
        {plan && (
          <dl className='space-y-3 rounded-lg border p-3 text-sm'>
            <div>
              <dt className='text-muted-foreground'>
                {t('Destination address')}
              </dt>
              <dd>
                <ChainReference value={plan.destination} />
              </dd>
            </div>
            <div>
              <dt className='text-muted-foreground'>{t('Base-unit amount')}</dt>
              <dd className='font-mono text-xs break-all'>{plan.raw}</dd>
            </div>
            <div>
              <dt className='text-muted-foreground'>{t('Token contract')}</dt>
              <dd>
                <ChainReference value={plan.token} />
              </dd>
            </div>
            <div>
              <dt className='text-muted-foreground'>{t('Nonce')}</dt>
              <dd className='tabular-nums'>
                {formatNumber(plan.nonce, locale)}
              </dd>
            </div>
            <div>
              <dt className='text-muted-foreground'>{t('Gas price (wei)')}</dt>
              <dd className='font-mono text-xs break-all'>{plan.gas_price}</dd>
            </div>
            <div>
              <dt className='text-muted-foreground'>{t('Gas limit')}</dt>
              <dd className='tabular-nums'>
                {formatNumber(plan.gas_limit, locale)}
              </dd>
            </div>
          </dl>
        )}
      </div>
    </Dialog>
  )
}
