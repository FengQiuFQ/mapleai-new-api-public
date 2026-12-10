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
import { useQueryClient } from '@tanstack/react-query'
import { CreditCard, Gift, Repeat } from 'lucide-react'
import { useState, useEffect, useCallback, useMemo, useRef } from 'react'
import { useTranslation } from 'react-i18next'

import { SectionPageLayout } from '@/components/layout'
import { Skeleton } from '@/components/ui/skeleton'
import { CryptoChainWalletSection } from '@/features/crypto-chain'
import { CryptoWalletSection } from '@/features/crypto-payments'
import { InvoiceWalletSection } from '@/features/invoices'
import { SELF_BALANCE_QUERY_KEY } from '@/hooks/use-live-balance'
import { useStatus } from '@/hooks/use-status'
import { useSystemConfig } from '@/hooks/use-system-config'
import { getSelf } from '@/lib/api'

import { BalanceCard } from './components/balance-card'
import { CreemConfirmDialog } from './components/dialogs/creem-confirm-dialog'
import { NativePaymentDialog } from './components/dialogs/native-payment-dialog'
import { PaymentConfirmDialog } from './components/dialogs/payment-confirm-dialog'
import { OnlineTopupForm } from './components/online-topup-form'
import { RecentTopups } from './components/recent-topups'
import { RedemptionForm } from './components/redemption-form'
import { SubscriptionPlansCard } from './components/subscription-plans-card'
import { TopupMethodButton } from './components/topup-method-button'
import {
  DEFAULT_DISCOUNT_RATE,
  PAYMENT_TYPES,
  WALLET_SECTION,
  type WalletSection,
} from './constants'
import {
  RECENT_TOPUPS_QUERY_KEY,
  useTopupInfo,
  usePayment,
  useRedemption,
  useCreemPayment,
  useWaffoPayment,
  useWaffoPancakePayment,
} from './hooks'
import {
  getDefaultPaymentType,
  getMinTopupAmount,
  dispatchSelectedPayment,
} from './lib'
import type {
  UserWalletData,
  PaymentMethod,
  PresetAmount,
  CreemProduct,
  WaffoPayMethod,
} from './types'

interface WalletProps {
  /** Legacy payment-return flag; clears transient URL params while history is hidden. */
  initialShowHistory?: boolean
  /** Part of the page to open, chosen from the sidebar */
  section?: WalletSection
  resumeCryptoOrderId?: string
}

/** A top-up method whose form opens inside the balance card */
type TopupFormMethod = 'online' | 'redemption'

const TOPUP_FORM_ID = 'wallet-topup-form'

/** Scroll a page section into view and move focus to it. */
function revealSection(section: HTMLElement | null) {
  section?.scrollIntoView?.({ block: 'start' })
  section?.focus({ preventScroll: true })
}

export function Wallet(props: WalletProps) {
  const { t } = useTranslation()
  const [user, setUser] = useState<UserWalletData | null>(null)
  const [userLoading, setUserLoading] = useState(true)
  const [topupAmount, setTopupAmount] = useState(0)
  const [customAmount, setCustomAmount] = useState(false)
  const [selectedPaymentMethod, setSelectedPaymentMethod] =
    useState<PaymentMethod>()
  const [selectedWaffoMethodIndex, setSelectedWaffoMethodIndex] = useState<
    number | null
  >(null)
  const [paymentLoading, setPaymentLoading] = useState<string | null>(null)
  const [confirmDialogOpen, setConfirmDialogOpen] = useState(false)
  const [activeMethod, setActiveMethod] = useState<TopupFormMethod | null>(null)
  const [redemptionCode, setRedemptionCode] = useState('')
  const [creemDialogOpen, setCreemDialogOpen] = useState(false)
  const [selectedCreemProduct, setSelectedCreemProduct] =
    useState<CreemProduct | null>(null)
  const [subscriptionAvailable, setSubscriptionAvailable] = useState(false)
  const topupFormRef = useRef<HTMLDivElement>(null)
  const subscriptionRef = useRef<HTMLElement>(null)
  const queryClient = useQueryClient()

  const { status } = useStatus()
  const { currency } = useSystemConfig()
  const { topupInfo, presetAmounts, loading: topupLoading } = useTopupInfo()

  // Calculate effective exchange rate - when display type is USD, use rate of 1
  const effectiveUsdExchangeRate = useMemo(() => {
    return currency?.quotaDisplayType === 'USD'
      ? 1
      : currency?.usdExchangeRate || 1
  }, [currency?.quotaDisplayType, currency?.usdExchangeRate])
  const {
    amount: paymentAmount,
    calculating,
    processing,
    calculatePaymentAmount,
    processPayment,
    nativePayment,
    setNativePayment,
  } = usePayment()
  const { redeeming, redeemCode } = useRedemption()
  const { processing: creemProcessing, processCreemPayment } = useCreemPayment()
  const { processing: waffoProcessing, processWaffoPayment } = useWaffoPayment()
  const { processing: pancakeProcessing, processWaffoPancakePayment } =
    useWaffoPancakePayment()

  // Fetch and refresh user data
  const fetchUser = useCallback(async () => {
    try {
      setUserLoading(true)
      const response = await getSelf()
      if (response.success && response.data) {
        setUser(response.data as UserWalletData)
        void queryClient.invalidateQueries({ queryKey: SELF_BALANCE_QUERY_KEY })
      }
    } catch (error) {
      // eslint-disable-next-line no-console
      console.error('Failed to fetch user data:', error)
    } finally {
      setUserLoading(false)
    }
  }, [queryClient])

  useEffect(() => {
    fetchUser()
  }, [fetchUser])

  useEffect(() => {
    if (props.initialShowHistory) {
      window.history.replaceState({}, '', window.location.pathname)
    }
  }, [props.initialShowHistory])

  // Open the part of the page the sidebar entry points at.
  useEffect(() => {
    if (props.section === WALLET_SECTION.TOPUP) {
      setActiveMethod('online')
      window.scrollTo?.({ top: 0 })
    } else if (props.section === WALLET_SECTION.REDEEM) {
      setActiveMethod('redemption')
    }
  }, [props.section])

  // Bring the form of the chosen method into view once it is rendered.
  useEffect(() => {
    if (activeMethod) {
      topupFormRef.current?.scrollIntoView?.({ block: 'nearest' })
    }
  }, [activeMethod])

  // Refresh removed presets without replacing an in-progress custom entry.
  useEffect(() => {
    if (topupLoading || customAmount) return
    const minTopup = getMinTopupAmount(topupInfo)
    if (
      presetAmounts.some(
        (preset) => preset.value === topupAmount && preset.value >= minTopup
      )
    ) {
      return
    }
    const firstPreset = presetAmounts.find((preset) => preset.value >= minTopup)
    const nextAmount = firstPreset?.value || 0
    setTopupAmount(nextAmount)
    setConfirmDialogOpen(false)
    if (nextAmount > 0) {
      calculatePaymentAmount(nextAmount, getDefaultPaymentType(topupInfo))
    }
  }, [
    topupInfo,
    topupLoading,
    presetAmounts,
    topupAmount,
    calculatePaymentAmount,
    customAmount,
  ])

  const hasSelectedAmount = customAmount
    ? Number.isSafeInteger(topupAmount) &&
      topupInfo?.custom_amount_enabled !== false &&
      topupAmount >=
        Math.max(
          getMinTopupAmount(topupInfo),
          topupInfo?.custom_amount_min ?? 1
        ) &&
      topupAmount <= (topupInfo?.custom_amount_max ?? 10)
    : presetAmounts.some((preset) => preset.value === topupAmount)

  // Get current payment type (selected or default)
  const getCurrentPaymentType = useCallback(() => {
    return selectedPaymentMethod?.type || getDefaultPaymentType(topupInfo)
  }, [selectedPaymentMethod, topupInfo])

  // Handle preset selection
  const handleSelectPreset = (preset: PresetAmount) => {
    setCustomAmount(false)
    setTopupAmount(preset.value)
    calculatePaymentAmount(preset.value, getCurrentPaymentType())
  }

  const handleTopupAmountChange = (amount: number) => {
    setCustomAmount(true)
    setTopupAmount(amount)
    setConfirmDialogOpen(false)
    if (
      Number.isSafeInteger(amount) &&
      topupInfo?.custom_amount_enabled !== false &&
      amount >=
        Math.max(
          getMinTopupAmount(topupInfo),
          topupInfo?.custom_amount_min ?? 1
        ) &&
      amount <= (topupInfo?.custom_amount_max ?? 10)
    ) {
      calculatePaymentAmount(amount, getCurrentPaymentType())
    }
  }

  // Handle payment method selection
  const handlePaymentMethodSelect = async (method: PaymentMethod) => {
    setSelectedPaymentMethod(method)
    setSelectedWaffoMethodIndex(null)
    setPaymentLoading(method.type)

    try {
      // Validate minimum topup
      const minTopup = getMinTopupAmount(topupInfo)
      if (!hasSelectedAmount || topupAmount < minTopup) {
        return
      }

      // Calculate payment amount and show confirmation dialog
      await calculatePaymentAmount(topupAmount, method.type)
      setConfirmDialogOpen(true)
    } finally {
      setPaymentLoading(null)
    }
  }

  // Handle payment confirmation
  const handlePaymentConfirm = async () => {
    if (!selectedPaymentMethod || !hasSelectedAmount) return

    const success = await dispatchSelectedPayment(
      selectedPaymentMethod,
      topupAmount,
      selectedWaffoMethodIndex,
      {
        regular: (amount, method) =>
          processPayment(amount, method, customAmount),
        waffo: processWaffoPayment,
        waffoPancake: processWaffoPancakePayment,
      }
    )

    if (success) {
      setConfirmDialogOpen(false)
      await fetchUser()
    }
  }

  // Handle redemption
  const handleRedeem = async () => {
    if (!redemptionCode) return

    const success = await redeemCode(redemptionCode)
    if (success) {
      setRedemptionCode('')
      void queryClient.invalidateQueries({ queryKey: RECENT_TOPUPS_QUERY_KEY })
      await fetchUser()
    }
  }

  // Handle Creem product selection
  const handleCreemProductSelect = (product: CreemProduct) => {
    setSelectedCreemProduct(product)
    setCreemDialogOpen(true)
  }

  // Handle Creem payment confirmation
  const handleCreemConfirm = async () => {
    if (!selectedCreemProduct) return

    const success = await processCreemPayment(selectedCreemProduct.productId)
    if (success) {
      setCreemDialogOpen(false)
      setSelectedCreemProduct(null)
      await fetchUser()
    }
  }

  const handleWaffoMethodSelect = async (
    method: WaffoPayMethod,
    index: number
  ) => {
    if (!hasSelectedAmount) return
    const loadingKey = `waffo-${index}`
    setSelectedPaymentMethod({
      name: method.name,
      type: PAYMENT_TYPES.WAFFO,
      icon: method.icon,
    })
    setSelectedWaffoMethodIndex(index)
    setPaymentLoading(loadingKey)

    try {
      await calculatePaymentAmount(topupAmount, PAYMENT_TYPES.WAFFO)
      setConfirmDialogOpen(true)
    } finally {
      setPaymentLoading(null)
    }
  }

  // Get discount rate for current topup amount
  const getDiscountRate = useCallback(() => {
    return topupInfo?.discount?.[topupAmount] || DEFAULT_DISCOUNT_RATE
  }, [topupInfo, topupAmount])

  const toggleMethod = (method: TopupFormMethod) => {
    setActiveMethod((current) => (current === method ? null : method))
  }

  // A method is offered only when the site has it switched on.
  const onlineEnabled = Boolean(
    topupInfo?.enable_online_topup ||
    topupInfo?.enable_stripe_topup ||
    topupInfo?.enable_waffo_topup ||
    topupInfo?.enable_waffo_pancake_topup ||
    (topupInfo?.enable_creem_topup && topupInfo.creem_products?.length)
  )
  const redemptionEnabled = topupInfo?.enable_redemption !== false
  const hasTopupMethod =
    onlineEnabled || redemptionEnabled || subscriptionAvailable
  const showOnlineForm = activeMethod === 'online' && onlineEnabled
  const showRedemptionForm = activeMethod === 'redemption' && redemptionEnabled

  return (
    <>
      <SectionPageLayout>
        <SectionPageLayout.Title>{t('Wallet')}</SectionPageLayout.Title>
        <SectionPageLayout.Content>
          <div className='mx-auto flex w-full max-w-3xl flex-col gap-6'>
            <BalanceCard user={user} loading={userLoading}>
              <div className='space-y-3'>
                <h4
                  id='wallet-topup-methods'
                  className='text-muted-foreground text-xs font-medium tracking-wide uppercase'
                >
                  {t('Top-up methods')}
                </h4>
                {topupLoading && (
                  <div className='flex flex-wrap gap-2'>
                    <Skeleton className='h-[54px] min-w-52 flex-1' />
                    <Skeleton className='h-[54px] min-w-52 flex-1' />
                  </div>
                )}
                {!topupLoading && !hasTopupMethod && (
                  <p className='text-muted-foreground text-sm'>
                    {t(
                      'No payment methods available. Please contact administrator.'
                    )}
                  </p>
                )}
                {!topupLoading && hasTopupMethod && (
                  <div
                    role='group'
                    aria-labelledby='wallet-topup-methods'
                    className='flex flex-wrap gap-2'
                  >
                    {onlineEnabled && (
                      <TopupMethodButton
                        icon={<CreditCard />}
                        name={t('Online payment')}
                        hint={t('Choose an amount and payment method')}
                        expanded={showOnlineForm}
                        controls={TOPUP_FORM_ID}
                        onSelect={() => toggleMethod('online')}
                      />
                    )}
                    {redemptionEnabled && (
                      <TopupMethodButton
                        icon={<Gift />}
                        name={t('Redemption Code')}
                        hint={t('Add balance with a code')}
                        expanded={showRedemptionForm}
                        controls={TOPUP_FORM_ID}
                        onSelect={() => toggleMethod('redemption')}
                      />
                    )}
                    {subscriptionAvailable && (
                      <TopupMethodButton
                        icon={<Repeat />}
                        name={t('Subscription Plans')}
                        hint={t('Subscribe to a plan for model access')}
                        onSelect={() => revealSection(subscriptionRef.current)}
                      />
                    )}
                  </div>
                )}
              </div>

              {!topupLoading && (showOnlineForm || showRedemptionForm) && (
                <div
                  id={TOPUP_FORM_ID}
                  ref={topupFormRef}
                  className='mt-4 scroll-mb-4 space-y-4 border-t pt-4 sm:mt-5 sm:pt-5'
                >
                  {showOnlineForm && (
                    <OnlineTopupForm
                      topupInfo={topupInfo}
                      presetAmounts={presetAmounts}
                      selectedPreset={
                        !customAmount && hasSelectedAmount ? topupAmount : null
                      }
                      onSelectPreset={handleSelectPreset}
                      topupAmount={topupAmount}
                      onTopupAmountChange={handleTopupAmountChange}
                      paymentAmount={hasSelectedAmount ? paymentAmount : 0}
                      calculating={calculating}
                      onPaymentMethodSelect={handlePaymentMethodSelect}
                      paymentLoading={paymentLoading}
                      priceRatio={(status?.price as number) || 1}
                      usdExchangeRate={effectiveUsdExchangeRate}
                      onCreemProductSelect={handleCreemProductSelect}
                      onWaffoMethodSelect={handleWaffoMethodSelect}
                    />
                  )}
                  {showRedemptionForm && (
                    <>
                      <RedemptionForm
                        code={redemptionCode}
                        onCodeChange={setRedemptionCode}
                        onRedeem={handleRedeem}
                        redeeming={redeeming}
                        topupLink={topupInfo?.topup_link}
                      />
                      <RecentTopups />
                    </>
                  )}
                </div>
              )}
            </BalanceCard>

            <CryptoWalletSection resumeOrderId={props.resumeCryptoOrderId} />

            <CryptoChainWalletSection />

            <InvoiceWalletSection />

            <SubscriptionPlansCard
              topupInfo={topupInfo}
              onAvailabilityChange={setSubscriptionAvailable}
              userQuota={user?.quota}
              onPurchaseSuccess={fetchUser}
              sectionRef={subscriptionRef}
            />
          </div>
        </SectionPageLayout.Content>
      </SectionPageLayout>

      {nativePayment && (
        <NativePaymentDialog
          key={nativePayment.order.order_id}
          session={nativePayment}
          onClose={() => setNativePayment(null)}
          onPaid={async () => {
            await fetchUser()
            void queryClient.invalidateQueries({
              queryKey: RECENT_TOPUPS_QUERY_KEY,
            })
          }}
        />
      )}
      <PaymentConfirmDialog
        open={confirmDialogOpen}
        onOpenChange={setConfirmDialogOpen}
        onConfirm={handlePaymentConfirm}
        topupAmount={topupAmount}
        paymentAmount={paymentAmount}
        paymentMethod={selectedPaymentMethod}
        calculating={calculating}
        processing={processing || waffoProcessing || pancakeProcessing}
        discountRate={getDiscountRate()}
        usdExchangeRate={effectiveUsdExchangeRate}
      />

      <CreemConfirmDialog
        open={creemDialogOpen}
        onOpenChange={setCreemDialogOpen}
        onConfirm={handleCreemConfirm}
        product={selectedCreemProduct}
        processing={creemProcessing}
      />
    </>
  )
}
