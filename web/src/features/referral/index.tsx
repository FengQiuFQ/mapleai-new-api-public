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
import { ArrowRightLeft } from 'lucide-react'
import { useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { SectionPageLayout } from '@/components/layout'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Skeleton } from '@/components/ui/skeleton'
import { useProfile } from '@/features/profile/hooks/use-profile'
import { TransferDialog } from '@/features/wallet/components/dialogs/transfer-dialog'
import { useAffiliate, useTopupInfo } from '@/features/wallet/hooks'
import { SELF_BALANCE_QUERY_KEY } from '@/hooks/use-live-balance'
import { useStatus } from '@/hooks/use-status'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber, formatQuota } from '@/lib/format'
import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

type StatTileProps = {
  /** Already translated */
  label: string
  value: ReactNode
  /** Already translated */
  note?: string
}

function StatTile(props: StatTileProps) {
  return (
    <div className='bg-card rounded-xl border p-4 sm:p-5'>
      <dt className='text-muted-foreground text-xs'>{props.label}</dt>
      <dd className='mt-2 truncate text-2xl font-semibold tracking-tight tabular-nums'>
        {props.value}
      </dd>
      {props.note && (
        <p className='text-muted-foreground mt-1 text-xs'>{props.note}</p>
      )}
    </div>
  )
}

type PanelProps = {
  /** id given to the heading; the panel is labelled by it */
  headingId: string
  /** Already translated */
  title: string
  className?: string
  children: ReactNode
}

function Panel(props: PanelProps) {
  return (
    <section
      aria-labelledby={props.headingId}
      className={`bg-card rounded-xl border p-4 sm:p-5 ${props.className ?? ''}`}
    >
      <h2 id={props.headingId} className='text-sm font-semibold'>
        {props.title}
      </h2>
      {props.children}
    </section>
  )
}

/** The referral programme: what it pays, what to share, and the transfer. */
export function Referral() {
  const { t, i18n } = useTranslation()
  const { status } = useStatus()
  const { profile, loading: profileLoading, refreshProfile } = useProfile()
  const {
    affiliateCode,
    affiliateLink,
    loading: affiliateLoading,
    transferQuota,
    transferring,
  } = useAffiliate()
  const { topupInfo } = useTopupInfo()
  const quotaPerUnit = useSystemConfigStore(
    (state) => state.config.currency.quotaPerUnit
  )
  const [transferOpen, setTransferOpen] = useState(false)
  const queryClient = useQueryClient()

  const inviterReward = status?.quota_for_inviter ?? 0
  const inviteeReward = status?.quota_for_invitee ?? 0
  const rebateRate = status?.referral_rebate_rate_percent ?? 0
  const minimumTransfer = Math.ceil(
    quotaPerUnit > 0 ? quotaPerUnit : DEFAULT_CURRENCY_CONFIG.quotaPerUnit
  )
  const invited = profile?.aff_count ?? 0
  const available = profile?.aff_quota ?? 0
  const earned = profile?.aff_history_quota ?? 0
  const complianceConfirmed = topupInfo?.payment_compliance_confirmed !== false
  const canTransfer = complianceConfirmed && available >= minimumTransfer
  const loading = profileLoading || affiliateLoading
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  let rewardLabel = t('Reward per invite')
  let rewardValue = inviterReward > 0 ? formatQuota(inviterReward) : '—'
  let rewardNote = t('Paid when someone registers with your link.')
  if (rebateRate > 0) {
    rewardLabel = t('Top-up rebate rate')
    rewardValue = `${formatNumber(rebateRate, locale)}%`
    rewardNote = t('Earn rewards after invited users complete payment.')
  }

  const steps = [
    t(
      'Share your invite link or code. Accounts registered through it are linked to you.'
    ),
  ]
  if (rebateRate > 0) {
    steps.push(
      t('Earn {{rate}}% of invited users’ actual paid top-ups.', {
        rate: formatNumber(rebateRate, locale),
      }),
      t(
        'Rebates are added after payment is confirmed. Bonus credits do not count; refunds reverse the corresponding rebate.'
      )
    )
  }
  if (inviterReward > 0) {
    steps.push(
      t('Each linked account adds {{amount}} to your rewards.', {
        amount: formatQuota(inviterReward),
      })
    )
  } else if (rebateRate === 0) {
    steps.push(t('The reward for each linked account is set by the site.'))
  }
  if (inviteeReward > 0) {
    steps.push(
      t('The people you invite get {{amount}} when they register.', {
        amount: formatQuota(inviteeReward),
      })
    )
  }
  steps.push(
    t('Move rewards to your balance at any time, from {{amount}} up.', {
      amount: formatQuota(minimumTransfer),
    }),
    t(
      'Rewards can only be added to this account balance and cannot be withdrawn.'
    )
  )

  let transferNote: string
  if (!complianceConfirmed) {
    transferNote = t(
      'Referral reward transfer is disabled until the administrator confirms compliance terms.'
    )
  } else if (available >= minimumTransfer) {
    transferNote = t('Move affiliate rewards to your main balance')
  } else {
    transferNote = t('Nothing to transfer yet.')
  }

  const handleTransfer = async (amount: number) => {
    const success = await transferQuota(amount)
    if (success) {
      await refreshProfile()
      void queryClient.invalidateQueries({ queryKey: SELF_BALANCE_QUERY_KEY })
    }
    return success
  }

  return (
    <>
      <SectionPageLayout>
        <SectionPageLayout.Title>
          {t('Referral rewards')}
        </SectionPageLayout.Title>
        <SectionPageLayout.Content>
          <div className='mx-auto w-full max-w-5xl space-y-4'>
            <dl className='grid gap-3 sm:grid-cols-2 lg:grid-cols-4'>
              <StatTile
                label={rewardLabel}
                value={rewardValue}
                note={rewardNote}
              />
              <StatTile
                label={t('People invited')}
                value={
                  loading ? (
                    <Skeleton className='h-8 w-12' />
                  ) : (
                    formatNumber(invited, locale)
                  )
                }
              />
              <StatTile
                label={t('Ready to transfer')}
                value={
                  loading ? (
                    <Skeleton className='h-8 w-20' />
                  ) : (
                    formatQuota(available)
                  )
                }
              />
              <StatTile
                label={t('Earned in total')}
                value={
                  loading ? (
                    <Skeleton className='h-8 w-20' />
                  ) : (
                    formatQuota(earned)
                  )
                }
              />
            </dl>

            <section
              aria-label={t('Invite link')}
              className='bg-card grid overflow-hidden rounded-xl border md:grid-cols-[minmax(0,2fr)_minmax(0,3fr)]'
            >
              <div className='space-y-2 p-4 sm:p-5'>
                <h2 className='text-muted-foreground text-xs'>
                  {t('Your invite code')}
                </h2>
                {loading ? (
                  <Skeleton className='h-9 w-36' />
                ) : (
                  <div className='flex items-center gap-2'>
                    <span className='font-mono text-2xl font-semibold tracking-wider'>
                      {affiliateCode || '—'}
                    </span>
                    {affiliateCode && (
                      <CopyButton
                        value={affiliateCode}
                        variant='outline'
                        className='size-8'
                        tooltip={t('Copy invite code')}
                        aria-label={t('Copy invite code')}
                      />
                    )}
                  </div>
                )}
              </div>
              <div className='space-y-2 border-t p-4 sm:p-5 md:border-s md:border-t-0'>
                <h2 className='text-muted-foreground text-xs'>
                  {t('Invite link')}
                </h2>
                {loading ? (
                  <Skeleton className='h-9 w-full' />
                ) : (
                  <div className='flex items-center gap-2'>
                    <Input
                      value={affiliateLink}
                      readOnly
                      aria-label={t('Invite link')}
                      className='min-w-0 flex-1 font-mono text-xs'
                    />
                    <CopyButton
                      value={affiliateLink}
                      variant='outline'
                      className='size-9'
                      tooltip={t('Copy invite link')}
                      aria-label={t('Copy invite link')}
                    />
                  </div>
                )}
                <p className='text-muted-foreground text-xs tabular-nums'>
                  {t('{{count}} invited · {{amount}} earned', {
                    count: invited,
                    amount: formatQuota(earned),
                  })}
                </p>
              </div>
            </section>

            <div className='grid gap-4 lg:grid-cols-[minmax(0,3fr)_minmax(0,2fr)]'>
              <Panel headingId='referral-how' title={t('How it works')}>
                <ol className='mt-3 space-y-3'>
                  {steps.map((step, index) => (
                    <li key={step} className='flex gap-3 text-sm'>
                      <span
                        aria-hidden='true'
                        className='text-muted-foreground flex size-6 shrink-0 items-center justify-center rounded-full border text-xs tabular-nums'
                      >
                        {index + 1}
                      </span>
                      <span className='pt-0.5'>{step}</span>
                    </li>
                  ))}
                </ol>
              </Panel>

              <Panel
                headingId='referral-transfer'
                title={t('Move rewards to balance')}
                className='flex flex-col'
              >
                <div className='mt-3 text-3xl font-semibold tracking-tight tabular-nums'>
                  {loading ? (
                    <Skeleton className='h-9 w-24' />
                  ) : (
                    formatQuota(available)
                  )}
                </div>
                <p
                  id='referral-transfer-note'
                  className='text-muted-foreground mt-1 text-xs'
                >
                  {transferNote}
                </p>
                <Button
                  className='mt-4 self-start'
                  onClick={() => setTransferOpen(true)}
                  disabled={loading || !canTransfer}
                  aria-describedby='referral-transfer-note'
                >
                  <ArrowRightLeft />
                  {t('Transfer to Balance')}
                </Button>
              </Panel>
            </div>
          </div>
        </SectionPageLayout.Content>
      </SectionPageLayout>

      <TransferDialog
        open={transferOpen}
        onOpenChange={setTransferOpen}
        onConfirm={handleTransfer}
        availableQuota={available}
        transferring={transferring}
      />
    </>
  )
}
