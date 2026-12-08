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
import { Eye, EyeOff } from 'lucide-react'
import { useCallback, useEffect, useRef, useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Textarea } from '@/components/ui/textarea'
import { UpstreamModelSelection } from '@/features/channels/components/upstream-model-selection'
import { getServerErrorMessage } from '@/lib/server-error-message'

import {
  previewSelfOperatedModels,
  SELF_OPERATED_CHANNEL_PATH,
  type SelfOperatedChannel,
} from './api'
import {
  channelDestinationChanged,
  channelForm,
  channelFormSchema,
  channelPayload,
  SELF_OPERATED_CONNECTORS,
  splitChannelModels,
  type ChannelForm,
} from './lib/form'
import { useChannelWrite } from './use-channel-write'

type Props = {
  subsiteId: number
  row?: SelfOperatedChannel
  publicName?: string
  onClose: () => void
}

export function SelfOperatedChannelEditor(props: Props) {
  const { t } = useTranslation()
  const write = useChannelWrite()
  const form = useForm<ChannelForm>({
    resolver: zodResolver(channelFormSchema(props.row)),
    defaultValues: channelForm(props.row, props.publicName),
  })
  const values = form.watch()
  const setFieldValue = form.setValue
  const [visible, setVisible] = useState(false)
  const [candidates, setCandidates] = useState<string[] | null>(null)
  const [previewError, setPreviewError] = useState<string | null>(null)
  const [previewBusy, setPreviewBusy] = useState(false)
  const preview = useRef<{
    controller: AbortController
    generation: number
  } | null>(null)
  const generation = useRef(0)
  const close = useRef(props.onClose)
  close.current = props.onClose
  const abortPreview = useCallback(() => {
    generation.current++
    preview.current?.controller.abort()
    preview.current = null
  }, [])

  // Changing an unsaved destination invalidates both its request and candidates.
  useEffect(() => {
    generation.current++
    preview.current?.controller.abort()
    preview.current = null
    setCandidates(null)
    setPreviewError(null)
    setPreviewBusy(false)
  }, [values.type, values.base_url, values.key])

  useEffect(() => {
    if (!visible) return
    const timer = window.setTimeout(() => setVisible(false), 60_000)
    return () => window.clearTimeout(timer)
  }, [visible])

  useEffect(() => {
    const hide = () => {
      if (document.visibilityState !== 'hidden') return
      setFieldValue('key', '')
      setVisible(false)
      close.current()
    }
    document.addEventListener('visibilitychange', hide)
    return () => {
      document.removeEventListener('visibilitychange', hide)
      abortPreview()
      setFieldValue('key', '')
    }
  }, [setFieldValue, abortPreview])

  const discover = async () => {
    if (
      write.busy ||
      (channelDestinationChanged(values, props.row) && !values.key.trim())
    ) {
      setPreviewError(
        t('Enter an API key after changing the channel destination or type')
      )
      return
    }
    preview.current?.controller.abort()
    const current = {
      controller: new AbortController(),
      generation: ++generation.current,
    }
    preview.current = current
    setPreviewBusy(true)
    setPreviewError(null)
    try {
      const models = await previewSelfOperatedModels(
        props.row?.id,
        {
          type: values.type,
          base_url: values.base_url.trim(),
          ...(values.key.trim() ? { key: values.key.trim() } : {}),
        },
        current.controller.signal
      )
      if (
        generation.current === current.generation &&
        !current.controller.signal.aborted
      ) {
        setCandidates(models)
      }
    } catch (error) {
      if (
        generation.current === current.generation &&
        !current.controller.signal.aborted
      ) {
        setPreviewError(
          getServerErrorMessage(error, t('Failed to fetch models'))
        )
      }
    } finally {
      if (generation.current === current.generation) setPreviewBusy(false)
    }
  }

  const submit = form.handleSubmit(async (input) => {
    const id = props.row?.id ?? 0
    const saved = await write.run({
      method: id ? 'put' : 'post',
      path: `${SELF_OPERATED_CHANNEL_PATH}${id ? `/${id}` : ''}`,
      body: channelPayload(input, props.row),
      authorization: {
        subsite_id: props.subsiteId,
        action: id ? 'channel_update' : 'channel_create',
        target_id: id,
        revision: 0,
      },
    })
    if (saved) props.onClose()
  })
  const formError = Object.values(form.formState.errors).find(
    (error) => error?.message
  )?.message

  return (
    <>
      <Dialog
        open
        onOpenChange={(open) => {
          if (!open && !write.busy) props.onClose()
        }}
        title={t(
          props.row ? 'Edit self-operated channel' : 'Add self-operated channel'
        )}
        description={t(
          'Use a separate API key for each channel. Enable its public group in group settings before accepting requests.'
        )}
        footer={
          <>
            <Button
              variant='outline'
              disabled={write.busy}
              onClick={props.onClose}
            >
              {t('Cancel')}
            </Button>
            <Button
              type='submit'
              form='self-operated-channel-form'
              disabled={write.busy}
            >
              {write.busy ? t('Saving...') : t('Save changes')}
            </Button>
          </>
        }
      >
        <form
          id='self-operated-channel-form'
          onSubmit={submit}
          className='space-y-4'
        >
          <fieldset disabled={write.busy} className='space-y-4'>
            <div className='grid gap-4 sm:grid-cols-2'>
              <div className='space-y-2'>
                <Label htmlFor='self-channel-name'>{t('Channel name')}</Label>
                <Input
                  id='self-channel-name'
                  {...form.register('name')}
                  maxLength={80}
                  required
                />
              </div>
              <div className='space-y-2'>
                <Label htmlFor='self-channel-public-name'>
                  {t('Public group name')}
                </Label>
                <Input
                  id='self-channel-public-name'
                  {...form.register('public_name')}
                  maxLength={80}
                  required={!props.row}
                />
                <p className='text-muted-foreground text-xs'>
                  {t(
                    'Users see this group name. Keep the private channel name separate.'
                  )}
                </p>
              </div>
            </div>
            <div className='grid gap-4 sm:grid-cols-2'>
              <div className='space-y-2'>
                <Label htmlFor='self-channel-type'>{t('Channel type')}</Label>
                <NativeSelect
                  id='self-channel-type'
                  {...form.register('type', { valueAsNumber: true })}
                  className='w-full'
                >
                  {SELF_OPERATED_CONNECTORS.map((connector) => (
                    <NativeSelectOption
                      key={connector.type}
                      value={connector.type}
                    >
                      {connector.name}
                    </NativeSelectOption>
                  ))}
                </NativeSelect>
              </div>
              <div className='space-y-2'>
                <Label htmlFor='self-channel-status'>{t('Status')}</Label>
                <NativeSelect
                  id='self-channel-status'
                  {...form.register('status', { valueAsNumber: true })}
                  className='w-full'
                >
                  {props.row?.status === 3 && (
                    <NativeSelectOption value={3}>
                      {t('Automatically disabled')}
                    </NativeSelectOption>
                  )}
                  <NativeSelectOption value={2}>
                    {t('Disabled')}
                  </NativeSelectOption>
                  <NativeSelectOption value={1}>
                    {t('Enabled')}
                  </NativeSelectOption>
                </NativeSelect>
              </div>
            </div>
            <div className='space-y-2'>
              <Label htmlFor='self-channel-funding-mode'>
                {t('Funding source')}
              </Label>
              <NativeSelect
                id='self-channel-funding-mode'
                {...form.register('funding_mode')}
                className='w-full'
              >
                <NativeSelectOption value='balance_only'>
                  {t('Balance only')}
                </NativeSelectOption>
                <NativeSelectOption value='bonus_only'>
                  {t('Bonus only')}
                </NativeSelectOption>
              </NativeSelect>
              <p className='text-muted-foreground text-xs'>
                {t(
                  'This channel only uses the selected wallet. It does not fall back to another funding source.'
                )}
              </p>
            </div>
            <div className='space-y-2'>
              <Label htmlFor='self-channel-endpoint'>{t('Base URL')}</Label>
              <Input
                id='self-channel-endpoint'
                {...form.register('base_url')}
                type='url'
                placeholder='https://upstream.example'
                required
                autoComplete='off'
              />
            </div>
            <div className='space-y-2'>
              <Label htmlFor='self-channel-key'>{t('API key')}</Label>
              <div className='flex gap-2'>
                <Input
                  id='self-channel-key'
                  {...form.register('key')}
                  type={visible ? 'text' : 'password'}
                  autoComplete='new-password'
                  spellCheck={false}
                  placeholder={
                    props.row?.key_configured
                      ? t('Leave empty to keep the current key')
                      : ''
                  }
                />
                <Button
                  type='button'
                  variant='outline'
                  size='icon'
                  aria-label={t(visible ? 'Hide API key' : 'Show API key')}
                  onClick={() => setVisible(!visible)}
                >
                  {visible ? (
                    <EyeOff className='size-4' />
                  ) : (
                    <Eye className='size-4' />
                  )}
                </Button>
              </div>
              <p className='text-muted-foreground text-xs'>
                {t(
                  'Saved keys are write-only. Changing the destination or type requires a new key.'
                )}
              </p>
            </div>
            <div className='space-y-2'>
              <div className='flex items-center justify-between gap-2'>
                <Label htmlFor='self-channel-models'>{t('Models')}</Label>
                <Button
                  type='button'
                  variant='outline'
                  size='sm'
                  disabled={previewBusy}
                  onClick={() => void discover()}
                >
                  {previewBusy ? t('Loading...') : t('Fetch models')}
                </Button>
              </div>
              <Textarea
                id='self-channel-models'
                {...form.register('models')}
                placeholder={t('One model per line or separated by commas')}
                required
              />
              {previewError && (
                <p role='alert' className='text-destructive text-sm'>
                  {previewError}
                </p>
              )}
              {candidates !== null && (
                <UpstreamModelSelection
                  models={candidates}
                  existingModels={splitChannelModels(props.row?.models ?? '')}
                  selected={splitChannelModels(values.models)}
                  onChange={(models) =>
                    form.setValue('models', models.join(','), {
                      shouldDirty: true,
                    })
                  }
                  summaryText={t(
                    'Select models, then save the channel to publish this list.'
                  )}
                />
              )}
            </div>
            <details className='rounded-lg border p-3'>
              <summary className='cursor-pointer text-sm'>
                {t('Advanced settings')}
              </summary>
              <div className='mt-4 space-y-4'>
                <div className='grid gap-4 sm:grid-cols-2'>
                  <div className='space-y-2'>
                    <Label htmlFor='self-channel-priority'>
                      {t('Priority')}
                    </Label>
                    <Input
                      id='self-channel-priority'
                      type='number'
                      step={1}
                      {...form.register('priority', { valueAsNumber: true })}
                    />
                  </div>
                  <div className='space-y-2'>
                    <Label htmlFor='self-channel-weight'>{t('Weight')}</Label>
                    <Input
                      id='self-channel-weight'
                      type='number'
                      min={0}
                      step={1}
                      {...form.register('weight', { valueAsNumber: true })}
                    />
                  </div>
                </div>
                <div className='space-y-2'>
                  <Label htmlFor='self-channel-test-model'>
                    {t('Test model')}
                  </Label>
                  <Input
                    id='self-channel-test-model'
                    {...form.register('test_model')}
                  />
                </div>
                <div className='space-y-2'>
                  <Label htmlFor='self-channel-mapping'>
                    {t('Model mapping')}
                  </Label>
                  <Textarea
                    id='self-channel-mapping'
                    {...form.register('model_mapping')}
                    placeholder='{"public-model":"upstream-model"}'
                  />
                </div>
              </div>
            </details>
          </fieldset>
          {(formError || write.error) && (
            <p role='alert' className='text-destructive text-sm'>
              {formError ? t(formError) : write.error}
            </p>
          )}
        </form>
      </Dialog>
      {write.dialogs}
    </>
  )
}
