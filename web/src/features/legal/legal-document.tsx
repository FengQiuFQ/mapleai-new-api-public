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
import { useQuery } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { isAxiosError } from 'axios'
import { useTranslation } from 'react-i18next'

import { ErrorState } from '@/components/error-state'
import { PublicLayout } from '@/components/layout'
import { Footer } from '@/components/layout/components/footer'
import { RichContent } from '@/components/rich-content'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { useStatus } from '@/hooks/use-status'
import { toIntlLocale } from '@/i18n/languages'
import { isHttpUrl, isLikelyHtml } from '@/lib/content-format'
import { cn } from '@/lib/utils'

import { getLegalDocument } from './api'
import { getLegalDefinition, getLegalLinks } from './catalog'

type LegalDocumentProps = { documentId: string }

export function LegalDocument(props: LegalDocumentProps) {
  const { t, i18n } = useTranslation()
  const { status } = useStatus()
  const definition = getLegalDefinition(props.documentId)
  const language = i18n.resolvedLanguage || i18n.language
  const query = useQuery({
    queryKey: ['legal-document', definition?.id, language],
    queryFn: () => getLegalDocument(definition?.id ?? '', language),
    enabled: !!definition,
    staleTime: 60_000,
    meta: { errorToast: false },
    retry: (count, error) =>
      !(isAxiosError(error) && error.response?.status === 404) && count < 1,
  })
  const document = query.data?.data
  const content = document?.content.trim() ?? ''
  const links = getLegalLinks(status)
  const unavailable =
    !definition ||
    (isAxiosError(query.error) && query.error.response?.status === 404)
  const title = definition ? t(definition.labelKey) : t('Legal documents')

  return (
    <PublicLayout showMainContainer={false}>
      <main className='mx-auto grid w-full max-w-6xl min-w-0 gap-6 px-4 pt-24 pb-12 sm:px-6 lg:grid-cols-[220px_minmax(0,1fr)] lg:gap-10'>
        <aside className='min-w-0'>
          <p className='text-muted-foreground mb-3 text-xs font-medium tracking-wide'>
            {t('Legal documents')}
          </p>
          <nav
            aria-label={t('Legal documents')}
            className='flex gap-1 overflow-x-auto pb-2 lg:sticky lg:top-24 lg:flex-col'
          >
            {links.map((link) => {
              const selected = link.href === `/legal/${definition?.id}`
              return (
                <Link
                  key={link.href}
                  to={link.href}
                  aria-current={selected ? 'page' : undefined}
                  className={cn(
                    'focus-visible:ring-ring flex min-h-10 shrink-0 items-center rounded-lg px-3 py-2 text-sm whitespace-nowrap transition-colors outline-none focus-visible:ring-2 lg:whitespace-normal',
                    selected
                      ? 'bg-muted text-foreground font-medium'
                      : 'text-muted-foreground hover:bg-muted/50 hover:text-foreground'
                  )}
                >
                  {t(link.labelKey)}
                </Link>
              )
            })}
          </nav>
        </aside>
        <article
          className='bg-card min-w-0 rounded-xl border p-5 sm:p-8'
          aria-label={title}
        >
          <header className='mb-6 space-y-2 border-b pb-5'>
            <h1 className='text-2xl font-semibold tracking-tight sm:text-3xl'>
              {title}
            </h1>
            {document?.updated_at && (
              <p className='text-muted-foreground text-xs'>
                {t('Last updated')}:{' '}
                <time dateTime={document.updated_at}>
                  {new Date(
                    `${document.updated_at}T00:00:00Z`
                  ).toLocaleDateString(toIntlLocale(language), {
                    timeZone: 'UTC',
                  })}
                </time>
              </p>
            )}
          </header>
          {query.isLoading && definition ? (
            <div
              role='status'
              aria-label={t('Loading...')}
              className='space-y-4'
            >
              <Skeleton className='h-4 w-full' />
              <Skeleton className='h-4 w-[90%]' />
              <Skeleton className='h-4 w-[80%]' />
            </div>
          ) : null}
          {unavailable ? (
            <ErrorState
              title={t('Document not available')}
              description={t('Choose another document or contact support.')}
            />
          ) : null}
          {!unavailable && (query.isError || (!query.isLoading && !content)) ? (
            <ErrorState
              title={t('Failed to load document')}
              onRetry={() => void query.refetch()}
            />
          ) : null}
          {!unavailable && content && !query.isError ? (
            <LegalContent content={content} />
          ) : null}
        </article>
      </main>
      <Footer />
    </PublicLayout>
  )
}

function LegalContent(props: { content: string }) {
  const { t } = useTranslation()
  if (isHttpUrl(props.content)) {
    return (
      <div className='space-y-4'>
        <p className='text-muted-foreground text-sm'>
          {t(
            'The administrator configured an external link for this document.'
          )}
        </p>
        <Button
          role='link'
          render={
            <a href={props.content} target='_blank' rel='noopener noreferrer' />
          }
        >
          {t('View document')}
        </Button>
      </div>
    )
  }
  if (isLikelyHtml(props.content)) {
    return (
      <RichContent mode='html' htmlVariant='isolated' content={props.content} />
    )
  }
  return (
    <RichContent
      mode='markdown'
      content={props.content}
      className='prose-neutral dark:prose-invert max-w-none [overflow-wrap:anywhere]'
    />
  )
}
