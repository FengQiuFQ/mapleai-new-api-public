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
import { Check, Copy } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Textarea } from '@/components/ui/textarea'

export function ApiKeyValue(props: {
  value: string
  copied: boolean
  failed: boolean
  onCopy: () => void
}) {
  const { t } = useTranslation()
  const Icon = props.copied ? Check : Copy
  return (
    <div className='min-w-0 space-y-3'>
      <Textarea
        readOnly
        dir='ltr'
        rows={2}
        spellCheck={false}
        autoComplete='off'
        aria-label={t('Full API Key')}
        value={props.value}
        onFocus={(event) => event.currentTarget.select()}
        onClick={(event) => event.currentTarget.select()}
        className='bg-muted/50 min-h-11 resize-none px-3 py-2.5 font-mono text-sm leading-5 break-all'
      />
      {props.failed && (
        <p role='alert' className='text-destructive text-sm'>
          {t('Copy failed. Select the key and copy it manually.')}
        </p>
      )}
      <div className='flex justify-end'>
        <Button type='button' onClick={props.onCopy}>
          <Icon aria-hidden='true' />
          {props.copied ? t('Copied') : t('Copy API key')}
        </Button>
      </div>
    </div>
  )
}
