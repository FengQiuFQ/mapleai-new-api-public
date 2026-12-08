/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as published by
the Free Software Foundation, either version 3 of the License, or any later version.
This program is distributed without any warranty. See <https://www.gnu.org/licenses/>.
*/
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { useAuthStore } from '@/stores/auth-store'

import type { SubsiteAction } from '../api'
import {
  SubsiteActionForm,
  type SubsiteField,
  type SubsiteFormAction,
} from '../components/action-form'
import { ResourceState } from '../components/resource-table'
import { useSubsiteResource } from '../hooks/use-subsite-resource'
import { securitySecretUpdate } from './secret-update'

type SecurityMode = 'inherit_platform' | 'disabled' | 'custom'
type CaptchaConfig = {
  mode: SecurityMode
  provider: string
  site_key: string
  secret_configured: boolean
  app_id: string
  scene_id: string
  prefix: string
  region: string
  external_secret_configured?: Record<string, boolean>
}
type SMTPConfig = {
  mode: SecurityMode
  provider: string
  host: string
  port: number
  username: string
  from_email: string
  from_name: string
  start_tls: boolean
  ssl: boolean
  email_verification_enabled: boolean
  password_configured: boolean
}
type OAuthConfig = {
  mode: SecurityMode
  client_id: string
  client_secret_configured: boolean
  authorization_endpoint: string
  token_endpoint: string
  user_info_endpoint: string
  scopes: string
  user_id_field: string
  username_field: string
  email_field: string
  auth_style: number
}
type SecurityConfig = {
  revision: number
  captcha: CaptchaConfig
  smtp: SMTPConfig
  oauth: Record<string, OAuthConfig>
  admin_disabled_captcha: boolean
  admin_disabled_smtp: boolean
  admin_disabled_oauth: boolean
}
const modes = [
  { value: 'inherit_platform', label: 'Use platform settings' },
  { value: 'disabled', label: 'Disabled' },
  { value: 'custom', label: 'Custom settings' },
]
const booleanOptions = [
  { value: 'true', label: 'Enabled' },
  { value: 'false', label: 'Disabled' },
]
const externalSecretFields = [
  { name: 'tencent_app_secret_key', label: 'Tencent app secret key' },
  { name: 'tencent_cloud_secret_id', label: 'Tencent Cloud secret ID' },
  { name: 'tencent_cloud_secret_key', label: 'Tencent Cloud secret key' },
  { name: 'aliyun_access_key_id', label: 'Aliyun access key ID' },
  { name: 'aliyun_access_key_secret', label: 'Aliyun access key secret' },
]
const modeField = (value: SecurityMode, custom = true): SubsiteField => ({
  name: 'mode',
  label: 'Configuration mode',
  value,
  options: custom ? modes : modes.slice(0, 2),
})
const textField = (name: string, label: string, value = ''): SubsiteField => ({
  name,
  label,
  value,
})
const secretFields: SubsiteField[] = [
  {
    name: 'secret_action',
    label: 'Stored secret',
    value: 'keep',
    options: [
      { value: 'keep', label: 'Keep existing secret' },
      { value: 'replace', label: 'Replace secret' },
      { value: 'clear', label: 'Clear stored secret' },
    ],
  },
  { name: 'new_secret', label: 'New secret', type: 'password' },
]

export function SubsiteSecurityPanel({
  siteId,
  onAction,
  admin = false,
}: {
  siteId: number
  onAction: (action: SubsiteAction) => Promise<boolean>
  admin?: boolean
}) {
  const { t } = useTranslation()
  const path = admin
    ? `/admin/subsites/${siteId}/security`
    : '/subsite-admin/security'
  const query = useSubsiteResource<SecurityConfig>(path)
  const [form, setForm] = useState<SubsiteFormAction | null>(null)
  const [busy, setBusy] = useState(false)
  const activation = useAuthStore(
    ({ auth }) =>
      `${auth.user?.id ?? 0}:${auth.session?.sid ?? ''}:${auth.user?.role ?? 0}`
  )
  const lifecycle = useRef({ active: true, activation })
  lifecycle.current.activation = activation
  useEffect(() => {
    const current = lifecycle.current
    current.active = true
    setForm(null)
    setBusy(false)
    return () => {
      current.active = false
    }
  }, [activation])
  const config = query.data
  const action = (body: Record<string, unknown>): SubsiteAction => ({
    method: 'put',
    path,
    body: { revision: config?.revision, ...body },
    authorization: {
      subsite_id: siteId,
      action: 'security_update',
      target_id: 0,
      revision: config?.revision ?? 0,
    },
  })
  const ownerForm = (
    title: string,
    fields: SubsiteField[],
    build: (values: Record<string, string>) => Record<string, unknown>
  ) =>
    setForm({
      title,
      description:
        'Secrets are never returned. Empty inputs preserve stored credentials.',
      fields,
      build: (values) => action(build(values)),
    })
  const adminForm = (scope: string) =>
    setForm({
      title: 'Manage subsite security',
      description: 'Platform actions are audited and require a reason.',
      fields: [
        {
          name: 'action',
          label: 'Action',
          value: 'disable',
          options: [
            { value: 'disable', label: 'Disable for this subsite' },
            { value: 'enable', label: 'Allow owner settings' },
            { value: 'reset', label: 'Reset to platform settings' },
          ],
        },
        { name: 'reason', label: 'Reason', type: 'textarea', required: true },
      ],
      build: (values) =>
        action({ scope, action: values.action, reason: values.reason }),
    })
  const editCaptcha = () => {
    if (!config) return
    ownerForm(
      'Bot protection',
      [
        modeField(config.captcha.mode),
        {
          name: 'provider',
          label: 'Provider',
          value: config.captcha.provider || 'turnstile',
          options: [
            { value: 'turnstile', label: 'Cloudflare Turnstile' },
            { value: 'tencent', label: 'Tencent Captcha' },
            { value: 'aliyun', label: 'Aliyun Captcha' },
            { value: 'cap', label: 'Cap' },
          ],
        },
        textField('site_key', 'Site key', config.captcha.site_key),
        textField('app_id', 'Tencent Captcha app ID', config.captcha.app_id),
        textField(
          'scene_id',
          'Aliyun Captcha scene ID',
          config.captcha.scene_id
        ),
        textField('prefix', 'Aliyun Captcha prefix', config.captcha.prefix),
        {
          name: 'region',
          label: 'Captcha region',
          value: config.captcha.region || 'cn',
          options: [
            { value: 'cn', label: 'China' },
            { value: 'intl', label: 'Tencent international' },
            { value: 'sgp', label: 'Aliyun Singapore' },
          ],
        },
        ...externalSecretFields.map((field) => ({
          ...field,
          type: 'password' as const,
        })),
        ...secretFields,
      ],
      (values) => ({
        captcha: {
          mode: values.mode,
          provider: values.provider,
          site_key: values.site_key,
          app_id: values.app_id,
          scene_id: values.scene_id,
          prefix: values.prefix,
          region: values.region,
          external_secrets: Object.fromEntries(
            externalSecretFields
              .filter(
                ({ name }) => values.secret_action === 'clear' || values[name]
              )
              .map(({ name }) => [
                name,
                values.secret_action === 'clear' ? '' : values[name],
              ])
          ),
          ...securitySecretUpdate(values, 'secret_key'),
        },
      })
    )
  }
  const editSMTP = () => {
    if (!config) return
    const smtp = config.smtp
    ownerForm(
      'Email delivery',
      [
        modeField(smtp.mode),
        {
          name: 'provider',
          label: 'Provider',
          value: smtp.provider || 'resend',
          options: [
            { value: 'resend', label: 'Resend' },
            { value: 'smtp', label: 'SMTP' },
          ],
        },
        textField('from_email', 'Sender address', smtp.from_email),
        textField('from_name', 'Sender name', smtp.from_name),
        textField('host', 'SMTP server', smtp.host),
        {
          name: 'port',
          label: 'SMTP port',
          type: 'number',
          value: String(smtp.port || 587),
          min: 465,
          max: 587,
        },
        textField('username', 'Username', smtp.username),
        {
          name: 'tls',
          label: 'Encryption',
          value: smtp.ssl ? 'ssl' : 'start_tls',
          options: [
            { value: 'start_tls', label: 'STARTTLS (587)' },
            { value: 'ssl', label: 'TLS (465)' },
          ],
        },
        {
          name: 'email_verification_enabled',
          label: 'Email verification',
          value: String(smtp.email_verification_enabled),
          options: booleanOptions,
        },
        ...secretFields,
      ],
      (values) => ({
        smtp: {
          mode: values.mode,
          provider: values.provider,
          host: values.host,
          port: Number(values.port),
          username: values.username,
          from_email: values.from_email,
          from_name: values.from_name,
          start_tls: values.tls === 'start_tls',
          ssl: values.tls === 'ssl',
          email_verification_enabled:
            values.email_verification_enabled === 'true',
          ...securitySecretUpdate(values, 'password'),
        },
      })
    )
  }
  const editOAuth = (slug: string, provider: OAuthConfig) =>
    ownerForm(
      `OAuth: ${slug}`,
      [
        modeField(provider.mode, slug !== 'telegram'),
        textField('client_id', 'Client ID', provider.client_id),
        textField(
          'authorization_endpoint',
          'Authorization endpoint',
          provider.authorization_endpoint
        ),
        textField('token_endpoint', 'Token endpoint', provider.token_endpoint),
        textField(
          'user_info_endpoint',
          'User info endpoint',
          provider.user_info_endpoint
        ),
        textField('scopes', 'Scopes', provider.scopes),
        textField('user_id_field', 'User ID field', provider.user_id_field),
        textField('username_field', 'Username field', provider.username_field),
        textField('email_field', 'Email field', provider.email_field),
        {
          name: 'auth_style',
          label: 'Client authentication',
          value: String(provider.auth_style),
          options: [
            { value: '0', label: 'Auto' },
            { value: '1', label: 'POST parameters' },
            { value: '2', label: 'HTTP Basic' },
          ],
        },
        ...secretFields,
      ],
      (values) => ({
        oauth: {
          [slug]: {
            mode: values.mode,
            client_id: values.client_id,
            authorization_endpoint: values.authorization_endpoint,
            token_endpoint: values.token_endpoint,
            user_info_endpoint: values.user_info_endpoint,
            scopes: values.scopes,
            user_id_field: values.user_id_field,
            username_field: values.username_field,
            email_field: values.email_field,
            auth_style: Number(values.auth_style),
            ...securitySecretUpdate(values, 'client_secret'),
          },
        },
      })
    )
  const state = (mode: SecurityMode, disabled: boolean) =>
    disabled
      ? t('Disabled by platform')
      : t(
          modes.find((item) => item.value === mode)?.label ??
            'Use platform settings'
        )
  return (
    <ResourceState query={query}>
      {config && (
        <div className='grid gap-4 lg:grid-cols-2'>
          <Card>
            <CardHeader>
              <CardTitle>{t('Bot protection')}</CardTitle>
            </CardHeader>
            <CardContent className='space-y-3'>
              <Badge variant='outline'>
                {state(config.captcha.mode, config.admin_disabled_captcha)}
              </Badge>
              {config.captcha.mode === 'custom' && (
                <p className='text-muted-foreground text-sm'>
                  {config.captcha.provider} ·{' '}
                  {t(
                    config.captcha.secret_configured ||
                      Object.values(
                        config.captcha.external_secret_configured ?? {}
                      ).some(Boolean)
                      ? 'Secret configured'
                      : 'Secret not configured'
                  )}
                </p>
              )}
              <div>
                <Button
                  variant='outline'
                  disabled={!admin && config.admin_disabled_captcha}
                  onClick={() => (admin ? adminForm('captcha') : editCaptcha())}
                >
                  {t(admin ? 'Manage' : 'Configure')}
                </Button>
              </div>
            </CardContent>
          </Card>
          <Card>
            <CardHeader>
              <CardTitle>{t('Email delivery')}</CardTitle>
            </CardHeader>
            <CardContent className='space-y-3'>
              <Badge variant='outline'>
                {state(config.smtp.mode, config.admin_disabled_smtp)}
              </Badge>
              {config.smtp.mode === 'custom' && (
                <p className='text-muted-foreground text-sm'>
                  {config.smtp.from_email} ·{' '}
                  {t(
                    config.smtp.password_configured
                      ? 'Secret configured'
                      : 'Secret not configured'
                  )}
                </p>
              )}
              <div>
                <Button
                  variant='outline'
                  disabled={!admin && config.admin_disabled_smtp}
                  onClick={() => (admin ? adminForm('smtp') : editSMTP())}
                >
                  {t(admin ? 'Manage' : 'Configure')}
                </Button>
              </div>
            </CardContent>
          </Card>
          <Card className='lg:col-span-2'>
            <CardHeader>
              <CardTitle>{t('OAuth providers')}</CardTitle>
            </CardHeader>
            <CardContent className='space-y-3'>
              {admin ? (
                <Button variant='outline' onClick={() => adminForm('oauth')}>
                  {t('Manage OAuth')}
                </Button>
              ) : (
                <div className='grid gap-3 sm:grid-cols-2'>
                  {Object.entries(config.oauth).map(([slug, provider]) => (
                    <div
                      key={slug}
                      className='flex items-center justify-between gap-3 rounded-lg border p-3'
                    >
                      <div className='min-w-0 space-y-1'>
                        <p className='truncate font-medium'>{slug}</p>
                        <p className='text-muted-foreground text-xs'>
                          {state(provider.mode, config.admin_disabled_oauth)}
                        </p>
                      </div>
                      <Button
                        size='sm'
                        variant='outline'
                        disabled={config.admin_disabled_oauth}
                        onClick={() => editOAuth(slug, provider)}
                      >
                        {t('Configure')}
                      </Button>
                    </div>
                  ))}
                </div>
              )}
            </CardContent>
          </Card>
        </div>
      )}
      {form && (
        <SubsiteActionForm
          action={form}
          busy={busy}
          onClose={() => setForm(null)}
          onSubmit={async (next) => {
            const currentActivation = lifecycle.current.activation
            const current = () =>
              lifecycle.current.active &&
              lifecycle.current.activation === currentActivation
            setBusy(true)
            try {
              const success = await onAction(next)
              if (!current()) return false
              if (success) await query.refetch()
              if (!current()) return false
              return success
            } finally {
              if (current()) setBusy(false)
            }
          }}
        />
      )}
    </ResourceState>
  )
}
