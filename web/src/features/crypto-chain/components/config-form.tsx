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
import {
  useFieldArray,
  useForm,
  useFormContext,
  type FieldPath,
} from 'react-hook-form'
import { useTranslation } from 'react-i18next'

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
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Switch } from '@/components/ui/switch'

import {
  CRYPTO_CHAIN_NETWORKS,
  cryptoChainConfigDefaults,
  cryptoChainConfigRequest,
  cryptoChainConfigSchema,
  type CryptoChainConfigValues,
} from '../lib/schema'
import type { CryptoChainConfiguration } from '../types'

function ConfigField(props: {
  name: FieldPath<CryptoChainConfigValues>
  label: string
  numeric?: boolean
  secret?: boolean
  disabled: boolean
  placeholder?: string
}) {
  const { t } = useTranslation()
  const form = useFormContext<CryptoChainConfigValues>()
  return (
    <FormField
      control={form.control}
      name={props.name}
      render={({ field }) => {
        const inputProps = {
          ...field,
          value:
            typeof field.value === 'number' || typeof field.value === 'string'
              ? field.value
              : '',
          autoComplete: 'off',
          disabled: props.disabled,
          placeholder: props.placeholder,
          onChange: (event: React.ChangeEvent<HTMLInputElement>) =>
            field.onChange(
              props.numeric ? Number(event.target.value) : event.target.value
            ),
        }
        return (
          <FormItem>
            <FormLabel>{t(props.label)}</FormLabel>
            <FormControl>
              {props.secret ? (
                <PasswordInput {...inputProps} />
              ) : (
                <Input
                  {...inputProps}
                  type={props.numeric ? 'number' : 'text'}
                />
              )}
            </FormControl>
            <FormMessage />
          </FormItem>
        )
      }}
    />
  )
}

function NetworkFields(props: {
  index: number
  disabled: boolean
  onRemove: () => void
}) {
  const { t } = useTranslation()
  const form = useFormContext<CryptoChainConfigValues>()
  const prefix = `chains.${props.index}` as const
  const assets = useFieldArray({
    control: form.control,
    name: `${prefix}.assets`,
  })
  const name = form.watch(`${prefix}.name`)
  const configured = form.watch(`${prefix}.rpc_configured`)
  const numbers = [
    ['confirmations', 'Required confirmations'],
    ['reorg_window', 'Reorg window in blocks'],
    ['start_block', 'First block to scan'],
    ['max_range', 'Blocks per scan'],
    ['max_gas_units', 'Maximum gas units'],
  ] as const
  return (
    <fieldset
      className='space-y-4 rounded-xl border p-4'
      disabled={props.disabled}
    >
      <legend className='px-1 text-sm font-medium'>{name}</legend>
      <div className='flex items-end justify-between gap-3'>
        <FormField
          control={form.control}
          name={`${prefix}.name`}
          render={({ field }) => (
            <FormItem className='min-w-0 flex-1'>
              <FormLabel>{t('Network')}</FormLabel>
              <FormControl>
                <NativeSelect
                  {...field}
                  className='w-full'
                  disabled={props.disabled}
                  onChange={(event) => {
                    const value = event.target
                      .value as keyof typeof CRYPTO_CHAIN_NETWORKS
                    field.onChange(value)
                    form.setValue(
                      `${prefix}.chain_id`,
                      CRYPTO_CHAIN_NETWORKS[value]
                    )
                    form.setValue(`${prefix}.rpc_configured`, false)
                    form.setValue(`${prefix}.rpc_input`, '')
                  }}
                >
                  {Object.entries(CRYPTO_CHAIN_NETWORKS).map(
                    ([network, chainID]) => (
                      <NativeSelectOption key={network} value={network}>
                        {network} ({chainID})
                      </NativeSelectOption>
                    )
                  )}
                </NativeSelect>
              </FormControl>
              <FormMessage />
            </FormItem>
          )}
        />
        <Button
          type='button'
          variant='outline'
          disabled={props.disabled}
          onClick={props.onRemove}
        >
          {t('Remove network')}
        </Button>
      </div>
      <ConfigField
        name={`${prefix}.rpc_input`}
        label='HTTPS RPC endpoints'
        secret
        disabled={props.disabled}
        placeholder={
          configured ? t('Configured; leave blank to keep') : t('Required')
        }
      />
      <p className='text-muted-foreground text-xs'>
        {t(
          'Separate RPC endpoints with commas. Existing credentials stay hidden; leave this field blank to retain them.'
        )}
      </p>
      <div className='grid gap-4 sm:grid-cols-2'>
        {numbers.map(([name, label]) => (
          <ConfigField
            key={name}
            name={`${prefix}.${name}`}
            label={label}
            numeric
            disabled={props.disabled}
          />
        ))}
        <ConfigField
          name={`${prefix}.sweep_to`}
          label='Sweep destination address'
          disabled={props.disabled}
        />
        <ConfigField
          name={`${prefix}.max_gas_price_wei`}
          label='Maximum gas price (wei)'
          disabled={props.disabled}
        />
        <ConfigField
          name={`${prefix}.max_daily_gas_wei`}
          label='Daily gas budget (wei)'
          disabled={props.disabled}
        />
      </div>
      <FormField
        control={form.control}
        name={`${prefix}.instant_credit`}
        render={({ field }) => (
          <FormItem className='flex items-center justify-between gap-3'>
            <div className='space-y-1'>
              <FormLabel>
                {t('Allow provisional credit before final confirmations')}
              </FormLabel>
              <p className='text-muted-foreground text-xs'>
                {t(
                  'Credit within the configured USD limit can be reversed if the chain reorganizes. Disabled by default.'
                )}
              </p>
            </div>
            <FormControl>
              <Switch
                checked={field.value}
                onCheckedChange={field.onChange}
                disabled={props.disabled}
              />
            </FormControl>
            <FormMessage />
          </FormItem>
        )}
      />
      {form.watch(`${prefix}.instant_credit`) && (
        <ConfigField
          name={`${prefix}.instant_credit_usd_max`}
          label='Provisional credit limit (USD)'
          disabled={props.disabled}
        />
      )}
      <FormField
        control={form.control}
        name={`${prefix}.auto_sweep`}
        render={({ field }) => (
          <FormItem className='flex items-center justify-between gap-3'>
            <div className='space-y-1'>
              <FormLabel>
                {t('Automatically sweep credited deposits')}
              </FormLabel>
              <p className='text-muted-foreground text-xs'>
                {t(
                  'Uses the gas wallet when needed and stops at the daily gas budget.'
                )}
              </p>
            </div>
            <FormControl>
              <Switch
                checked={field.value}
                onCheckedChange={field.onChange}
                disabled={props.disabled}
              />
            </FormControl>
            <FormMessage />
          </FormItem>
        )}
      />
      <div className='space-y-3'>
        <h4 className='text-sm font-medium'>{t('Accepted assets')}</h4>
        {assets.fields.map((asset, index) => (
          <div key={asset.id} className='space-y-3 border-t pt-3'>
            <div className='grid gap-3 sm:grid-cols-2'>
              {(
                [
                  ['token', 'Token contract or native'],
                  ['symbol', 'Asset symbol'],
                  ['usd_per_unit', 'USD credit per asset unit'],
                  ['minimum', 'Minimum deposit'],
                  ['maximum', 'Maximum deposit'],
                ] as const
              ).map(([name, label]) => (
                <ConfigField
                  key={name}
                  name={`${prefix}.assets.${index}.${name}`}
                  label={label}
                  disabled={props.disabled}
                />
              ))}
              <ConfigField
                name={`${prefix}.assets.${index}.decimals`}
                label='Token decimals'
                numeric
                disabled={props.disabled}
              />
            </div>
            <Button
              type='button'
              variant='outline'
              size='sm'
              disabled={props.disabled || assets.fields.length <= 1}
              onClick={() => assets.remove(index)}
            >
              {t('Remove asset')}
            </Button>
          </div>
        ))}
        <FormField
          control={form.control}
          name={`${prefix}.assets`}
          render={() => (
            <FormItem>
              <FormMessage />
            </FormItem>
          )}
        />
        <Button
          type='button'
          variant='outline'
          size='sm'
          disabled={props.disabled || assets.fields.length >= 32}
          onClick={() =>
            assets.append({
              token: '',
              symbol: '',
              decimals: 18,
              usd_per_unit: '',
              minimum: '',
              maximum: '',
            })
          }
        >
          {t('Add asset')}
        </Button>
      </div>
    </fieldset>
  )
}

export function CryptoChainConfigForm(props: {
  config: CryptoChainConfiguration
  pending: boolean
  onSave: (config: CryptoChainConfiguration) => Promise<boolean>
}) {
  const { t } = useTranslation()
  const form = useForm<CryptoChainConfigValues>({
    resolver: zodResolver(cryptoChainConfigSchema),
    defaultValues: cryptoChainConfigDefaults(props.config),
  })
  const chains = useFieldArray({ control: form.control, name: 'chains' })
  return (
    <Form {...form}>
      <form
        noValidate
        className='space-y-4'
        onSubmit={form.handleSubmit(async (values) => {
          if (await props.onSave(cryptoChainConfigRequest(values))) {
            form.reset(
              cryptoChainConfigDefaults(cryptoChainConfigRequest(values))
            )
          }
        })}
      >
        <FormField
          control={form.control}
          name='enabled'
          render={({ field }) => (
            <FormItem className='flex items-center justify-between gap-3'>
              <div className='space-y-1'>
                <FormLabel>{t('Enable on-chain deposits')}</FormLabel>
                <p className='text-muted-foreground text-xs'>
                  {t(
                    'Configure networks, assets, confirmation rules and sweep limits before enabling deposits.'
                  )}
                </p>
              </div>
              <FormControl>
                <Switch
                  checked={field.value}
                  onCheckedChange={field.onChange}
                  disabled={props.pending}
                />
              </FormControl>
              <FormMessage />
            </FormItem>
          )}
        />
        {chains.fields.map((chain, index) => (
          <NetworkFields
            key={chain.id}
            index={index}
            disabled={props.pending}
            onRemove={() => chains.remove(index)}
          />
        ))}
        <FormField
          control={form.control}
          name='chains'
          render={() => (
            <FormItem>
              <FormMessage />
            </FormItem>
          )}
        />
        <div className='flex flex-wrap items-center justify-between gap-3'>
          <Button
            type='button'
            variant='outline'
            disabled={
              props.pending ||
              chains.fields.length >= Object.keys(CRYPTO_CHAIN_NETWORKS).length
            }
            onClick={() => {
              const existing = new Set(
                form.getValues('chains').map((chain) => chain.name)
              )
              const name = (
                Object.keys(CRYPTO_CHAIN_NETWORKS) as Array<
                  keyof typeof CRYPTO_CHAIN_NETWORKS
                >
              ).find((value) => !existing.has(value))
              if (!name) return
              chains.append({
                name,
                chain_id: CRYPTO_CHAIN_NETWORKS[name],
                rpc_input: '',
                rpc_configured: false,
                confirmations: 12,
                reorg_window: 64,
                start_block: 0,
                max_range: 1000,
                assets: [
                  {
                    token: 'native',
                    symbol: '',
                    decimals: 18,
                    usd_per_unit: '',
                    minimum: '',
                    maximum: '',
                  },
                ],
                sweep_to: '',
                max_gas_price_wei: '',
                max_gas_units: 21000,
                auto_sweep: false,
                max_daily_gas_wei: '',
                instant_credit: false,
                instant_credit_usd_max: '',
              })
            }}
          >
            {t('Add network')}
          </Button>
          <Button type='submit' disabled={props.pending}>
            {t('Save chain configuration')}
          </Button>
        </div>
      </form>
    </Form>
  )
}
