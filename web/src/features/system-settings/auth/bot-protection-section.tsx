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
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'

import { SettingsNumberField } from '../components/settings-fields'
import {
  SettingsForm,
  SettingsSwitchContent,
  SettingsSwitchItem,
} from '../components/settings-form-layout'
import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { useUpdateOption } from '../hooks/use-update-option'

const capNumber = (min: number, max: number) =>
  z
    .number()
    .int('Enter a whole number in the allowed range')
    .min(min, 'Enter a whole number in the allowed range')
    .max(max, 'Enter a whole number in the allowed range')

// Dotted option keys (`cap.*`, `turnstile.*`) are nested so react-hook-form
// paths line up with what zod validates.
const botProtectionSchema = z.object({
  TurnstileCheckEnabled: z.boolean(),
  TurnstileSiteKey: z.string().optional(),
  TurnstileSecretKey: z.string().optional(),
  turnstile: z.object({ hostnames: z.string() }),
  cap: z.object({
    enabled: z.boolean(),
    challenge_count: capNumber(10, 200),
    difficulty: capNumber(2, 5),
    challenge_ttl_seconds: capNumber(60, 3600),
    token_ttl_seconds: capNumber(30, 1800),
  }),
})

type BotProtectionFormValues = z.infer<typeof botProtectionSchema>

type BotProtectionOptions = {
  TurnstileCheckEnabled: boolean
  TurnstileSiteKey?: string
  TurnstileSecretKey?: string
  'turnstile.hostnames': string
  'cap.enabled': boolean
  'cap.challenge_count': number
  'cap.difficulty': number
  'cap.challenge_ttl_seconds': number
  'cap.token_ttl_seconds': number
}

type BotProtectionSectionProps = {
  defaultValues: BotProtectionOptions
}

const toFormValues = (
  options: BotProtectionOptions
): BotProtectionFormValues => ({
  TurnstileCheckEnabled: options.TurnstileCheckEnabled,
  TurnstileSiteKey: options.TurnstileSiteKey,
  TurnstileSecretKey: options.TurnstileSecretKey,
  turnstile: { hostnames: options['turnstile.hostnames'] },
  cap: {
    enabled: options['cap.enabled'],
    challenge_count: options['cap.challenge_count'],
    difficulty: options['cap.difficulty'],
    challenge_ttl_seconds: options['cap.challenge_ttl_seconds'],
    token_ttl_seconds: options['cap.token_ttl_seconds'],
  },
})

const toOptions = (values: BotProtectionFormValues): BotProtectionOptions => ({
  TurnstileCheckEnabled: values.TurnstileCheckEnabled,
  TurnstileSiteKey: values.TurnstileSiteKey,
  TurnstileSecretKey: values.TurnstileSecretKey,
  'turnstile.hostnames': values.turnstile.hostnames,
  'cap.enabled': values.cap.enabled,
  'cap.challenge_count': values.cap.challenge_count,
  'cap.difficulty': values.cap.difficulty,
  'cap.challenge_ttl_seconds': values.cap.challenge_ttl_seconds,
  'cap.token_ttl_seconds': values.cap.token_ttl_seconds,
})

// The server checks a verifier's other settings when it is switched on, so
// switches being turned on are saved after everything else.
const enableOptionKeys = new Set(['TurnstileCheckEnabled', 'cap.enabled'])

export function BotProtectionSection({
  defaultValues,
}: BotProtectionSectionProps) {
  const { t } = useTranslation()
  const updateOption = useUpdateOption()

  const form = useForm<BotProtectionFormValues>({
    resolver: zodResolver(botProtectionSchema),
    defaultValues: toFormValues(defaultValues),
  })

  useEffect(() => {
    form.reset(toFormValues(defaultValues))
  }, [defaultValues, form])

  const onSubmit = async (data: BotProtectionFormValues) => {
    const updates = Object.entries(toOptions(data)).filter(
      ([key, value]) =>
        value !== defaultValues[key as keyof BotProtectionOptions]
    )
    const isEnableUpdate = ([key, value]: [string, unknown]) =>
      enableOptionKeys.has(key) && value === true
    const orderedUpdates = [
      ...updates.filter((update) => !isEnableUpdate(update)),
      ...updates.filter(isEnableUpdate),
    ]

    for (const [key, value] of orderedUpdates) {
      await updateOption.mutateAsync({ key, value: value ?? '' })
    }
  }

  return (
    <SettingsSection title={t('Bot Protection')}>
      <Form {...form}>
        <SettingsForm onSubmit={form.handleSubmit(onSubmit)} autoComplete='off'>
          <SettingsPageFormActions
            onSave={form.handleSubmit(onSubmit)}
            isSaving={updateOption.isPending}
          />
          <FormField
            control={form.control}
            name='TurnstileCheckEnabled'
            render={({ field }) => (
              <SettingsSwitchItem>
                <SettingsSwitchContent>
                  <FormLabel>{t('Enable Turnstile')}</FormLabel>
                  <FormDescription>
                    {t(
                      'Protect login and registration with Cloudflare Turnstile'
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
            name='TurnstileSiteKey'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Site Key')}</FormLabel>
                <FormControl>
                  <Input
                    placeholder={t('Your Turnstile site key')}
                    autoComplete='off'
                    {...field}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />

          <FormField
            control={form.control}
            name='TurnstileSecretKey'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Secret Key')}</FormLabel>
                <FormControl>
                  <Input
                    type='password'
                    placeholder={t('Your Turnstile secret key')}
                    autoComplete='new-password'
                    {...field}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />

          <FormField
            control={form.control}
            name='turnstile.hostnames'
            render={({ field }) => (
              <FormItem data-settings-form-span='full'>
                <FormLabel>{t('Allowed hostnames')}</FormLabel>
                <FormControl>
                  <Input
                    placeholder='console.example.com, www.example.com'
                    autoComplete='off'
                    {...field}
                  />
                </FormControl>
                <FormDescription>
                  {t(
                    'Reject Turnstile tokens solved on other hostnames. Leave empty to accept any hostname.'
                  )}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />

          <FormField
            control={form.control}
            name='cap.enabled'
            render={({ field }) => (
              <SettingsSwitchItem>
                <SettingsSwitchContent>
                  <FormLabel>{t('Enable Cap proof of work')}</FormLabel>
                  <FormDescription>
                    {t(
                      'After Turnstile, the browser also solves a self-hosted proof-of-work puzzle on the same actions. Set CAP_FORCE_DISABLE=true on the server to turn it off without the console.'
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

          <SettingsNumberField
            control={form.control}
            name='cap.challenge_count'
            label={t('Puzzles per challenge')}
            description={t(
              'From 10 to 200, default 50. The work grows in proportion.'
            )}
            min={10}
            max={200}
          />
          <SettingsNumberField
            control={form.control}
            name='cap.difficulty'
            label={t('Difficulty')}
            description={t(
              'From 2 to 5, default 4. Each step multiplies the work by 16.'
            )}
            min={2}
            max={5}
          />
          <SettingsNumberField
            control={form.control}
            name='cap.challenge_ttl_seconds'
            label={t('Challenge lifetime (seconds)')}
            description={t('From 60 to 3600, default 600.')}
            min={60}
            max={3600}
          />
          <SettingsNumberField
            control={form.control}
            name='cap.token_ttl_seconds'
            label={t('Verification token lifetime (seconds)')}
            description={t('From 30 to 1800, default 300.')}
            min={30}
            max={1800}
          />
        </SettingsForm>
      </Form>
    </SettingsSection>
  )
}
