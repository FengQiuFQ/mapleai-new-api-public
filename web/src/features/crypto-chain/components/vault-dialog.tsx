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
import { zodResolver } from '@hookform/resolvers/zod'
import { useForm, type UseFormReturn } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import type { z } from 'zod'

import { CopyButton } from '@/components/copy-button'
import { Dialog } from '@/components/dialog'
import { PasswordInput } from '@/components/password-input'
import { Button } from '@/components/ui/button'
import {
  Form,
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'

import type { CryptoChainOperationOutcome } from '../hooks/use-chain-operation'
import { cryptoChainUnlockSchema, cryptoChainVaultSchema } from '../lib/schema'
import type { CryptoChainOperation } from '../types'

interface VaultDialogProps {
  mode: 'wallet_import' | 'wallet_rotate' | 'wallet_unlock'
  revision: number
  pending: boolean
  verifying: boolean
  onClose: () => void
  onRun: (request: CryptoChainOperation) => Promise<CryptoChainOperationOutcome>
  onShares: (shares: string[]) => void
}

function WalletImportForm(
  props: VaultDialogProps & {
    form: UseFormReturn<z.infer<typeof cryptoChainVaultSchema>>
  }
) {
  const { t } = useTranslation()
  const form = props.form
  return (
    <Form {...form}>
      <form
        noValidate
        id='chain-vault-form'
        className='space-y-4'
        onSubmit={form.handleSubmit(async (values) => {
          if (props.mode === 'wallet_unlock') return
          const outcome = await props.onRun({
            action: props.mode,
            resource: 'global',
            revision: props.revision,
            ...values,
          })
          if (outcome.status === 'complete') {
            form.reset()
            props.onClose()
            if ('recovery_shares' in outcome.value) {
              props.onShares(outcome.value.recovery_shares)
            }
          }
        })}
      >
        <FormField
          control={form.control}
          name='deposit_mnemonic'
          render={({ field }) => (
            <FormItem>
              <FormLabel>{t('Deposit wallet mnemonic')}</FormLabel>
              <FormControl>
                <PasswordInput
                  {...field}
                  autoComplete='off'
                  spellCheck={false}
                  disabled={props.pending}
                />
              </FormControl>
              <FormMessage />
            </FormItem>
          )}
        />
        <FormField
          control={form.control}
          name='hot_mnemonic'
          render={({ field }) => (
            <FormItem>
              <FormLabel>{t('Gas wallet mnemonic')}</FormLabel>
              <FormControl>
                <PasswordInput
                  {...field}
                  autoComplete='off'
                  spellCheck={false}
                  disabled={props.pending}
                />
              </FormControl>
              <FormMessage />
            </FormItem>
          )}
        />
      </form>
    </Form>
  )
}

function WalletUnlockForm(
  props: VaultDialogProps & {
    form: UseFormReturn<z.infer<typeof cryptoChainUnlockSchema>>
  }
) {
  const { t } = useTranslation()
  const form = props.form
  return (
    <Form {...form}>
      <form
        noValidate
        id='chain-vault-form'
        className='space-y-4'
        onSubmit={form.handleSubmit(async (values) => {
          const outcome = await props.onRun({
            action: 'wallet_unlock',
            resource: 'global',
            revision: props.revision,
            ...values,
          })
          if (outcome.status === 'complete') {
            form.reset()
            props.onClose()
          }
        })}
      >
        <FormField
          control={form.control}
          name='recovery_share'
          render={({ field }) => (
            <FormItem>
              <FormLabel>{t('Recovery share')}</FormLabel>
              <FormControl>
                <PasswordInput
                  {...field}
                  autoComplete='off'
                  spellCheck={false}
                  disabled={props.pending}
                />
              </FormControl>
              <FormMessage />
            </FormItem>
          )}
        />
        <FormField
          control={form.control}
          name='ttl_minutes'
          render={({ field }) => (
            <FormItem>
              <FormLabel>{t('Unlock duration in minutes')}</FormLabel>
              <FormControl>
                <Input
                  {...field}
                  type='number'
                  min={1}
                  max={30}
                  onChange={(event) =>
                    field.onChange(Number(event.target.value))
                  }
                  disabled={props.pending}
                />
              </FormControl>
              <FormMessage />
            </FormItem>
          )}
        />
      </form>
    </Form>
  )
}

export function CryptoChainVaultDialog(props: VaultDialogProps) {
  const { t } = useTranslation()
  const importForm = useForm<z.infer<typeof cryptoChainVaultSchema>>({
    resolver: zodResolver(cryptoChainVaultSchema),
    defaultValues: { deposit_mnemonic: '', hot_mnemonic: '' },
  })
  const unlockForm = useForm<z.infer<typeof cryptoChainUnlockSchema>>({
    resolver: zodResolver(cryptoChainUnlockSchema),
    defaultValues: { recovery_share: '', ttl_minutes: 10 },
  })
  let title = t('Import deposit and gas wallets')
  let description = t(
    'Import two different wallet mnemonics. Recovery shares are displayed once after verification.'
  )
  if (props.mode === 'wallet_unlock') {
    title = t('Unlock wallet vault')
    description = t(
      'Use a recovery share to unlock signing temporarily. The vault locks again when the duration expires.'
    )
  }
  if (props.mode === 'wallet_rotate') {
    title = t('Rotate vault protection')
    description = t(
      'Re-import the same deposit and gas wallet identities. Save the new recovery shares before closing.'
    )
  }
  return (
    <Dialog
      open={!props.verifying}
      onOpenChange={(open) => {
        if (!open && !props.pending) props.onClose()
      }}
      title={title}
      description={description}
      footer={
        <>
          <Button
            variant='outline'
            disabled={props.pending}
            onClick={props.onClose}
          >
            {t('Cancel')}
          </Button>
          <Button
            type='submit'
            form='chain-vault-form'
            disabled={props.pending}
          >
            {t('Verify and continue')}
          </Button>
        </>
      }
    >
      {props.mode === 'wallet_unlock' ? (
        <WalletUnlockForm {...props} form={unlockForm} />
      ) : (
        <WalletImportForm {...props} form={importForm} />
      )}
    </Dialog>
  )
}

export function CryptoChainRecoveryShares(props: {
  shares: string[]
  onClose: () => void
}) {
  const { t } = useTranslation()
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) props.onClose()
      }}
      title={t('Save recovery shares')}
      description={t(
        'These shares are displayed once. Store each share separately. Closing clears this view.'
      )}
      footer={
        <Button onClick={props.onClose}>
          {t('I saved the recovery shares')}
        </Button>
      }
    >
      <div className='space-y-4'>
        {props.shares.map((share, index) => (
          <div key={share} className='space-y-2 rounded-lg border p-3'>
            <p className='text-sm font-medium'>
              {t('Recovery share {{number}}', { number: index + 1 })}
            </p>
            <code className='block text-xs break-all'>{share}</code>
            <CopyButton value={share} variant='outline' size='sm'>
              {t('Copy recovery share')}
            </CopyButton>
          </div>
        ))}
      </div>
    </Dialog>
  )
}
