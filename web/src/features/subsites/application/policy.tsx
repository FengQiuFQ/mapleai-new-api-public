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
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { z } from 'zod'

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
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'

import { ResourceState } from '../components/resource-table'
import type { useSubsiteAction } from '../hooks/use-subsite-action'
import { useSubsiteResource } from '../hooks/use-subsite-resource'
import { OpeningSetupFields } from './policy-setup'
import type { SubsiteApplicationPolicy } from './types'

const creditAmount = z
  .string()
  .trim()
  .min(1, 'This field is required')
  .refine(
    (value) => Number.isFinite(Number(value)) && Number(value) >= 0,
    'Invalid value'
  )
const policySchema = z.object({
  self_apply_enabled: z.boolean(),
  auto_approve: z.boolean(),
  min_total_recharged: creditAmount,
  balance_fee: creditAmount,
  auto_provision_enabled: z.boolean().optional(),
  opening_email_enabled: z.boolean().optional(),
  group_sync_enabled: z.boolean().optional(),
  group_visibility: z.enum(['show', 'hide']).optional(),
  group_pricing_mode: z.enum(['floor', 'percent', 'fixed_delta']).optional(),
  group_pricing_value: creditAmount.optional(),
})
export type SubsiteOpeningPolicyValues = z.infer<typeof policySchema>

type Actions = Pick<ReturnType<typeof useSubsiteAction>, 'run' | 'busy'>

export function SubsiteOpeningPolicy(props: { actions: Actions }) {
  const query = useSubsiteResource<SubsiteApplicationPolicy>(
    '/admin/subsites/application-policy'
  )
  return (
    <ResourceState query={query}>
      {query.data && (
        <PolicyForm
          key={query.data.revision}
          policy={query.data}
          actions={props.actions}
          onRefresh={() => query.refetch()}
        />
      )}
    </ResourceState>
  )
}

function PolicyForm(props: {
  policy: SubsiteApplicationPolicy
  actions: Actions
  onRefresh: () => Promise<unknown>
}) {
  const { t } = useTranslation()
  const form = useForm<z.infer<typeof policySchema>>({
    resolver: zodResolver(policySchema),
    defaultValues: {
      self_apply_enabled: props.policy.self_apply_enabled,
      auto_approve: props.policy.auto_approve,
      min_total_recharged: String(props.policy.min_total_recharged),
      balance_fee: String(props.policy.balance_fee),
      auto_provision_enabled: props.policy.auto_provision_enabled,
      opening_email_enabled: props.policy.opening_email_enabled,
      group_sync_enabled: props.policy.default_group_auto_sync_rule?.enabled,
      group_visibility: props.policy.default_group_auto_sync_rule?.visibility,
      group_pricing_mode:
        props.policy.default_group_auto_sync_rule?.pricing_mode,
      group_pricing_value: props.policy.default_group_auto_sync_rule
        ? String(props.policy.default_group_auto_sync_rule.pricing_value)
        : undefined,
    },
  })
  const submit = form.handleSubmit(async (values) => {
    const saved = await props.actions.run({
      method: 'put',
      path: '/admin/subsites/application-policy',
      body: {
        self_apply_enabled: values.self_apply_enabled,
        auto_approve: values.auto_approve,
        min_total_recharged: Number(values.min_total_recharged),
        balance_fee: Number(values.balance_fee),
        auto_provision_enabled: values.auto_provision_enabled,
        managed_domain_suffix: props.policy.managed_domain_suffix,
        opening_email_enabled: values.opening_email_enabled,
        default_group_auto_sync_rule: props.policy.default_group_auto_sync_rule
          ? {
              enabled: values.group_sync_enabled,
              visibility: values.group_visibility,
              pricing_mode: values.group_pricing_mode,
              pricing_value: Number(values.group_pricing_value),
            }
          : undefined,
        revision: props.policy.revision,
      },
      authorization: {
        subsite_id: 0,
        action: 'policy',
        target_id: 0,
        revision: props.policy.revision,
      },
    })
    if (!saved) await props.onRefresh()
  })
  return (
    <Card className='mt-4 max-w-3xl'>
      <CardHeader>
        <CardTitle>{t('Subsite opening rules')}</CardTitle>
        <CardDescription>
          {t(
            'Configure eligibility, the opening fee, and approval for new applications. Existing fee records are unchanged.'
          )}
        </CardDescription>
      </CardHeader>
      <CardContent>
        <Form {...form}>
          <form
            aria-label={t('Subsite opening rules')}
            onSubmit={submit}
            className='space-y-5'
          >
            <FormField
              control={form.control}
              name='self_apply_enabled'
              render={({ field }) => (
                <FormItem className='flex items-center justify-between gap-4 rounded-lg border p-4'>
                  <div className='space-y-1'>
                    <FormLabel>{t('Allow subsite applications')}</FormLabel>
                    <FormDescription>
                      {t('Main-site users can apply using the opening page.')}
                    </FormDescription>
                  </div>
                  <FormControl>
                    <Switch
                      checked={field.value}
                      onCheckedChange={field.onChange}
                      disabled={props.actions.busy}
                    />
                  </FormControl>
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name='auto_approve'
              render={({ field }) => (
                <FormItem className='flex items-center justify-between gap-4 rounded-lg border p-4'>
                  <div className='space-y-1'>
                    <FormLabel>{t('Automatic approval')}</FormLabel>
                    <FormDescription>
                      {t(
                        'Approve qualified applications automatically. Website preparation is tracked separately.'
                      )}
                    </FormDescription>
                  </div>
                  <FormControl>
                    <Switch
                      checked={field.value}
                      onCheckedChange={field.onChange}
                      disabled={props.actions.busy}
                    />
                  </FormControl>
                </FormItem>
              )}
            />
            <div className='grid gap-4 sm:grid-cols-2'>
              <FormField
                control={form.control}
                name='min_total_recharged'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>
                      {t('Free-opening top-up threshold (USD credits)')}
                    </FormLabel>
                    <FormControl>
                      <Input
                        {...field}
                        type='number'
                        min='0'
                        step='any'
                        disabled={props.actions.busy}
                      />
                    </FormControl>
                    <FormDescription>
                      {t(
                        'Completed paid top-ups only. Set to 0 to waive the opening fee for everyone.'
                      )}
                    </FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />
              <FormField
                control={form.control}
                name='balance_fee'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Opening fee (USD credits)')}</FormLabel>
                    <FormControl>
                      <Input
                        {...field}
                        type='number'
                        min='0'
                        step='any'
                        disabled={props.actions.busy}
                      />
                    </FormControl>
                    <FormDescription>
                      {t(
                        'Deducted from the main-site balance when the free threshold is not met.'
                      )}
                    </FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />
            </div>
            <p className='text-muted-foreground text-xs'>
              {t(
                'Credit amounts use the main-site balance unit, not payment currency.'
              )}
            </p>
            <OpeningSetupFields
              control={form.control}
              policy={props.policy}
              busy={props.actions.busy}
            />
            <div className='flex justify-end border-t pt-4'>
              <Button
                type='submit'
                disabled={props.actions.busy || !form.formState.isDirty}
              >
                {t('Save changes')}
              </Button>
            </div>
          </form>
        </Form>
      </CardContent>
    </Card>
  )
}
