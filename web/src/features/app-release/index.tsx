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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useEffect, useRef, useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { CopyButton } from '@/components/copy-button'
import { ErrorState } from '@/components/error-state'
import { SectionPageLayout } from '@/components/layout/components/section-page-layout'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import {
  Form,
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { FormNavigationGuard } from '@/features/system-settings/components/form-navigation-guard'

import {
  appReleaseQueryKey,
  getAppRelease,
  saveAppRelease,
  type AppReleaseConfig,
  type ReleaseChannel,
} from './api'
import {
  appReleaseFormSchema,
  releaseConfiguration,
  releaseFormValues,
  type AppReleaseFormValues,
} from './form'

const empty: AppReleaseConfig = {
  enabled: false,
  revision: 0,
  latest: null,
  min_supported_version_code: 0,
}
const fields = [
  { name: 'version_name', label: 'Version name', type: 'text' },
  { name: 'version_code', label: 'Version code', type: 'text' },
  { name: 'published_at', label: 'Publish date', type: 'datetime-local' },
  {
    name: 'min_supported_version_code',
    label: 'Minimum supported version code',
    type: 'text',
  },
  { name: 'url', label: 'APK download URL', type: 'url' },
  { name: 'size', label: 'APK size in bytes', type: 'text' },
  { name: 'sha256', label: 'APK SHA-256', type: 'text' },
  {
    name: 'signing_cert_sha256',
    label: 'Signing certificate SHA-256',
    type: 'text',
  },
] as const

export function AppReleaseSettings() {
  const { t } = useTranslation()
  const client = useQueryClient()
  const [channel, setChannel] = useState<ReleaseChannel>('stable')
  const loadedRevision = useRef(0)
  const query = useQuery({
    queryKey: appReleaseQueryKey(channel),
    queryFn: ({ signal }) => getAppRelease(channel, signal),
  })
  const form = useForm<AppReleaseFormValues>({
    resolver: zodResolver(appReleaseFormSchema),
    defaultValues: releaseFormValues(empty),
  })
  const mutation = useMutation({
    mutationFn: (values: AppReleaseFormValues) =>
      saveAppRelease(
        channel,
        releaseConfiguration(values, loadedRevision.current)
      ),
    onSuccess: (config) => {
      loadedRevision.current = config.revision
      client.setQueryData(appReleaseQueryKey(channel), config)
      form.reset(releaseFormValues(config))
      toast.success(t('Saved successfully'))
    },
  })
  const dirty = form.formState.isDirty
  useEffect(() => {
    if (query.data && !dirty) {
      loadedRevision.current = query.data.revision
      form.reset(releaseFormValues(query.data))
    }
  }, [query.data, dirty, form])
  const manifest = `${window.location.origin}/api/app/release/manifest.json?platform=android&channel=${channel}`
  let releaseStatus = t('Not configured')
  if (query.data?.latest) {
    releaseStatus = query.data.enabled ? t('Published') : t('Unpublished')
  }
  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>
        {t('Application releases')}
      </SectionPageLayout.Title>
      <SectionPageLayout.Actions>
        <Button
          variant='outline'
          disabled={query.isFetching || mutation.isPending || dirty}
          onClick={() => query.refetch()}
        >
          {t('Refresh')}
        </Button>
        <Button
          type='submit'
          form='app-release-form'
          disabled={!dirty || mutation.isPending || !query.data}
        >
          {mutation.isPending ? t('Saving...') : t('Save')}
        </Button>
      </SectionPageLayout.Actions>
      <SectionPageLayout.Toolbar>
        <div className='flex flex-wrap items-center gap-3'>
          <span className='text-sm font-medium'>Maple_Code · Android</span>
          <Select
            value={channel}
            disabled={dirty || mutation.isPending}
            onValueChange={(value) => {
              if (value === 'stable' || value === 'beta') setChannel(value)
            }}
          >
            <SelectTrigger className='w-36' aria-label={t('Release channel')}>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value='stable'>{t('Stable')}</SelectItem>
              <SelectItem value='beta'>{t('Beta')}</SelectItem>
            </SelectContent>
          </Select>
          <span className='text-muted-foreground text-sm'>{releaseStatus}</span>
        </div>
      </SectionPageLayout.Toolbar>
      <SectionPageLayout.Content>
        {query.isPending && <LoadingState />}
        {query.isError && <ErrorState onRetry={() => query.refetch()} />}
        {!query.isPending && !query.isError && (
          <>
            <div className='mb-6 flex items-center gap-2 rounded-lg border p-4'>
              <div className='min-w-0 flex-1'>
                <p className='text-sm font-medium'>{t('Update manifest')}</p>
                <p className='text-muted-foreground text-xs break-all'>
                  {manifest}
                </p>
              </div>
              <CopyButton value={manifest} />
            </div>
            <p className='text-muted-foreground mb-6 text-sm'>
              {t(
                'Publish only verified release files. An unpublished or unconfigured release is not offered to clients.'
              )}
            </p>
            <Form {...form}>
              <FormNavigationGuard when={dirty || mutation.isPending} />
              <form
                id='app-release-form'
                onSubmit={form.handleSubmit((values) =>
                  mutation.mutate(values)
                )}
                className='space-y-6'
              >
                <fieldset disabled={mutation.isPending} className='space-y-6'>
                  <FormField
                    control={form.control}
                    name='enabled'
                    render={({ field }) => (
                      <FormItem className='flex items-center justify-between rounded-lg border p-4'>
                        <FormLabel>{t('Publish release')}</FormLabel>
                        <FormControl>
                          <Switch
                            checked={field.value}
                            onCheckedChange={field.onChange}
                          />
                        </FormControl>
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                  <div className='grid gap-6 md:grid-cols-2'>
                    {fields.map((item) => (
                      <FormField
                        key={item.name}
                        control={form.control}
                        name={item.name}
                        render={({ field }) => (
                          <FormItem>
                            <FormLabel>{t(item.label)}</FormLabel>
                            <FormControl>
                              <Input
                                {...field}
                                type={item.type}
                                step={
                                  item.type === 'datetime-local' ? 1 : undefined
                                }
                                autoComplete='off'
                              />
                            </FormControl>
                            <FormMessage />
                          </FormItem>
                        )}
                      />
                    ))}
                  </div>
                  <FormField
                    control={form.control}
                    name='notes'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{t('Release notes')}</FormLabel>
                        <FormControl>
                          <Textarea {...field} rows={5} />
                        </FormControl>
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                </fieldset>
                <div className='flex justify-end'>
                  <Button
                    type='button'
                    variant='outline'
                    disabled={!dirty || mutation.isPending}
                    onClick={() =>
                      form.reset(releaseFormValues(query.data ?? empty))
                    }
                  >
                    {t('Reset')}
                  </Button>
                </div>
              </form>
            </Form>
          </>
        )}
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
