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
import { Loader2 } from 'lucide-react'
import { useEffect, useState } from 'react'
import { Trans, useTranslation } from 'react-i18next'

import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Skeleton } from '@/components/ui/skeleton'
import { formatCurrencyFromUSD, isEnglishUSDDisplay } from '@/lib/currency'
import { formatNumber } from '@/lib/format'
import { cn } from '@/lib/utils'

import {
  formatCurrency,
  getDiscountLabel,
  getPaymentIcon,
  getMinTopupAmount,
  calculatePresetPricing,
} from '../lib'
import type {
  PaymentMethod,
  PresetAmount,
  TopupInfo,
  CreemProduct,
  WaffoPayMethod,
} from '../types'
import { CreemProductsSection } from './creem-products-section'
import { PaymentMethodButton } from './payment-method-button'

interface OnlineTopupFormProps {
  topupInfo: TopupInfo | null
  presetAmounts: PresetAmount[]
  selectedPreset: number | null
  onSelectPreset: (preset: PresetAmount) => void
  topupAmount: number
  onTopupAmountChange: (amount: number) => void
  paymentAmount: number
  calculating: boolean
  onPaymentMethodSelect: (method: PaymentMethod) => void
  paymentLoading: string | null
  priceRatio?: number
  usdExchangeRate?: number
  onCreemProductSelect?: (product: CreemProduct) => void
  onWaffoMethodSelect?: (method: WaffoPayMethod, index: number) => void
}

const FIELD_LABEL_CLASS_NAME =
  'text-muted-foreground text-xs font-medium tracking-wide uppercase'

/**
 * Buying balance online: an amount, then a payment method. Choosing a method
 * asks the page to price the amount and confirm the payment.
 */
export function OnlineTopupForm(props: OnlineTopupFormProps) {
  const { t } = useTranslation()
  const topupInfo = props.topupInfo
  const topupAmount = props.topupAmount
  const priceRatio = props.priceRatio ?? 1
  const usdExchangeRate = props.usdExchangeRate ?? 1
  const [localAmount, setLocalAmount] = useState(() =>
    props.selectedPreset === null && topupAmount > 0
      ? topupAmount.toString()
      : ''
  )
  useEffect(() => {
    if (props.selectedPreset !== null) setLocalAmount('')
  }, [props.selectedPreset])
  const hasConfigurableTopup =
    topupInfo?.enable_online_topup ||
    topupInfo?.enable_stripe_topup ||
    topupInfo?.enable_waffo_topup ||
    topupInfo?.enable_waffo_pancake_topup
  const payMethods = topupInfo?.pay_methods
  const hasStandardPaymentMethods =
    Array.isArray(payMethods) && payMethods.length > 0
  const waffoPayMethods = topupInfo?.waffo_pay_methods
  const hasWaffoPaymentMethods =
    Array.isArray(waffoPayMethods) && waffoPayMethods.length > 0
  const onWaffoMethodSelect = props.onWaffoMethodSelect
  const creemProducts = topupInfo?.creem_products
  const onCreemProductSelect = props.onCreemProductSelect
  const minTopup = getMinTopupAmount(topupInfo)
  const customMin = Math.max(minTopup, topupInfo?.custom_amount_min ?? minTopup)
  const customEnabled = topupInfo?.custom_amount_enabled !== false
  const customMax = topupInfo?.custom_amount_max ?? 10
  const validCustomAmount =
    Number.isSafeInteger(topupAmount) &&
    customEnabled &&
    topupAmount >= customMin &&
    topupAmount <= customMax
  const customInvalid =
    props.selectedPreset === null && localAmount !== '' && !validCustomAmount
  const waffoMinTopup = topupInfo?.waffo_min_topup || 0
  const busy =
    !!props.paymentLoading ||
    (props.selectedPreset === null
      ? !validCustomAmount
      : !props.presetAmounts.some((preset) => preset.value === topupAmount))

  return (
    <div className='space-y-5'>
      {hasConfigurableTopup && (
        <>
          {props.presetAmounts.length > 0 && (
            <div className='space-y-2.5'>
              <Label className={FIELD_LABEL_CLASS_NAME}>{t('Amount')}</Label>
              <div className='grid grid-cols-2 gap-2 sm:grid-cols-4'>
                {props.presetAmounts.map((preset) => {
                  const discount =
                    preset.discount ||
                    topupInfo?.discount?.[preset.value] ||
                    1.0
                  const pricing = calculatePresetPricing(
                    preset.value,
                    priceRatio,
                    discount,
                    usdExchangeRate
                  )
                  const selected = props.selectedPreset === preset.value
                  return (
                    <Button
                      key={preset.value}
                      variant='outline'
                      aria-pressed={selected}
                      disabled={
                        !!props.paymentLoading || preset.value < minTopup
                      }
                      className={cn(
                        'flex h-auto min-h-16 flex-col items-start px-3 py-2.5 text-left whitespace-normal',
                        selected
                          ? 'border-foreground bg-foreground/5 dark:border-foreground dark:bg-foreground/10'
                          : 'border-border'
                      )}
                      onClick={() => props.onSelectPreset(preset)}
                    >
                      <div className='flex w-full items-center justify-between gap-2'>
                        <div className='text-base font-semibold tabular-nums'>
                          {isEnglishUSDDisplay()
                            ? formatCurrencyFromUSD(preset.value)
                            : formatNumber(pricing.displayValue)}
                        </div>
                        {pricing.hasDiscount && (
                          <div className='text-foreground text-xs font-medium'>
                            {getDiscountLabel(discount, t)}
                          </div>
                        )}
                      </div>
                      <div className='text-muted-foreground mt-1.5 w-full text-xs font-normal tabular-nums'>
                        {pricing.hasDiscount && pricing.savedAmount > 0 ? (
                          <Trans
                            t={t}
                            i18nKey='Pay {{amount}} <savings>• Save {{saved}}</savings>'
                            values={{
                              amount: formatCurrency(pricing.actualPrice),
                              saved: formatCurrency(pricing.savedAmount),
                            }}
                            components={{
                              savings: <span className='text-foreground' />,
                            }}
                          />
                        ) : (
                          t('Pay {{amount}}', {
                            amount: formatCurrency(pricing.actualPrice),
                          })
                        )}
                      </div>
                    </Button>
                  )
                })}
              </div>
            </div>
          )}

          {customEnabled && customMax >= customMin && (
            <div className='space-y-2.5'>
              <Label htmlFor='topup-amount' className={FIELD_LABEL_CLASS_NAME}>
                {t('Custom Amount')}
                {isEnglishUSDDisplay() && ` (${t('credit')})`}
              </Label>
              <Input
                id='topup-amount'
                type='number'
                inputMode='numeric'
                min={customMin}
                max={customMax}
                step={1}
                value={localAmount}
                aria-invalid={customInvalid || undefined}
                aria-describedby='topup-custom-amount-hint'
                placeholder={t('Minimum {{amount}}', { amount: customMin })}
                className='h-10 text-base tabular-nums'
                disabled={!!props.paymentLoading}
                onChange={(event) => {
                  const value = event.target.value
                  setLocalAmount(value)
                  props.onTopupAmountChange(Number(value))
                }}
              />
              <p
                id='topup-custom-amount-hint'
                className={cn(
                  'text-xs',
                  customInvalid ? 'text-destructive' : 'text-muted-foreground'
                )}
              >
                {t(
                  'Custom amounts: {{min}}–{{max}}. Select a preset for larger amounts.',
                  { min: customMin, max: customMax }
                )}
              </p>
            </div>
          )}

          <div className='bg-muted/40 flex h-10 items-center justify-between gap-3 rounded-lg border px-3'>
            <span className='text-muted-foreground truncate text-xs'>
              {t('Amount to pay:')}
            </span>
            {props.calculating ? (
              <Skeleton className='h-5 w-16' />
            ) : (
              <span className='text-sm font-semibold tabular-nums'>
                {formatCurrency(props.paymentAmount)}
              </span>
            )}
          </div>

          <div className='space-y-2.5'>
            <Label className={FIELD_LABEL_CLASS_NAME}>
              {t('Payment Method')}
            </Label>
            {hasStandardPaymentMethods && (
              <div className='grid grid-cols-2 gap-2 sm:grid-cols-3'>
                {payMethods.map((method) => (
                  <PaymentMethodButton
                    key={method.type}
                    name={method.name}
                    icon={
                      props.paymentLoading === method.type ? (
                        <Loader2 className='h-4 w-4 animate-spin' />
                      ) : (
                        getPaymentIcon(
                          method.type,
                          'h-4 w-4',
                          method.icon,
                          method.name
                        )
                      )
                    }
                    minTopup={Math.max(method.min_topup || 0, minTopup)}
                    topupAmount={topupAmount}
                    busy={busy}
                    onSelect={() => props.onPaymentMethodSelect(method)}
                  />
                ))}
              </div>
            )}
            {!hasStandardPaymentMethods && !hasWaffoPaymentMethods && (
              <Alert>
                <AlertDescription>
                  {t(
                    'No payment methods available. Please contact administrator.'
                  )}
                </AlertDescription>
              </Alert>
            )}
          </div>

          {topupInfo?.enable_waffo_topup &&
            hasWaffoPaymentMethods &&
            onWaffoMethodSelect && (
              <div className='space-y-2.5'>
                <Label className={FIELD_LABEL_CLASS_NAME}>
                  {t('Waffo Payment')}
                </Label>
                <div className='grid grid-cols-2 gap-2 sm:grid-cols-3'>
                  {waffoPayMethods.map((method, index) => {
                    let methodIcon = getPaymentIcon('waffo')
                    if (props.paymentLoading === `waffo-${index}`) {
                      methodIcon = <Loader2 className='h-4 w-4 animate-spin' />
                    } else if (method.icon) {
                      methodIcon = (
                        <img
                          src={method.icon}
                          alt={method.name}
                          className='h-4 w-4 object-contain'
                        />
                      )
                    }

                    return (
                      <PaymentMethodButton
                        key={`${method.payMethodType ?? 'unknown'}-${method.payMethodName ?? method.name}`}
                        name={method.name}
                        icon={methodIcon}
                        minTopup={waffoMinTopup}
                        topupAmount={topupAmount}
                        busy={busy}
                        onSelect={() => onWaffoMethodSelect(method, index)}
                      />
                    )
                  })}
                </div>
              </div>
            )}
        </>
      )}

      {topupInfo?.enable_creem_topup &&
        Array.isArray(creemProducts) &&
        creemProducts.length > 0 &&
        onCreemProductSelect && (
          <div
            className={cn(
              'space-y-2.5',
              hasConfigurableTopup && 'border-t pt-5'
            )}
          >
            <Label className={FIELD_LABEL_CLASS_NAME}>
              {t('Creem Payment')}
            </Label>
            <CreemProductsSection
              products={creemProducts}
              onProductSelect={onCreemProductSelect}
            />
          </div>
        )}
    </div>
  )
}
