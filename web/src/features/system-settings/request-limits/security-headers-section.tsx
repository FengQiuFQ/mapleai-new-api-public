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

const splitLines = (value: string) =>
  value
    .split('\n')
    .map((entry) => entry.trim())
    .filter(Boolean)

const ORIGIN_PATTERN = /^(https|wss):\/\/[a-z0-9.*-]+(:\d{1,5})?$/i

// Two years, the longest max-age the server sends.
const HSTS_MAX_AGE_LIMIT = 63_072_000

// Dotted option keys (`maple_headers.*`) are nested so react-hook-form paths
// line up with what zod validates.
const headersSchema = z.object({
  maple_headers: z.object({
    enabled: z.boolean(),
    csp_mode: z.enum(['off', 'report_only', 'enforce']),
    csp_extra_origins: z
      .string()
      .refine(
        (value) =>
          splitLines(value).every((entry) => ORIGIN_PATTERN.test(entry)),
        'Enter one https:// or wss:// origin per line, without a path'
      ),
    frame_options: z.enum(['SAMEORIGIN', 'DENY']),
    hsts_max_age: z
      .number()
      .int('Enter a whole number in the allowed range')
      .min(0, 'Enter a whole number in the allowed range')
      .max(HSTS_MAX_AGE_LIMIT, 'Enter a whole number in the allowed range'),
    hsts_include_subdomains: z.boolean(),
  }),
})

type HeadersFormValues = z.infer<typeof headersSchema>

export type SecurityHeadersOptions = {
  'maple_headers.enabled': boolean
  'maple_headers.csp_mode': string
  'maple_headers.csp_extra_origins': string[]
  'maple_headers.frame_options': string
  'maple_headers.hsts_max_age': number
  'maple_headers.hsts_include_subdomains': boolean
}

type SecurityHeadersSectionProps = {
  defaultValues: SecurityHeadersOptions
}

const toFormValues = (options: SecurityHeadersOptions): HeadersFormValues => ({
  maple_headers: {
    enabled: options['maple_headers.enabled'],
    csp_mode:
      headersSchema.shape.maple_headers.shape.csp_mode.safeParse(
        options['maple_headers.csp_mode']
      ).data ?? 'report_only',
    csp_extra_origins: options['maple_headers.csp_extra_origins'].join('\n'),
    frame_options:
      options['maple_headers.frame_options'] === 'DENY' ? 'DENY' : 'SAMEORIGIN',
    hsts_max_age: options['maple_headers.hsts_max_age'],
    hsts_include_subdomains: options['maple_headers.hsts_include_subdomains'],
  },
})

// List options are stored as JSON array strings.
const toOptionValues = (
  values: HeadersFormValues
): Record<keyof SecurityHeadersOptions, string | number | boolean> => ({
  'maple_headers.enabled': values.maple_headers.enabled,
  'maple_headers.csp_mode': values.maple_headers.csp_mode,
  'maple_headers.csp_extra_origins': JSON.stringify(
    splitLines(values.maple_headers.csp_extra_origins)
  ),
  'maple_headers.frame_options': values.maple_headers.frame_options,
  'maple_headers.hsts_max_age': values.maple_headers.hsts_max_age,
  'maple_headers.hsts_include_subdomains':
    values.maple_headers.hsts_include_subdomains,
})

export function SecurityHeadersSection(props: SecurityHeadersSectionProps) {
  const { t } = useTranslation()
  const updateOption = useUpdateOption()

  const form = useForm<HeadersFormValues>({
    resolver: zodResolver(headersSchema),
    defaultValues: toFormValues(props.defaultValues),
  })

  useEffect(() => {
    form.reset(toFormValues(props.defaultValues))
  }, [props.defaultValues, form])

  const onSubmit = async (data: HeadersFormValues) => {
    const saved = toOptionValues(toFormValues(props.defaultValues))
    const updates = Object.entries(toOptionValues(data)).filter(
      ([key, value]) => value !== saved[key as keyof SecurityHeadersOptions]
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
    <SettingsSection title={t('Security Headers')}>
      <Form {...form}>
        <SettingsForm onSubmit={form.handleSubmit(onSubmit)}>
          <SettingsPageFormActions
            onSave={form.handleSubmit(onSubmit)}
            isSaving={updateOption.isPending}
          />
          <FormField
            control={form.control}
            name='maple_headers.enabled'
            render={({ field }) => (
              <SettingsSwitchItem>
                <SettingsSwitchContent>
                  <FormLabel>{t('Send security headers')}</FormLabel>
                  <FormDescription>
                    {t(
                      'Adds content-type, referrer, permissions and anti-framing headers to every response.'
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
            name='maple_headers.csp_mode'
            label={t('Content Security Policy')}
            description={t(
              'Report only logs violations in the browser console without blocking anything. Switch to enforce after the console pages have been checked.'
            )}
            choices={[
              { value: 'off', label: t('Off') },
              { value: 'report_only', label: t('Report only') },
              { value: 'enforce', label: t('Enforce') },
            ]}
          />

          <FormField
            control={form.control}
            name='maple_headers.csp_extra_origins'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Additional allowed origins')}</FormLabel>
                <FormControl>
                  <Textarea
                    rows={3}
                    placeholder='https://cdn.example.com'
                    {...field}
                  />
                </FormControl>
                <FormDescription>
                  {t(
                    'One https:// or wss:// origin per line, for scripts, styles or APIs served from another host.'
                  )}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />

          <SettingsChoiceField
            control={form.control}
            name='maple_headers.frame_options'
            label={t('Embedding in frames')}
            description={t('Which sites may show the console inside a frame.')}
            choices={[
              { value: 'SAMEORIGIN', label: t('This site only') },
              { value: 'DENY', label: t('No site') },
            ]}
          />

          <SettingsNumberField
            control={form.control}
            name='maple_headers.hsts_max_age'
            label={t('HSTS max age (seconds)')}
            description={t(
              '0 does not send the header. Use 31536000 once every page is served over HTTPS.'
            )}
            min={0}
            max={HSTS_MAX_AGE_LIMIT}
          />

          <FormField
            control={form.control}
            name='maple_headers.hsts_include_subdomains'
            render={({ field }) => (
              <SettingsSwitchItem>
                <SettingsSwitchContent>
                  <FormLabel>{t('Include subdomains in HSTS')}</FormLabel>
                  <FormDescription>
                    {t('Only when every subdomain is served over HTTPS.')}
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
