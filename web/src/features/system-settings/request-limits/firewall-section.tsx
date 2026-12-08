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

import {
  SettingsChoiceField,
  SettingsNumberField,
} from '../components/settings-fields'
import {
  SettingsForm,
  SettingsSwitchContent,
  SettingsSwitchItem,
} from '../components/settings-form-layout'
import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { useUpdateOption } from '../hooks/use-update-option'

const boundedInteger = (min: number, max: number) =>
  z
    .number()
    .int('Enter a whole number in the allowed range')
    .min(min, 'Enter a whole number in the allowed range')
    .max(max, 'Enter a whole number in the allowed range')

const splitLines = (value: string) =>
  value
    .split('\n')
    .map((entry) => entry.trim())
    .filter(Boolean)

// An IPv4 or IPv6 address with an optional prefix length. The server does the
// real parsing; this only catches entries that are plainly something else.
const ADDRESS_PATTERN = /^[0-9a-f:.]+(\/\d{1,3})?$/i

// Dotted option keys (`maple_waf.*`) are nested so react-hook-form paths line
// up with what zod validates.
const firewallSchema = z.object({
  maple_waf: z.object({
    enabled: z.boolean(),
    injection_mode: z.enum(['off', 'monitor', 'block']),
    ban_enabled: z.boolean(),
    ban_threshold: boundedInteger(1, 100_000),
    ban_window_seconds: boundedInteger(1, 86_400),
    ban_seconds: boundedInteger(1, 604_800),
    ban_scope: z.enum(['non_relay', 'all']),
    ip_allowlist: z
      .string()
      .refine(
        (value) =>
          splitLines(value).every((entry) => ADDRESS_PATTERN.test(entry)),
        'Enter one IP address or CIDR range per line'
      ),
    api_body_limit_mb: boundedInteger(0, 4096),
  }),
})

type FirewallFormValues = z.infer<typeof firewallSchema>

export type FirewallOptions = {
  'maple_waf.enabled': boolean
  'maple_waf.injection_mode': string
  'maple_waf.ban_enabled': boolean
  'maple_waf.ban_threshold': number
  'maple_waf.ban_window_seconds': number
  'maple_waf.ban_seconds': number
  'maple_waf.ban_scope': string
  'maple_waf.ip_allowlist': string[]
  'maple_waf.api_body_limit_mb': number
}

type FirewallSectionProps = {
  defaultValues: FirewallOptions
}

const toFormValues = (options: FirewallOptions): FirewallFormValues => ({
  maple_waf: {
    enabled: options['maple_waf.enabled'],
    injection_mode:
      firewallSchema.shape.maple_waf.shape.injection_mode.safeParse(
        options['maple_waf.injection_mode']
      ).data ?? 'monitor',
    ban_enabled: options['maple_waf.ban_enabled'],
    ban_threshold: options['maple_waf.ban_threshold'],
    ban_window_seconds: options['maple_waf.ban_window_seconds'],
    ban_seconds: options['maple_waf.ban_seconds'],
    ban_scope: options['maple_waf.ban_scope'] === 'all' ? 'all' : 'non_relay',
    ip_allowlist: options['maple_waf.ip_allowlist'].join('\n'),
    api_body_limit_mb: options['maple_waf.api_body_limit_mb'],
  },
})

// List options are stored as JSON array strings.
const toOptionValues = (
  values: FirewallFormValues
): Record<keyof FirewallOptions, string | number | boolean> => ({
  'maple_waf.enabled': values.maple_waf.enabled,
  'maple_waf.injection_mode': values.maple_waf.injection_mode,
  'maple_waf.ban_enabled': values.maple_waf.ban_enabled,
  'maple_waf.ban_threshold': values.maple_waf.ban_threshold,
  'maple_waf.ban_window_seconds': values.maple_waf.ban_window_seconds,
  'maple_waf.ban_seconds': values.maple_waf.ban_seconds,
  'maple_waf.ban_scope': values.maple_waf.ban_scope,
  'maple_waf.ip_allowlist': JSON.stringify(
    splitLines(values.maple_waf.ip_allowlist)
  ),
  'maple_waf.api_body_limit_mb': values.maple_waf.api_body_limit_mb,
})

export function FirewallSection(props: FirewallSectionProps) {
  const { t } = useTranslation()
  const updateOption = useUpdateOption()

  const form = useForm<FirewallFormValues>({
    resolver: zodResolver(firewallSchema),
    defaultValues: toFormValues(props.defaultValues),
  })

  useEffect(() => {
    form.reset(toFormValues(props.defaultValues))
  }, [props.defaultValues, form])

  const onSubmit = async (data: FirewallFormValues) => {
    const saved = toOptionValues(toFormValues(props.defaultValues))
    const updates = Object.entries(toOptionValues(data)).filter(
      ([key, value]) => value !== saved[key as keyof FirewallOptions]
    )
    if (updates.length === 0) {
      toast.info(t('No changes to save'))
      return
    }
    for (const [key, value] of updates) {
      await updateOption.mutateAsync({ key, value })
    }
  }

  const banEnabled = form.watch('maple_waf.ban_enabled')

  return (
    <SettingsSection title={t('Request Firewall')}>
      <Form {...form}>
        <SettingsForm onSubmit={form.handleSubmit(onSubmit)}>
          <SettingsPageFormActions
            onSave={form.handleSubmit(onSubmit)}
            isSaving={updateOption.isPending}
          />
          <FormField
            control={form.control}
            name='maple_waf.enabled'
            render={({ field }) => (
              <SettingsSwitchItem>
                <SettingsSwitchContent>
                  <FormLabel>{t('Enable request firewall')}</FormLabel>
                  <FormDescription>
                    {t(
                      'Blocks scanner probes, path traversal and known exploit payloads before they reach any route. Request bodies are never read, so model traffic is unaffected.'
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

          <SettingsChoiceField
            control={form.control}
            name='maple_waf.injection_mode'
            label={t('Injection heuristics')}
            description={t(
              'SQL injection and script patterns in console and page URLs. Start with log only and review the server log before blocking.'
            )}
            choices={[
              { value: 'off', label: t('Off') },
              { value: 'monitor', label: t('Log only') },
              { value: 'block', label: t('Block') },
            ]}
          />

          <FormField
            control={form.control}
            name='maple_waf.ban_enabled'
            render={({ field }) => (
              <SettingsSwitchItem>
                <SettingsSwitchContent>
                  <FormLabel>{t('Ban repeat offenders')}</FormLabel>
                  <FormDescription>
                    {t(
                      'Temporarily refuse an address after repeated blocked requests. Private and loopback addresses are never banned.'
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

          {banEnabled && (
            <>
              <SettingsNumberField
                control={form.control}
                name='maple_waf.ban_threshold'
                label={t('Blocked requests before a ban')}
                min={1}
                max={100_000}
              />
              <SettingsNumberField
                control={form.control}
                name='maple_waf.ban_window_seconds'
                label={t('Counting window (seconds)')}
                min={1}
                max={86_400}
              />
              <SettingsNumberField
                control={form.control}
                name='maple_waf.ban_seconds'
                label={t('Ban length (seconds)')}
                min={1}
                max={604_800}
              />
              <SettingsChoiceField
                control={form.control}
                name='maple_waf.ban_scope'
                label={t('Ban scope')}
                description={t(
                  'Keeping the model API reachable avoids cutting off users who share an address.'
                )}
                choices={[
                  { value: 'non_relay', label: t('Console and pages only') },
                  {
                    value: 'all',
                    label: t('Everything, including the model API'),
                  },
                ]}
              />
            </>
          )}

          <FormField
            control={form.control}
            name='maple_waf.ip_allowlist'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('IP allowlist')}</FormLabel>
                <FormControl>
                  <Textarea rows={3} placeholder='203.0.113.0/24' {...field} />
                </FormControl>
                <FormDescription>
                  {t(
                    'One IP address or CIDR range per line. These addresses skip every firewall rule.'
                  )}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />

          <SettingsNumberField
            control={form.control}
            name='maple_waf.api_body_limit_mb'
            label={t('Console request body limit (MB)')}
            description={t(
              'Applies to console API requests only, not to model requests. 0 turns the limit off.'
            )}
            min={0}
            max={4096}
          />
        </SettingsForm>
      </Form>
    </SettingsSection>
  )
}
