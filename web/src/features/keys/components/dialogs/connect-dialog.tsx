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
import { ArrowUpRight } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { SnippetTabs } from '@/features/connect/components/snippet-tabs'
import {
  CONNECT_AGENTS,
  MODEL_PLACEHOLDER,
  pickDefaultModel,
  type ConnectContext,
} from '@/features/connect/lib/agents'
import { resolveSiteOrigin } from '@/features/connect/lib/site-origin'
import { useStatus } from '@/hooks/use-status'
import { useSystemConfig } from '@/hooks/use-system-config'
import { getUserModels } from '@/lib/api'
import { getLobeIcon } from '@/lib/lobe-icon'
import { requireServerSuccess } from '@/lib/server-error-message'

type ConnectDialogProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  keyName: string
  /** The key as the list shows it; this is what stays on screen. */
  maskedKey: string
  /** The real key from the reveal request; it only ever reaches the clipboard. */
  fullKey: string
}

/**
 * "Use key": ready-to-paste client configuration for one key, one tab per
 * client, built from the same agent definitions as the Connect hub.
 */
export function ConnectDialog(props: ConnectDialogProps) {
  const { t } = useTranslation()
  const { status } = useStatus()
  const { systemName } = useSystemConfig()
  const [agentId, setAgentId] = useState(CONNECT_AGENTS[0].id)
  const agent =
    CONNECT_AGENTS.find((candidate) => candidate.id === agentId) ??
    CONNECT_AGENTS[0]

  const modelsQuery = useQuery({
    queryKey: ['connect', 'models'],
    queryFn: async () => requireServerSuccess(await getUserModels()),
    enabled: props.open,
    staleTime: 5 * 60 * 1000,
  })

  const displayContext: ConnectContext = {
    origin: resolveSiteOrigin(status?.server_address, window.location.origin),
    apiKey: props.maskedKey,
    model:
      pickDefaultModel(agent, modelsQuery.data?.data ?? []) ||
      MODEL_PLACEHOLDER,
    siteName: systemName,
  }
  const copyContext: ConnectContext = {
    ...displayContext,
    apiKey: props.fullKey,
  }

  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={
        <span className='flex min-w-0 items-center gap-2'>
          <span className='shrink-0'>{t('Use key')}</span>
          <Badge variant='outline' className='min-w-0 shrink font-normal'>
            <span className='truncate'>{props.keyName}</span>
          </Badge>
        </span>
      }
      description={t(
        'Your key stays masked on screen; copying always uses the real key.'
      )}
      footer={
        <Button
          variant='outline'
          render={
            <Link to='/connect/$agentId' params={{ agentId: agent.id }} />
          }
        >
          {t('Setup guide')}
          <ArrowUpRight aria-hidden='true' />
        </Button>
      }
    >
      <div className='min-w-0 space-y-3'>
        <Tabs
          value={agent.id}
          onValueChange={(value) => setAgentId(String(value))}
        >
          <TabsList
            variant='line'
            aria-label={t('Client')}
            className='max-w-full justify-start overflow-x-auto'
          >
            {CONNECT_AGENTS.map((candidate) => (
              <TabsTrigger
                key={candidate.id}
                value={candidate.id}
                className='flex-none px-2'
              >
                {getLobeIcon(candidate.icon, 16)}
                {candidate.name}
              </TabsTrigger>
            ))}
          </TabsList>
        </Tabs>
        <SnippetTabs
          key={agent.id}
          snippets={agent.configure(displayContext)}
          copySnippets={agent.configure(copyContext)}
          aria-label={t('Configuration')}
        />
      </div>
    </Dialog>
  )
}
