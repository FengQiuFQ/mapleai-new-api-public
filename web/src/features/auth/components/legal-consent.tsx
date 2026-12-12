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
import {
  ExternalLink,
  FileText,
  Scale,
  ShieldCheck,
  type LucideIcon,
} from 'lucide-react'
import { Fragment, useId, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { IconBadge } from '@/components/ui/icon-badge'
import { Label } from '@/components/ui/label'
import { getLegalLinks } from '@/features/legal/catalog'
import { cn } from '@/lib/utils'

import type { SystemStatus } from '../types'

interface LegalConsentProps {
  status: SystemStatus | null
  checked: boolean
  onCheckedChange: (nextValue: boolean) => void
  className?: string
}

type LegalDocument = {
  key: string
  label: string
  href: string
  Icon: LucideIcon
}

const DOCUMENT_LINK_CLASS =
  'text-foreground font-medium underline-offset-4 hover:underline'

export function LegalConsent(props: LegalConsentProps) {
  const { t } = useTranslation()
  const summaryId = useId()
  const [reviewOpen, setReviewOpen] = useState(false)

  const documents: LegalDocument[] = []
  if (props.status?.user_agreement_enabled) {
    documents.push({
      key: 'user-agreement',
      label: t('User Agreement'),
      href: '/user-agreement',
      Icon: FileText,
    })
  }
  if (props.status?.privacy_policy_enabled) {
    documents.push({
      key: 'privacy-policy',
      label: t('Privacy Policy'),
      href: '/privacy-policy',
      Icon: ShieldCheck,
    })
  }

  if (documents.length === 0) {
    return null
  }

  const reviewDocuments = getLegalLinks(props.status).map((link) => ({
    key: link.href,
    href: link.href,
    label: t(link.labelKey),
    Icon: link.href.includes('privacy') ? ShieldCheck : FileText,
  }))

  const handleChange = (value: boolean) => {
    props.onCheckedChange(value === true)
  }

  const decide = (accepted: boolean) => {
    props.onCheckedChange(accepted)
    setReviewOpen(false)
  }

  return (
    <div className={cn('flex items-start gap-2', props.className)}>
      <Checkbox
        id='legal-consent'
        aria-labelledby={summaryId}
        checked={props.checked}
        onCheckedChange={handleChange}
        className='mt-0.5'
      />
      <p className='text-muted-foreground min-w-0 flex-1 text-[13px] leading-5'>
        <span id={summaryId}>
          <Label
            htmlFor='legal-consent'
            className='inline text-[13px] leading-5 font-normal'
          >
            {t('I have read and agree to the')}
          </Label>{' '}
          {documents.map((doc, index) => (
            <Fragment key={doc.key}>
              {index > 0 && ` ${t('and')} `}
              <a
                href={doc.href}
                target='_blank'
                rel='noopener noreferrer'
                className={DOCUMENT_LINK_CLASS}
              >
                {doc.label}
              </a>
            </Fragment>
          ))}
        </span>
        .{' '}
        <Button
          type='button'
          variant='link'
          onClick={() => setReviewOpen(true)}
          className='text-muted-foreground hover:text-foreground inline h-auto p-0 text-[13px] font-normal underline'
        >
          {t('Review terms')}
        </Button>
      </p>

      <Dialog
        open={reviewOpen}
        onOpenChange={setReviewOpen}
        title={
          <>
            <IconBadge
              size='lg'
              className='bg-muted/40 text-foreground absolute start-0 top-0 rounded-lg border'
            >
              <Scale />
            </IconBadge>
            {t('Legal terms')}
          </>
        }
        description={t('Read the documents below, then accept to continue.')}
        contentClassName='sm:max-w-xl'
        headerClassName='relative min-h-10 justify-center gap-1.5 ps-14 pe-6'
        titleClassName='text-lg leading-6 font-semibold'
        footerClassName='grid grid-cols-2 gap-3'
        footer={
          <>
            <Button
              type='button'
              variant='outline'
              className='h-10 w-full'
              onClick={() => decide(false)}
            >
              {t('Decline')}
            </Button>
            <Button
              type='button'
              className='h-10 w-full'
              onClick={() => decide(true)}
            >
              {t('Accept')}
            </Button>
          </>
        }
      >
        <p className='text-muted-foreground text-xs font-medium tracking-wider uppercase'>
          {t('Related documents')}
        </p>
        <ul className='mt-3 grid gap-3 sm:grid-cols-2'>
          {reviewDocuments.map((doc) => (
            <li key={doc.key} className='min-w-0'>
              <a
                href={doc.href}
                target='_blank'
                rel='noopener noreferrer'
                title={t('Open in new tab')}
                className='maple-press hover:bg-muted/50 focus-visible:ring-ring/50 flex min-h-14 items-center gap-3 rounded-lg border px-3 py-2.5 transition-colors outline-none focus-visible:ring-3'
              >
                <IconBadge
                  size='md'
                  className='bg-muted/40 text-foreground border'
                >
                  <doc.Icon />
                </IconBadge>
                <span className='min-w-0 flex-1 truncate text-sm font-medium'>
                  {doc.label}
                </span>
                <ExternalLink
                  aria-hidden='true'
                  className='text-muted-foreground size-4 shrink-0'
                />
              </a>
            </li>
          ))}
        </ul>
      </Dialog>
    </div>
  )
}
