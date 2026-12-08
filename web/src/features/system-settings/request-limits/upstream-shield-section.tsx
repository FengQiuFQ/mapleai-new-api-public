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
import { useEffect } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import * as z from 'zod'

import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'

import { SettingsChoiceField } from '../components/settings-fields'
import {
  SettingsForm,
  SettingsSwitchContent,
  SettingsSwitchItem,
} from '../components/settings-form-layout'
import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { useUpdateOption } from '../hooks/use-update-option'

const splitLines = (value: string) =>
  value
    .split('\n')
    .map((entry) => entry.trim())
    .filter(Boolean)

// Dotted option keys are nested so react-hook-form paths line up with what
// zod validates. Thresholds of the breaker keep their server defaults.
const shieldSchema = z.object({
  maple_shield: z.object({
    enabled: z.boolean(),
    success_body_mode: z.enum(['off', 'monitor', 'block']),
    extra_deny_terms: z.string(),
    breaker_enabled: z.boolean(),
  }),
  maple_upstream: z.object({
    affinity_passthrough: z.boolean(),
  }),
})

type ShieldFormValues = z.infer<typeof shieldSchema>

export type UpstreamShieldOptions = {
  'maple_shield.enabled': boolean
  'maple_shield.success_body_mode': string
  'maple_shield.extra_deny_terms': string[]
  'maple_shield.breaker_enabled': boolean
  'maple_upstream.affinity_passthrough': boolean
}

type UpstreamShieldSectionProps = {
  defaultValues: UpstreamShieldOptions
}

const toFormValues = (options: UpstreamShieldOptions): ShieldFormValues => ({
  maple_shield: {
    enabled: options['maple_shield.enabled'],
    success_body_mode:
      shieldSchema.shape.maple_shield.shape.success_body_mode.safeParse(
        options['maple_shield.success_body_mode']
      ).data ?? 'monitor',
    extra_deny_terms: options['maple_shield.extra_deny_terms'].join('\n'),
    breaker_enabled: options['maple_shield.breaker_enabled'],
  },
  maple_upstream: {
    affinity_passthrough: options['maple_upstream.affinity_passthrough'],
  },
})

// List options are stored as JSON array strings.
const toOptionValues = (
  values: ShieldFormValues
): Record<keyof UpstreamShieldOptions, string | boolean> => ({
  'maple_shield.enabled': values.maple_shield.enabled,
  'maple_shield.success_body_mode': values.maple_shield.success_body_mode,
  'maple_shield.extra_deny_terms': JSON.stringify(
    splitLines(values.maple_shield.extra_deny_terms)
  ),
  'maple_shield.breaker_enabled': values.maple_shield.breaker_enabled,
  'maple_upstream.affinity_passthrough':
    values.maple_upstream.affinity_passthrough,
})

export function UpstreamShieldSection(props: UpstreamShieldSectionProps) {
  const { t } = useTranslation()
  const updateOption = useUpdateOption()

  const form = useForm<ShieldFormValues>({
    resolver: zodResolver(shieldSchema),
    defaultValues: toFormValues(props.defaultValues),
  })

  useEffect(() => {
    form.reset(toFormValues(props.defaultValues))
  }, [props.defaultValues, form])

  const onSubmit = async (data: ShieldFormValues) => {
    const saved = toOptionValues(toFormValues(props.defaultValues))
    const updates = Object.entries(toOptionValues(data)).filter(
      ([key, value]) => value !== saved[key as keyof UpstreamShieldOptions]
    )
    if (updates.length === 0) {
      toast.info(t('No changes to save'))
      return
    }
    for (const [key, value] of updates) {
      await updateOption.mutateAsync({ key, value })
    }
  }

  return (
    <SettingsSection title={t('Upstream Shield')}>
      <Form {...form}>
        <SettingsForm onSubmit={form.handleSubmit(onSubmit)}>
          <SettingsPageFormActions
            onSave={form.handleSubmit(onSubmit)}
            isSaving={updateOption.isPending}
          />
          <FormField
            control={form.control}
            name='maple_shield.enabled'
            render={({ field }) => (
              <SettingsSwitchItem>
                <SettingsSwitchContent>
                  <FormLabel>{t('Hide upstream details')}</FormLabel>
                  <FormDescription>
                    {t(
                      'Model API errors are answered with a fixed set of codes and messages. Upstream addresses, provider names and raw error text stay in the admin logs.'
                    )}
                  </FormDescription>
                </SettingsSwitchContent>
                <FormControl>
                  <Switch
                    checked={field.value}
                    onCheckedChange={field.onChange}
                  />
                </FormControl>
              </SettingsSwitchItem>
            )}
          />

          <FormField
            control={form.control}
            name='maple_shield.extra_deny_terms'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Words that must never leave')}</FormLabel>
                <FormControl>
                  <Textarea
                    rows={3}
                    placeholder='upstream.example'
                    {...field}
                  />
                </FormControl>
                <FormDescription>
                  {t(
                    'One word or domain per line, added to the addresses of your channels. An error response that contains one is replaced.'
                  )}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />

          <SettingsChoiceField
            control={form.control}
            name='maple_shield.success_body_mode'
            label={t('Successful responses')}
            description={t(
              'What happens when a successful response contains one of those words. Log only records the rule without touching the response; start there.'
            )}
            choices={[
              { value: 'off', label: t('Off') },
              { value: 'monitor', label: t('Log only') },
              { value: 'block', label: t('Block') },
            ]}
          />

          <FormField
            control={form.control}
            name='maple_shield.breaker_enabled'
            render={({ field }) => (
              <SettingsSwitchItem>
                <SettingsSwitchContent>
                  <FormLabel>{t('Pause failing channels')}</FormLabel>
                  <FormDescription>
                    {t(
                      'A channel that fails five times in a row is skipped for a short, growing cool-down, then retried with a single request. When every channel is paused, requests still go through.'
                    )}
                  </FormDescription>
                </SettingsSwitchContent>
                <FormControl>
                  <Switch
                    checked={field.value}
                    onCheckedChange={field.onChange}
                  />
                </FormControl>
              </SettingsSwitchItem>
            )}
          />

          <FormField
            control={form.control}
            name='maple_upstream.affinity_passthrough'
            render={({ field }) => (
              <SettingsSwitchItem>
                <SettingsSwitchContent>
                  <FormLabel>{t('Keep client session headers')}</FormLabel>
                  <FormDescription>
                    {t(
                      'Forwards the session and caching headers of coding clients to gateway-type channels, so the upstream keeps routing a conversation to the same account and its prompt cache. Credentials and network addresses are never forwarded.'
                    )}
                  </FormDescription>
                </SettingsSwitchContent>
                <FormControl>
                  <Switch
                    checked={field.value}
                    onCheckedChange={field.onChange}
                  />
                </FormControl>
              </SettingsSwitchItem>
            )}
          />
        </SettingsForm>
      </Form>
    </SettingsSection>
  )
}
