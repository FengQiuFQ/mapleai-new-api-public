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
import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Label } from '@/components/ui/label'
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group'
import { useCopyToClipboard } from '@/hooks/use-copy-to-clipboard'

export type RedemptionExportData = {
  keys: string[]
  name: string
  quota: string
  partial?: boolean
}

type RedemptionsExportDialogProps = {
  data: RedemptionExportData
  onClose: () => void
}

export function RedemptionsExportDialog(props: RedemptionsExportDialogProps) {
  const { t } = useTranslation()
  const id = useId()
  const [saveToFile, setSaveToFile] = useState(false)
  const [format, setFormat] = useState<'txt' | 'md'>('txt')
  const [includeName, setIncludeName] = useState(true)
  const [includeQuota, setIncludeQuota] = useState(true)
  const { copyToClipboard, copiedText } = useCopyToClipboard()
  const [copied, setCopied] = useState(new Set<number>())
  const [confirmClose, setConfirmClose] = useState(false)
  const codes = props.data.keys
  const allCodes = codes.join('\n')
  const copy = async (index?: number) => {
    if (await copyToClipboard(index === undefined ? allCodes : codes[index])) {
      setCopied((prev) =>
        index === undefined ? new Set(codes.keys()) : new Set(prev).add(index)
      )
      setConfirmClose(false)
    }
  }
  const requestClose = () => {
    if (copied.size === codes.length) props.onClose()
    else setConfirmClose(true)
  }

  const handleComplete = () => {
    if (!saveToFile) {
      requestClose()
      return
    }
    const headers: string[] = []
    if (includeName) headers.push(t('Name'))
    headers.push(t('Code'))
    if (includeQuota) headers.push(t('Quota'))

    const rows = props.data.keys.map((key) => {
      const row: string[] = []
      if (includeName) row.push(props.data.name)
      row.push(key)
      if (includeQuota) row.push(props.data.quota)
      return row.map((value) => value.replaceAll(/[\t\r\n]+/g, ' '))
    })

    let content = `${rows.map((row) => row.join('\t')).join('\n')}\n`
    if (format === 'md') {
      const markdownRows = [headers, headers.map(() => '---'), ...rows]
      const markdownLines = markdownRows.map((row, index) => {
        const cells =
          index === 1
            ? row
            : row.map((value) =>
                value
                  .replaceAll('&', '&amp;')
                  .replaceAll(/[\\`*_[\]|<>]/g, '\\$&')
              )
        return `| ${cells.join(' | ')} |`
      })
      content = `${markdownLines.join('\n')}\n`
    }

    const blob = new Blob([content], {
      type:
        format === 'md'
          ? 'text/markdown;charset=utf-8'
          : 'text/plain;charset=utf-8',
    })
    try {
      const url = URL.createObjectURL(blob)
      const link = document.createElement('a')
      try {
        link.href = url
        link.download = `redemption-codes-${Date.now()}.${format}`
        document.body.append(link)
        link.click()
      } finally {
        link.remove()
        window.setTimeout(() => URL.revokeObjectURL(url), 1000)
      }
      props.onClose()
    } catch {
      toast.error(t('Download failed. Copy the codes before closing.'))
    }
  }

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) requestClose()
      }}
      title={t('Redemption codes created')}
      description={
        props.data.partial
          ? t(
              'Only {{count}} codes were returned. Check the list before retrying.',
              { count: codes.length }
            )
          : t('Successfully created {{count}} redemption codes', {
              count: props.data.keys.length,
            })
      }
      contentClassName='sm:max-w-md'
      bodyClassName='space-y-5'
      footer={
        confirmClose ? (
          <>
            <Button variant='outline' onClick={() => setConfirmClose(false)}>
              {t('Cancel')}
            </Button>
            <Button variant='destructive' onClick={props.onClose}>
              {t('Close without saving')}
            </Button>
          </>
        ) : (
          <Button onClick={handleComplete}>{t('Done')}</Button>
        )
      }
    >
      <p role='status' className='text-muted-foreground text-sm'>
        {t('Redemption codes are shown only once. Save them before closing.')}
      </p>
      <div className='min-w-0 space-y-2'>
        <div className='flex items-center justify-between gap-3 text-sm'>
          <span
            className='min-w-0 truncate font-medium'
            title={props.data.name}
          >
            {props.data.name}
          </span>
          <span className='shrink-0 tabular-nums'>{props.data.quota}</span>
          {codes.length > 1 && (
            <Button
              type='button'
              size='sm'
              variant='outline'
              onClick={() => copy()}
            >
              {copiedText === allCodes ? <Check /> : <Copy />}
              {t('Copy All')}
            </Button>
          )}
        </div>
        <ul
          aria-label={t('Redemption Codes')}
          className='bg-muted/40 max-h-[min(36vh,18rem)] divide-y overflow-y-auto rounded-lg border'
        >
          {codes.map((code, index) => (
            <li
              key={code}
              className='flex items-center gap-2 py-1.5 ps-3 pe-1.5'
            >
              <code
                dir='ltr'
                className='min-w-0 flex-1 font-mono text-sm break-all select-all'
              >
                {code}
              </code>
              <Button
                type='button'
                size='icon-sm'
                variant='ghost'
                aria-label={t('Copy redemption code')}
                title={t('Copy redemption code')}
                onClick={() => copy(index)}
              >
                {copiedText === code ? (
                  <Check className='text-success' />
                ) : (
                  <Copy />
                )}
              </Button>
            </li>
          ))}
        </ul>
      </div>
      {confirmClose && (
        <p role='alert' className='text-destructive text-sm'>
          {t('Unsaved codes cannot be viewed again.')}
        </p>
      )}
      <div className='flex items-center gap-2'>
        <Checkbox
          id={`${id}-save-file`}
          checked={saveToFile}
          onCheckedChange={(checked) => {
            setSaveToFile(checked)
            setConfirmClose(false)
          }}
        />
        <Label htmlFor={`${id}-save-file`}>{t('Save as a file')}</Label>
      </div>
      {saveToFile && (
        <div className='space-y-4 pl-6'>
          <RadioGroup
            value={format}
            onValueChange={(value) => {
              if (value === 'txt' || value === 'md') {
                setFormat(value)
              }
            }}
            aria-label={t('Save redemption codes')}
            className='flex flex-wrap gap-x-5 gap-y-3'
          >
            {[
              { value: 'txt', label: t('Save as TXT') },
              { value: 'md', label: t('Save as Markdown') },
            ].map((option) => (
              <div key={option.value} className='flex items-center gap-2'>
                <RadioGroupItem
                  value={option.value}
                  id={`${id}-${option.value}`}
                />
                <Label htmlFor={`${id}-${option.value}`}>{option.label}</Label>
              </div>
            ))}
          </RadioGroup>
          <div className='flex flex-wrap gap-6'>
            <div className='flex items-center gap-2'>
              <Checkbox
                id={`${id}-name`}
                checked={includeName}
                onCheckedChange={setIncludeName}
              />
              <Label htmlFor={`${id}-name`}>{t('Include name')}</Label>
            </div>
            <div className='flex items-center gap-2'>
              <Checkbox
                id={`${id}-quota`}
                checked={includeQuota}
                onCheckedChange={setIncludeQuota}
              />
              <Label htmlFor={`${id}-quota`}>{t('Include quota')}</Label>
            </div>
          </div>
        </div>
      )}
    </Dialog>
  )
}
