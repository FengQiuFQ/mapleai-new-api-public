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
import { Link } from '@tanstack/react-router'
import { BadgeCheck, CirclePause, TriangleAlert, Wallet } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Progress } from '@/components/ui/progress'
import { WALLET_SECTION } from '@/features/wallet/constants'
import { toIntlLocale } from '@/i18n/languages'
import { formatCurrencyFromUSD } from '@/lib/currency'
import { cn } from '@/lib/utils'
import { useSystemConfigStore } from '@/stores/system-config-store'

import type { SubsiteApplicationStatus } from './types'

export function SubsiteQualification(props: {
  status: SubsiteApplicationStatus
}) {
  const { t, i18n } = useTranslation()
  useSystemConfigStore((state) => state.config?.currency)
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const money = (amount: number) =>
    formatCurrencyFromUSD(amount, { locale, abbreviate: false })
  const free = props.status.qualification_mode === 'cumulative_recharge'
  const progress =
    props.status.min_total_recharged > 0
      ? Math.min(
          100,
          Math.max(
            0,
            (props.status.total_recharged / props.status.min_total_recharged) *
              100
          )
        )
      : 100
  let blocked = ''
  if (
    !props.status.self_apply_enabled ||
    props.status.block_reason === 'self_apply_disabled'
  ) {
    blocked = t('Subsite applications are currently closed')
  } else if (props.status.block_reason === 'insufficient_balance') {
    blocked = t(
      'Your available balance is {{balance}}. Top up before paying the {{fee}} opening fee.',
      {
        balance: money(props.status.spendable_balance),
        fee: money(props.status.balance_fee),
      }
    )
  } else if (
    !props.status.can_apply &&
    props.status.block_reason !== 'already_applied'
  ) {
    blocked = t('Subsite application is not available for this account')
  }

  return (
    <Card>
      <CardHeader className='gap-3 sm:flex sm:items-start sm:justify-between'>
        <div className='space-y-1.5'>
          <div className='flex flex-wrap items-center gap-2'>
            <CardTitle>
              <h2>{t('Opening requirements and fees')}</h2>
            </CardTitle>
            <Badge variant='outline'>
              {props.status.auto_approve
                ? t('Automatic approval')
                : t('Manual review')}
            </Badge>
          </div>
          <p className='text-muted-foreground text-sm'>
            {props.status.auto_approve
              ? t(
                  'Meet either condition to apply. Qualified applications are approved automatically.'
                )
              : t(
                  'Meet either condition to submit your subsite application for review.'
                )}
          </p>
        </div>
        <div className='flex shrink-0 items-center gap-2 self-start rounded-lg border px-3 py-2 text-sm'>
          <span className='text-muted-foreground'>
            {t('Current available balance')}
          </span>
          <strong className='tabular-nums'>
            {money(props.status.spendable_balance)}
          </strong>
        </div>
      </CardHeader>
      <CardContent className='space-y-4'>
        {props.status.auto_provision_enabled === true && (
          <p className='text-muted-foreground text-sm'>
            {t(
              'After approval, the platform prepares your groups and assigned subdomain. Your website and opening email become available after verification.'
            )}
          </p>
        )}
        <div className='grid gap-4 md:grid-cols-2'>
          <section
            aria-label={t('Free with cumulative top-ups')}
            className={cn(
              'flex min-w-0 flex-col justify-between gap-8 rounded-xl border p-4',
              free && 'border-foreground/40 bg-muted/40'
            )}
          >
            <div className='space-y-2'>
              <div className='flex flex-wrap items-center justify-between gap-2'>
                <h3 className='flex items-center gap-2 font-medium'>
                  <BadgeCheck aria-hidden='true' className='size-4 shrink-0' />
                  {t('Free with cumulative top-ups')}
                </h3>
                <Badge variant='outline'>
                  {free ? t('Qualified') : t('Not yet qualified')}
                </Badge>
              </div>
              <p className='text-muted-foreground text-sm leading-relaxed'>
                {t(
                  'The opening fee is waived once your main-site paid top-ups reach {{threshold}}.',
                  { threshold: money(props.status.min_total_recharged) }
                )}
              </p>
            </div>
            <div className='space-y-2'>
              <div className='flex flex-wrap justify-between gap-2 text-sm'>
                <span className='text-muted-foreground'>
                  {t('Cumulative top-ups')}
                </span>
                <strong className='tabular-nums'>
                  {money(props.status.total_recharged)} /{' '}
                  {money(props.status.min_total_recharged)}
                </strong>
              </div>
              <Progress aria-label={t('Cumulative top-ups')} value={progress} />
            </div>
          </section>
          <section
            aria-label={t('Pay the opening fee')}
            className={cn(
              'flex min-w-0 flex-col justify-between gap-4 rounded-xl border p-4',
              !free && 'border-foreground/40 bg-muted/40'
            )}
          >
            <div className='space-y-2'>
              <div className='flex flex-wrap items-center justify-between gap-2'>
                <h3 className='flex items-center gap-2 font-medium'>
                  <Wallet aria-hidden='true' className='size-4 shrink-0' />
                  {t('Pay the opening fee')}{' '}
                  <span className='tabular-nums'>
                    {money(props.status.balance_fee)}
                  </span>
                </h3>
                <Badge variant='outline'>
                  {free ? t('Backup option') : t('Applies to this application')}
                </Badge>
              </div>
              <p className='text-muted-foreground text-sm leading-relaxed'>
                {t(
                  'Below the top-up threshold, the opening fee is deducted from your balance on submission. It is returned if the application is rejected or the subsite is closed.'
                )}
              </p>
            </div>
            <div className='bg-background flex flex-wrap items-center justify-between gap-2 rounded-lg px-3 py-2 text-sm'>
              <span className='text-muted-foreground'>
                {t('Payable on submission')}
              </span>
              <strong className='tabular-nums'>
                {money(free ? 0 : props.status.balance_fee)}
              </strong>
            </div>
          </section>
        </div>
        {blocked && (
          <Alert
            className={cn(
              props.status.block_reason === 'insufficient_balance' &&
                'border-warning/40 bg-warning/5'
            )}
          >
            {props.status.block_reason === 'insufficient_balance' ? (
              <TriangleAlert aria-hidden='true' />
            ) : (
              <CirclePause aria-hidden='true' />
            )}
            <AlertTitle>{blocked}</AlertTitle>
            {props.status.block_reason === 'insufficient_balance' && (
              <AlertDescription className='mt-2'>
                <Button
                  variant='outline'
                  size='sm'
                  render={
                    <Link
                      to='/wallet'
                      search={{ section: WALLET_SECTION.TOPUP }}
                    />
                  }
                >
                  {t('Top up')}
                </Button>
              </AlertDescription>
            )}
          </Alert>
        )}
      </CardContent>
    </Card>
  )
}
