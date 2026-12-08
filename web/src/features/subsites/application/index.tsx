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
import { Send } from 'lucide-react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { z } from 'zod'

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
import {
  Form,
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'
import { toIntlLocale } from '@/i18n/languages'
import { formatCurrencyFromUSD } from '@/lib/currency'
import { useSystemConfigStore } from '@/stores/system-config-store'

import { ResourceState } from '../components/resource-table'
import type { useSubsiteAction } from '../hooks/use-subsite-action'
import { useSubsiteResource } from '../hooks/use-subsite-resource'
import { SubsiteQualification } from './qualification'
import type { SubsiteApplicationStatus } from './types'

const applicationSchema = z.object({
  site_name: z
    .string()
    .trim()
    .min(1, 'This field is required')
    .refine((value) => [...value].length <= 120, 'Value is too long'),
  reason: z
    .string()
    .trim()
    .min(1, 'This field is required')
    .refine((value) => [...value].length <= 1000, 'Value is too long'),
})

type Actions = Pick<ReturnType<typeof useSubsiteAction>, 'run' | 'busy'>

export function SubsiteApplicationSection(props: { actions: Actions }) {
  const { t, i18n } = useTranslation()
  useSystemConfigStore((state) => state.config?.currency)
  const query = useSubsiteResource<SubsiteApplicationStatus>(
    '/subsite/application/status'
  )
  const form = useForm<z.infer<typeof applicationSchema>>({
    resolver: zodResolver(applicationSchema),
    defaultValues: { site_name: '', reason: '' },
  })
  const status = query.data
  const pending =
    status?.application?.status === 'pending' ||
    status?.application?.status === 'approved'
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const fee = formatCurrencyFromUSD(status?.balance_fee ?? 0, {
    locale,
    abbreviate: false,
  })
  const free = status?.required_fee_quota === 0
  let submitLabel = t('Submit application')
  if (status?.auto_approve) {
    submitLabel = t('Open subsite for free')
  }
  if (!free) {
    submitLabel = status?.auto_approve
      ? t('Pay {{fee}} and open now', { fee })
      : t('Pay {{fee}} and submit application', { fee })
  }
  const submit = form.handleSubmit(async (values) => {
    if (!status?.can_apply || props.actions.busy || query.isFetching) return
    const saved = await props.actions.run({
      method: 'post',
      path: '/subsite/application',
      body: {
        ...values,
        policy_revision: status.policy_revision,
        expected_fee_quota: status.required_fee_quota,
      },
    })
    if (!saved) void query.refetch()
  })
  return (
    <ResourceState query={query}>
      {status && (
        <div className='mx-auto w-full max-w-5xl space-y-6'>
          <SubsiteQualification status={status} />
          {status.application && (
            <Alert>
              <AlertTitle className='flex flex-wrap items-center gap-2'>
                {pending
                  ? t('Application submitted')
                  : t('Previous application')}
                <Badge variant='outline'>{t(status.application.status)}</Badge>
              </AlertTitle>
              <AlertDescription className='mt-2 space-y-1'>
                <p className='text-foreground font-medium break-words'>
                  {status.application.site_name}
                </p>
                <p className='break-words whitespace-pre-wrap'>
                  {status.application.review_note || status.application.reason}
                </p>
                {status.application.status === 'pending' && (
                  <p>
                    {t(
                      'Your application is being reviewed. You do not need to submit it again.'
                    )}
                  </p>
                )}
              </AlertDescription>
            </Alert>
          )}
          {!pending && (
            <Card>
              <CardHeader>
                <CardTitle>
                  <h2>{t('Subsite application')}</h2>
                </CardTitle>
                <CardDescription>
                  {status.auto_approve
                    ? t(
                        'Enter a clear site name and opening reason. Your workspace opens automatically after submission.'
                      )
                    : t(
                        'Enter a clear site name and opening reason for review.'
                      )}
                </CardDescription>
              </CardHeader>
              <CardContent>
                <Form {...form}>
                  <form
                    aria-label={t('Subsite application')}
                    onSubmit={submit}
                    className='space-y-5'
                  >
                    <FormField
                      control={form.control}
                      name='site_name'
                      render={({ field }) => (
                        <FormItem>
                          <div className='flex items-center justify-between gap-2'>
                            <FormLabel>{t('Site name')}</FormLabel>
                            <span className='text-muted-foreground text-xs tabular-nums'>
                              {[...field.value].length}/120
                            </span>
                          </div>
                          <FormControl>
                            <Input
                              {...field}
                              required
                              disabled={!status.can_apply || props.actions.busy}
                              placeholder={t('For example: Maple AI Platform')}
                            />
                          </FormControl>
                          <FormMessage />
                        </FormItem>
                      )}
                    />
                    <FormField
                      control={form.control}
                      name='reason'
                      render={({ field }) => (
                        <FormItem>
                          <div className='flex items-center justify-between gap-2'>
                            <FormLabel>{t('Application reason')}</FormLabel>
                            <span className='text-muted-foreground text-xs tabular-nums'>
                              {[...field.value].length}/1000
                            </span>
                          </div>
                          <FormControl>
                            <Textarea
                              {...field}
                              required
                              rows={4}
                              className='min-h-28'
                              disabled={!status.can_apply || props.actions.busy}
                              placeholder={t(
                                'Describe your business, expected users, or operating plan'
                              )}
                            />
                          </FormControl>
                          <FormMessage />
                        </FormItem>
                      )}
                    />
                    <div className='flex flex-col gap-4 border-t pt-4 sm:flex-row sm:items-center sm:justify-between'>
                      <p className='text-muted-foreground text-xs leading-relaxed'>
                        {free
                          ? t(
                              'No opening fee will be deducted for this application.'
                            )
                          : t(
                              'Submitting deducts {{fee}} from your available balance.',
                              { fee }
                            )}
                      </p>
                      <Button
                        type='submit'
                        className='h-auto min-h-9 shrink-0 whitespace-normal sm:max-w-sm'
                        disabled={
                          !status.can_apply ||
                          props.actions.busy ||
                          query.isFetching
                        }
                        aria-busy={props.actions.busy}
                      >
                        <Send aria-hidden='true' className='size-4 shrink-0' />
                        {props.actions.busy ? t('Submitting...') : submitLabel}
                      </Button>
                    </div>
                  </form>
                </Form>
              </CardContent>
            </Card>
          )}
        </div>
      )}
    </ResourceState>
  )
}
