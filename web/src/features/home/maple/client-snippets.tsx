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
import { Link } from '@tanstack/react-router'
import { ArrowRight } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import {
  PROTOCOL_LABELS,
  type ConnectContext,
} from '@/features/connect/lib/agents'

import type { LandingClient, LandingSnippet } from '../lib/landing-clients'

type ClientSnippetsProps = {
  client: LandingClient
  ctx: ConnectContext
  isAuthenticated: boolean
}

/**
 * One client's configuration: its files as tabs, the selected file as plain
 * text, and where to go next. Plain `<pre>` on purpose — the landing page
 * stays free of the editor bundle the console uses for highlighting.
 */
export function ClientSnippets(props: ClientSnippetsProps) {
  const { t } = useTranslation()
  const snippets = props.client.snippets(props.ctx)
  const [snippetId, setSnippetId] = useState(snippets[0]?.id ?? '')
  const snippet = snippets.find((item) => item.id === snippetId) ?? snippets[0]
  if (!snippet) return null

  const labelOf = (item: LandingSnippet) =>
    item.translateLabel ? t(item.label) : item.label
  const facts = [
    t('Protocol: {{protocol}}', {
      protocol: PROTOCOL_LABELS[props.client.protocol],
    }),
  ]
  if (props.client.oneClick) facts.push(t('One-click import from the console'))

  return (
    <div className='flex h-full min-w-0 flex-col'>
      <div className='flex h-11 items-center gap-2 border-b pr-1.5 pl-2'>
        {snippets.length > 1 ? (
          <Tabs
            value={snippet.id}
            onValueChange={(value) => setSnippetId(String(value))}
            className='min-w-0 flex-1'
          >
            <div className='no-scrollbar overflow-x-auto pb-0.5'>
              <TabsList
                variant='line'
                aria-label={t('Configuration files')}
                className='justify-start gap-1'
              >
                {snippets.map((item) => (
                  <TabsTrigger
                    key={item.id}
                    value={item.id}
                    className='flex-none px-2 font-mono text-xs'
                  >
                    {labelOf(item)}
                  </TabsTrigger>
                ))}
              </TabsList>
            </div>
          </Tabs>
        ) : (
          <span className='text-muted-foreground min-w-0 flex-1 truncate px-2 font-mono text-xs'>
            {labelOf(snippet)}
          </span>
        )}
        <CopyButton
          value={snippet.code}
          tooltip={t('Copy code')}
          aria-label={t('Copy code')}
        />
      </div>

      <pre className='min-h-0 flex-1 overflow-x-auto px-5 py-4 font-mono text-[13px] leading-6'>
        <code>{snippet.code}</code>
      </pre>

      <div className='flex flex-wrap items-center justify-between gap-x-6 gap-y-2 border-t px-5 py-3'>
        <p className='text-muted-foreground text-xs'>{facts.join(' · ')}</p>
        <NextStepLink
          client={props.client}
          isAuthenticated={props.isAuthenticated}
        />
      </div>
    </div>
  )
}

function NextStepLink(props: {
  client: LandingClient
  isAuthenticated: boolean
}) {
  const { t } = useTranslation()
  const className =
    'text-foreground group inline-flex items-center gap-1 text-xs font-medium'
  const arrow = (
    <ArrowRight className='size-3.5 transition-transform group-hover:translate-x-0.5' />
  )

  // The guides fill in the visitor's own key, so they live behind sign-in.
  if (!props.isAuthenticated) {
    return (
      <Link to='/sign-up' className={className}>
        {t('Sign up to get it with your key filled in')}
        {arrow}
      </Link>
    )
  }
  if (props.client.guideId) {
    return (
      <Link
        to='/connect/$agentId'
        params={{ agentId: props.client.guideId }}
        className={className}
      >
        {t('Open the full guide')}
        {arrow}
      </Link>
    )
  }
  return (
    <Link to='/connect' className={className}>
      {t('Connect hub')}
      {arrow}
    </Link>
  )
}
