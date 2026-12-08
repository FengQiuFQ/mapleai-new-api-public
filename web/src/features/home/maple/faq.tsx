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
import { lazy, Suspense } from 'react'
import { useTranslation } from 'react-i18next'

import {
  Accordion,
  AccordionContent,
  AccordionItem,
  AccordionTrigger,
} from '@/components/ui/accordion'
import { useFAQ } from '@/features/dashboard/hooks/use-status-data'

import { LandingSection } from './section'

// The markdown renderer is large; a closed panel never mounts, so it loads only
// when a visitor opens their first answer.
const Markdown = lazy(() =>
  import('@/components/ui/markdown').then((module) => ({
    default: module.Markdown,
  }))
)

/** The operator's FAQ. Renders nothing when it is turned off or empty. */
export function MapleFaq() {
  const { t } = useTranslation()
  const faq = useFAQ()
  const items = faq.items.filter((item) => item.question && item.answer)

  if (items.length === 0) return null

  return (
    <LandingSection
      split
      eyebrow={t('FAQ')}
      title={t('Before you start')}
      description={t(
        'What people usually ask about keys, billing and connecting.'
      )}
    >
      <Accordion className='border-t'>
        {items.map((item) => (
          <AccordionItem
            key={String(item.id ?? item.question)}
            value={String(item.id ?? item.question)}
          >
            <AccordionTrigger className='py-4 text-[15px] hover:no-underline'>
              {item.question}
            </AccordionTrigger>
            <AccordionContent className='text-muted-foreground pb-5'>
              <Suspense
                fallback={
                  <p className='text-sm leading-relaxed whitespace-pre-line'>
                    {item.answer}
                  </p>
                }
              >
                <Markdown className='text-sm leading-relaxed'>
                  {item.answer}
                </Markdown>
              </Suspense>
            </AccordionContent>
          </AccordionItem>
        ))}
      </Accordion>
    </LandingSection>
  )
}
