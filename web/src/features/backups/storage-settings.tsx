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
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { useAuthStore } from '@/stores/auth-store'

import type {
  BackupAction,
  BackupConfiguration,
  BackupGitHub,
  BackupS3,
  BackupSchedule,
} from './api'

const defaultS3: BackupS3 = {
  endpoint: '',
  region: 'auto',
  bucket: '',
  access_key_id: '',
  prefix: 'backups/',
  force_path_style: false,
}
const defaultGitHub: BackupGitHub = {
  repository: '',
  tag_prefix: 'mapleai-backup',
  api_base_url: 'https://api.github.com',
}
const defaultSchedule: BackupSchedule = {
  enabled: false,
  cron_expr: '0 2 * * *',
  retain_days: 14,
  retain_count: 14,
  disable_cleanup: false,
  storage_provider: 's3',
  critical_only: false,
  age_recipients: [],
  max_rate_mbps: 0,
}

export function StorageSettings({
  config,
  busy,
  run,
}: {
  config: BackupConfiguration
  busy: boolean
  run: <T>(
    action: BackupAction,
    id: string,
    input: unknown
  ) => Promise<T | undefined>
}) {
  const { t } = useTranslation()
  const [s3, setS3] = useState({
    ...defaultS3,
    ...config.s3,
    secret_access_key: '',
  })
  const [github, setGitHub] = useState({
    ...defaultGitHub,
    ...config.github,
    token: '',
  })
  const [schedule, setSchedule] = useState({
    ...defaultSchedule,
    ...config.schedule,
  })
  const s3Secret = useRef<HTMLInputElement>(null)
  const githubToken = useRef<HTMLInputElement>(null)
  useEffect(() => {
    const secret = s3Secret.current
    const token = githubToken.current
    const clear = () => {
      if (secret) secret.value = ''
      if (token) token.value = ''
    }
    const unsubscribe = useAuthStore.subscribe((state, previous) => {
      if (
        state.auth.user?.id !== previous.auth.user?.id ||
        state.auth.session?.sid !== previous.auth.session?.sid
      ) {
        clear()
      }
    })
    return () => {
      unsubscribe()
      clear()
    }
  }, [])
  async function saveS3(action: BackupAction) {
    try {
      const result = await run(action, '', {
        ...s3,
        secret_access_key: s3Secret.current?.value ?? '',
      })
      if (result !== undefined) {
        toast.success(
          t(
            action === 'test_s3'
              ? 'Connection test succeeded'
              : 'Backup settings saved'
          )
        )
      }
    } finally {
      if (s3Secret.current) s3Secret.current.value = ''
    }
  }
  async function saveGitHub(action: BackupAction) {
    try {
      const result = await run(action, '', {
        repository: github.repository,
        tag_prefix: github.tag_prefix,
        api_base_url: github.api_base_url,
        token: githubToken.current?.value ?? '',
      })
      if (result !== undefined) {
        toast.success(
          t(
            action === 'test_github'
              ? 'Connection test succeeded'
              : 'Backup settings saved'
          )
        )
      }
    } finally {
      if (githubToken.current) githubToken.current.value = ''
    }
  }
  return (
    <div className='grid gap-4 xl:grid-cols-2'>
      <Card>
        <CardHeader>
          <CardTitle>{t('S3 compatible storage')}</CardTitle>
        </CardHeader>
        <CardContent className='space-y-3'>
          {(
            ['endpoint', 'region', 'bucket', 'access_key_id', 'prefix'] as const
          ).map((key) => (
            <Field
              key={key}
              label={t(
                {
                  endpoint: 'Endpoint URL',
                  region: 'Region',
                  bucket: 'Bucket',
                  access_key_id: 'Access key ID',
                  prefix: 'Object prefix',
                }[key]
              )}
              value={s3[key]}
              disabled={busy}
              onChange={(value) => setS3({ ...s3, [key]: value })}
            />
          ))}
          <Label htmlFor='backup-s3-secret'>{t('Secret access key')}</Label>
          <Input
            ref={s3Secret}
            id='backup-s3-secret'
            type='password'
            autoComplete='new-password'
            disabled={busy}
            placeholder={
              config.s3_configured
                ? t('Configured; leave blank to keep')
                : t('Not configured')
            }
          />
          <Toggle
            label={t('Use path style')}
            value={s3.force_path_style}
            disabled={busy}
            onChange={(value) => setS3({ ...s3, force_path_style: value })}
          />
          <div className='flex gap-2'>
            <Button disabled={busy} onClick={() => void saveS3('s3_config')}>
              {t('Save changes')}
            </Button>
            <Button
              variant='outline'
              disabled={busy}
              onClick={() => void saveS3('test_s3')}
            >
              {t('Test connection')}
            </Button>
          </div>
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>{t('Private GitHub Releases')}</CardTitle>
        </CardHeader>
        <CardContent className='space-y-3'>
          {(['repository', 'tag_prefix', 'api_base_url'] as const).map(
            (key) => (
              <Field
                key={key}
                label={t(
                  {
                    repository: 'Private repository (owner/repo)',
                    tag_prefix: 'Release tag prefix',
                    api_base_url: 'GitHub API URL',
                  }[key]
                )}
                value={github[key]}
                disabled={busy}
                onChange={(value) => setGitHub({ ...github, [key]: value })}
              />
            )
          )}
          <Label htmlFor='backup-github-token'>
            {t('GitHub access token')}
          </Label>
          <Input
            ref={githubToken}
            id='backup-github-token'
            type='password'
            autoComplete='new-password'
            disabled={busy}
            placeholder={
              config.github_configured
                ? t('Configured; leave blank to keep')
                : t('Not configured')
            }
          />
          <p className='text-muted-foreground text-xs'>
            {t(
              'GitHub backups require a private repository and age encryption. Changing the repository or API origin requires a replacement token.'
            )}
          </p>
          <div className='flex gap-2'>
            <Button
              disabled={busy}
              onClick={() => void saveGitHub('github_config')}
            >
              {t('Save changes')}
            </Button>
            <Button
              variant='outline'
              disabled={busy}
              onClick={() => void saveGitHub('test_github')}
            >
              {t('Test connection')}
            </Button>
          </div>
        </CardContent>
      </Card>
      <Card className='xl:col-span-2'>
        <CardHeader>
          <CardTitle>{t('Backup schedule and retention')}</CardTitle>
        </CardHeader>
        <CardContent className='space-y-4'>
          <Toggle
            label={t('Enable scheduled backups')}
            value={schedule.enabled}
            disabled={busy}
            onChange={(enabled) => setSchedule({ ...schedule, enabled })}
          />
          <div className='grid gap-3 sm:grid-cols-2'>
            <Field
              label={t('Cron schedule (UTC)')}
              value={schedule.cron_expr}
              disabled={busy}
              onChange={(cron_expr) => setSchedule({ ...schedule, cron_expr })}
            />
            <div className='space-y-2'>
              <Label htmlFor='backup-provider'>{t('Storage provider')}</Label>
              <Select
                items={[
                  { value: 's3', label: 'S3 / R2' },
                  { value: 'github', label: 'GitHub' },
                ]}
                value={schedule.storage_provider}
                disabled={busy}
                onValueChange={(value) =>
                  setSchedule({
                    ...schedule,
                    storage_provider: value === 'github' ? 'github' : 's3',
                  })
                }
              >
                <SelectTrigger id='backup-provider' className='w-full'>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value='s3'>S3 / R2</SelectItem>
                  <SelectItem value='github'>GitHub</SelectItem>
                </SelectContent>
              </Select>
            </div>
            {(['retain_days', 'retain_count', 'max_rate_mbps'] as const).map(
              (key) => (
                <Field
                  key={key}
                  label={t(
                    {
                      retain_days: 'Retain days (0 means no expiry)',
                      retain_count: 'Retain count (0 means unlimited)',
                      max_rate_mbps: 'Maximum export MB/s (0 means unlimited)',
                    }[key]
                  )}
                  value={String(schedule[key])}
                  disabled={busy}
                  onChange={(value) =>
                    setSchedule({ ...schedule, [key]: Number(value) })
                  }
                  type='number'
                />
              )
            )}
          </div>
          <Toggle
            label={t('Keep all remote archives')}
            value={schedule.disable_cleanup}
            disabled={busy}
            onChange={(disable_cleanup) =>
              setSchedule({ ...schedule, disable_cleanup })
            }
          />
          <Toggle
            label={t('Critical tables only')}
            value={schedule.critical_only}
            disabled={busy}
            onChange={(critical_only) =>
              setSchedule({ ...schedule, critical_only })
            }
          />
          <Label htmlFor='backup-age'>
            {t('Age public recipient keys (one per line)')}
          </Label>
          <Textarea
            id='backup-age'
            value={schedule.age_recipients.join('\n')}
            disabled={busy}
            onChange={(event) =>
              setSchedule({
                ...schedule,
                age_recipients: event.target.value
                  .split(/\r?\n/)
                  .filter(Boolean),
              })
            }
          />
          <p className='text-muted-foreground text-xs'>
            {t(
              'Enter age1 public keys only. Keep the private keys offline; the server never needs them.'
            )}
          </p>
          <Button
            disabled={busy}
            onClick={() => void run('schedule', '', schedule)}
          >
            {t('Save changes')}
          </Button>
        </CardContent>
      </Card>
    </div>
  )
}
function Field({
  label,
  value,
  onChange,
  disabled,
  type = 'text',
}: {
  label: string
  value: string
  onChange: (value: string) => void
  disabled: boolean
  type?: string
}) {
  return (
    <label className='block space-y-1.5'>
      <span className='text-sm font-medium'>{label}</span>
      <Input
        value={value}
        type={type}
        disabled={disabled}
        onChange={(event) => onChange(event.target.value)}
        autoComplete='off'
      />
    </label>
  )
}
function Toggle({
  label,
  value,
  onChange,
  disabled,
}: {
  label: string
  value: boolean
  onChange: (value: boolean) => void
  disabled: boolean
}) {
  return (
    <label className='flex items-center justify-between gap-3'>
      <span className='text-sm font-medium'>{label}</span>
      <Switch checked={value} disabled={disabled} onCheckedChange={onChange} />
    </label>
  )
}
