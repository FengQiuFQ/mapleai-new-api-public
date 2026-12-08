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

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { getServerErrorMessage } from '@/lib/server-error-message'

import { testSelfOperatedChannel, type SelfOperatedChannel } from './api'
import { splitChannelModels } from './lib/form'

export function SelfOperatedChannelTestDialog(props: {
  row: SelfOperatedChannel
  onClose: () => void
}) {
  const { t, i18n } = useTranslation()
  const models = splitChannelModels(
    [props.row.models, props.row.test_model ?? ''].join(',')
  )
  const [model, setModel] = useState(props.row.test_model || models[0] || '')
  const [busy, setBusy] = useState(false)
  const [result, setResult] = useState<
    { time: number } | { error: string } | null
  >(null)
  const request = useRef<AbortController | null>(null)
  useEffect(() => () => request.current?.abort(), [])
  const test = async () => {
    if (busy || !model) return
    const current = new AbortController()
    request.current = current
    setBusy(true)
    setResult(null)
    try {
      const time = await testSelfOperatedChannel(
        props.row.id,
        model,
        current.signal
      )
      if (!current.signal.aborted) setResult({ time })
    } catch (error) {
      if (!current.signal.aborted) {
        setResult({
          error: getServerErrorMessage(error, t('Channel test failed')),
        })
      }
    } finally {
      if (!current.signal.aborted) setBusy(false)
    }
  }
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) props.onClose()
      }}
      title={t('Test channel')}
      description={props.row.name}
      footer={
        <>
          <Button variant='outline' onClick={props.onClose}>
            {t('Close')}
          </Button>
          <Button disabled={busy || !model} onClick={() => void test()}>
            {busy ? t('Testing...') : t('Start test')}
          </Button>
        </>
      }
    >
      <div className='space-y-4'>
        <div className='space-y-2'>
          <Label htmlFor='self-channel-test-selection'>{t('Model')}</Label>
          <NativeSelect
            id='self-channel-test-selection'
            className='w-full'
            value={model}
            disabled={busy}
            onChange={(event) => {
              setModel(event.target.value)
              setResult(null)
            }}
          >
            {models.map((item) => (
              <NativeSelectOption key={item} value={item}>
                {item}
              </NativeSelectOption>
            ))}
          </NativeSelect>
        </div>
        <p className='text-muted-foreground text-xs'>
          {t('This sends a real model request and may incur usage charges.')}
        </p>
        {result &&
          ('error' in result ? (
            <p role='alert' className='text-destructive text-sm'>
              {result.error}
            </p>
          ) : (
            <p role='status' className='text-sm'>
              {t('Channel test passed in {{seconds}} seconds', {
                seconds: formatNumber(
                  result.time,
                  toIntlLocale(i18n.resolvedLanguage || i18n.language)
                ),
              })}
            </p>
          ))}
      </div>
    </Dialog>
  )
}
