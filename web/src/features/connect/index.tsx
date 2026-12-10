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
import { ArrowUpRight, Zap } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { SectionPageLayout } from '@/components/layout/components/section-page-layout'
import { Badge } from '@/components/ui/badge'
import { getLobeIcon } from '@/lib/lobe-icon'

import { AgentSetupButton } from './components/agent-setup-button'
import { CONNECT_AGENTS, PROTOCOL_LABELS } from './lib/agents'

/** Console page listing every agent and client that can be set up. */
export function ConnectHub() {
  const { t } = useTranslation()

  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>
        {t('Agent setup guide')}
      </SectionPageLayout.Title>
      <SectionPageLayout.Actions>
        <AgentSetupButton />
      </SectionPageLayout.Actions>
      <SectionPageLayout.Content>
        <p className='text-muted-foreground mb-5 max-w-2xl text-sm'>
          {t(
            'Pick a tool to get a ready-to-paste configuration with your own key, or import it in one click.'
          )}
        </p>
        <ul className='grid gap-3 sm:grid-cols-2 xl:grid-cols-3'>
          {CONNECT_AGENTS.map((agent) => (
            <li key={agent.id}>
              <Link
                to='/connect/$agentId'
                params={{ agentId: agent.id }}
                className='group bg-card hover:border-primary/40 focus-visible:ring-ring/50 flex h-full flex-col rounded-xl border p-5 transition-colors outline-none focus-visible:ring-[3px]'
              >
                <span className='flex items-center justify-between gap-3'>
                  <span className='flex min-w-0 items-center gap-3'>
                    <span className='bg-muted/60 flex size-10 shrink-0 items-center justify-center rounded-lg'>
                      {getLobeIcon(agent.icon, 22)}
                    </span>
                    <span className='truncate text-base font-semibold'>
                      {agent.name}
                    </span>
                  </span>
                  <ArrowUpRight
                    aria-hidden='true'
                    className='text-muted-foreground group-hover:text-primary size-4 shrink-0 transition-colors'
                  />
                </span>
                <span className='text-muted-foreground mt-3 flex-1 text-sm leading-relaxed'>
                  {t(agent.descriptionKey)}
                </span>
                <span className='mt-4 flex flex-wrap items-center gap-1.5'>
                  <Badge variant='outline'>
                    {PROTOCOL_LABELS[agent.protocol]}
                  </Badge>
                  {(agent.ccSwitchApp || agent.cherryImport) && (
                    <Badge variant='secondary'>
                      <Zap aria-hidden='true' />
                      {t('One-click import')}
                    </Badge>
                  )}
                </span>
              </Link>
            </li>
          ))}
        </ul>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
