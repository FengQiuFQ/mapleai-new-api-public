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
import { useState } from 'react'
import { useFormContext } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Textarea } from '@/components/ui/textarea'
import { LEGAL_DOCUMENTS } from '@/features/legal/catalog'
import type { LegalSettingsValues } from '@/features/legal/settings'

import { SettingsSwitchField } from '../components/settings-form-layout'

export function LegalDocumentsEditor() {
  const { t } = useTranslation()
  const form = useFormContext<{ legal: LegalSettingsValues }>()
  const [documentId, setDocumentId] = useState('terms')
  const document =
    LEGAL_DOCUMENTS.find((item) => item.id === documentId) ?? LEGAL_DOCUMENTS[0]

  return (
    <div
      className='min-w-0 space-y-4 border-t pt-5'
      data-settings-form-span='full'
    >
      <h3 className='text-sm font-semibold'>{t('Legal documents')}</h3>
      <FormField
        control={form.control}
        name='legal.default_documents_enabled'
        render={({ field }) => (
          <SettingsSwitchField
            controlId='legal-default-documents'
            checked={field.value === true}
            onCheckedChange={field.onChange}
            label={t('Use built-in legal documents')}
            description={t(
              'Publishes eight documents in Chinese and English. Custom content takes priority; the existing terms confirmation remains in use.'
            )}
          />
        )}
      />
      <div className='flex flex-wrap items-end justify-between gap-3'>
        <div className='min-w-0 flex-1 space-y-2'>
          <Label htmlFor='legal-document-select'>{t('Document')}</Label>
          <Select
            value={document.id}
            onValueChange={(value) => value && setDocumentId(value)}
            items={LEGAL_DOCUMENTS.map((item) => ({
              value: item.id,
              label: t(item.labelKey),
            }))}
          >
            <SelectTrigger
              id='legal-document-select'
              className='w-full sm:max-w-sm'
            >
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {LEGAL_DOCUMENTS.map((item) => (
                <SelectItem key={item.id} value={item.id}>
                  {t(item.labelKey)}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
        <Button
          role='link'
          variant='outline'
          size='sm'
          render={
            <a
              href={`/legal/${document.id}`}
              target='_blank'
              rel='noopener noreferrer'
            />
          }
        >
          {t('View published document')}
        </Button>
      </div>
      <FormField
        key={document.settingKey}
        control={form.control}
        name={`legal.${document.settingKey}`}
        render={({ field }) => (
          <FormItem>
            <FormLabel>{t('Custom content')}</FormLabel>
            <FormControl>
              <Textarea rows={12} className='min-h-64' {...field} />
            </FormControl>
            <FormDescription>
              {t(
                'Supports Markdown, HTML, or an HTTP(S) link. Leave empty to use the built-in document when enabled; otherwise this document is hidden. Custom content is shared across languages.'
              )}
              <br />
              {t(
                'Use {{site_name}} and {{site_domain}} for the current site branding.',
                {
                  interpolation: { skipOnVariables: true },
                  site_name: '{{site_name}}',
                  site_domain: '{{site_domain}}',
                }
              )}
            </FormDescription>
            <FormMessage />
          </FormItem>
        )}
      />
    </div>
  )
}
