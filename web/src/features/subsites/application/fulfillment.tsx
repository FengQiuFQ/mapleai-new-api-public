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
import {
  CircleCheck,
  Clock3,
  ExternalLink,
  Globe,
  Layers3,
  Mail,
  TriangleAlert,
} from 'lucide-react'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import type { SubsiteFulfillment } from '../api'

const openingLabels = {
  queued: 'Opening queued',
  provisioning: 'Preparing your subsite',
  ready: 'Subsite ready',
  failed: 'Subsite setup needs attention',
  paused: 'Subsite setup paused',
} as const

const emailLabels = {
  pending: 'Opening email queued',
  sending: 'Sending opening email',
  sent: 'Opening email sent',
  failed: 'Opening email failed',
  no_recipient: 'No verified recipient for the opening email',
  disabled: 'Opening email disabled',
  uncertain: 'Opening email delivery needs confirmation',
} as const

export function SubsiteFulfillmentPanel(props: {
  fulfillment?: SubsiteFulfillment | null
  onConfigureDomain?: () => void
  onConfigureGroups?: () => void
  actions?: ReactNode
}) {
  const { t, i18n } = useTranslation()
  const fulfillment = props.fulfillment
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  let publicURL = ''
  if (fulfillment?.status === 'ready' && fulfillment.public_url) {
    try {
      const url = new URL(fulfillment.public_url)
      if (
        url.protocol === 'https:' &&
        url.hostname === fulfillment.domain &&
        url.hostname.endsWith('.mapleai.dev') &&
        !url.port &&
        !url.username &&
        !url.password &&
        url.pathname === '/' &&
        !url.search &&
        !url.hash
      ) {
        publicURL = url.href
      }
    } catch {
      // A malformed address is never presented as a usable website.
    }
  }
  let title = t('Subsite opening progress')
  if (fulfillment) title = t(openingLabels[fulfillment.status])
  if (fulfillment?.status === 'ready' && !publicURL) {
    title = t('Preparing your subsite')
  }
  return (
    <Card role='region' aria-label={t('Subsite opening progress')}>
      <CardHeader>
        <div className='flex flex-wrap items-center justify-between gap-3'>
          <CardTitle>
            <h2>{title}</h2>
          </CardTitle>
          {publicURL && (
            <Badge variant='outline'>
              <CircleCheck aria-hidden='true' className='size-3.5' />
              {t('Ready to visit')}
            </Badge>
          )}
        </div>
        <CardDescription>
          {publicURL
            ? t(
                'Your subsite website is ready. Use your existing owner account to manage it.'
              )
            : t('Your subsite address and default groups are being prepared.')}
        </CardDescription>
      </CardHeader>
      <CardContent className='flex flex-col gap-4'>
        {!fulfillment && (
          <p className='text-muted-foreground text-sm'>
            {t(
              'Opening details are not available yet. Refresh to check again.'
            )}
          </p>
        )}
        {fulfillment && (
          <dl className='grid gap-4 sm:grid-cols-3'>
            <div className='min-w-0 rounded-lg border p-4'>
              <dt className='text-muted-foreground flex items-center gap-2 text-sm'>
                <Globe aria-hidden='true' className='size-4 shrink-0' />
                {t('Website address')}
              </dt>
              <dd className='mt-2 flex flex-col gap-1 text-sm'>
                <span className='font-medium break-all'>
                  {fulfillment.domain || t('Waiting for domain setup')}
                </span>
                <span className='text-muted-foreground'>
                  {publicURL
                    ? t('Website available')
                    : t('Waiting for domain and HTTPS verification')}
                </span>
              </dd>
            </div>
            <div className='min-w-0 rounded-lg border p-4'>
              <dt className='text-muted-foreground flex items-center gap-2 text-sm'>
                <Layers3 aria-hidden='true' className='size-4 shrink-0' />
                {t('Default groups')}
              </dt>
              <dd className='mt-2 text-sm font-medium'>
                {fulfillment.groups_initialized
                  ? t('{{groups}} groups initialized', {
                      groups: formatNumber(fulfillment.group_count, locale),
                    })
                  : t('Waiting for group setup')}
              </dd>
            </div>
            <div className='min-w-0 rounded-lg border p-4'>
              <dt className='text-muted-foreground flex items-center gap-2 text-sm'>
                <Mail aria-hidden='true' className='size-4 shrink-0' />
                {t('Opening notification')}
              </dt>
              <dd className='mt-2 text-sm font-medium'>
                {t(emailLabels[fulfillment.email_status])}
              </dd>
              {fulfillment.email_sent_at && (
                <dd className='text-muted-foreground mt-1 text-xs'>
                  {new Date(fulfillment.email_sent_at).toLocaleString(locale)}
                </dd>
              )}
            </div>
          </dl>
        )}
        {fulfillment?.last_error && (
          <Alert>
            <TriangleAlert aria-hidden='true' />
            <AlertTitle>{t('Opening needs attention')}</AlertTitle>
            <AlertDescription className='break-words'>
              {t(fulfillment.last_error)}
            </AlertDescription>
          </Alert>
        )}
        {fulfillment?.next_attempt_at && !publicURL && (
          <p className='text-muted-foreground flex items-start gap-2 text-xs'>
            <Clock3 aria-hidden='true' className='size-4 shrink-0' />
            {t('Next automatic attempt: {{time}}', {
              time: new Date(fulfillment.next_attempt_at).toLocaleString(
                locale
              ),
            })}
          </p>
        )}
        <div className='flex flex-wrap items-center gap-2'>
          {publicURL && (
            <>
              <Button
                role='link'
                render={
                  <a
                    href={publicURL}
                    target='_blank'
                    rel='noopener noreferrer'
                  />
                }
              >
                <ExternalLink aria-hidden='true' className='size-4' />
                {t('Visit subsite')}
              </Button>
              <CopyButton
                value={publicURL}
                aria-label={t('Copy subsite address')}
                variant='outline'
              />
            </>
          )}
          {!publicURL && props.onConfigureDomain && (
            <Button variant='outline' onClick={props.onConfigureDomain}>
              {t('Set up domain')}
            </Button>
          )}
          {!fulfillment?.groups_initialized && props.onConfigureGroups && (
            <Button variant='outline' onClick={props.onConfigureGroups}>
              {t('Set up groups')}
            </Button>
          )}
          {props.actions}
        </div>
        {fulfillment &&
          ['failed', 'no_recipient', 'uncertain'].includes(
            fulfillment.email_status
          ) && (
            <p className='text-muted-foreground text-xs'>
              {t(
                'Email delivery does not change website readiness. Contact platform support if delivery needs attention.'
              )}
            </p>
          )}
      </CardContent>
    </Card>
  )
}

export function SubsiteFulfillmentSummary(props: {
  fulfillment?: SubsiteFulfillment | null
}) {
  const { t } = useTranslation()
  if (!props.fulfillment) return <span>{t('Opening details unavailable')}</span>
  return (
    <div className='flex min-w-0 flex-col gap-1'>
      <span className='font-medium'>
        {t(openingLabels[props.fulfillment.status])}
      </span>
      {props.fulfillment.domain && (
        <span className='break-all'>{props.fulfillment.domain}</span>
      )}
      <span className='text-muted-foreground text-xs'>
        {t(emailLabels[props.fulfillment.email_status])}
      </span>
    </div>
  )
}
