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
import { Fragment, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import {
  API_KEY_PLACEHOLDER,
  MODEL_PLACEHOLDER,
  pickDefaultModel,
} from '@/features/connect/lib/agents'
import { getLobeIcon } from '@/lib/lobe-icon'

import {
  COMPATIBLE_CLIENTS,
  LANDING_CLIENTS,
  type LandingClient,
} from '../lib/landing-clients'
import { ClientSnippets } from './client-snippets'
import { LandingSection } from './section'

const STEPS = [
  {
    title: 'Create a key',
    description:
      'Sign up and create an API key in the console. One key works for every protocol.',
  },
  {
    title: 'Pick your tool',
    description:
      'Choose your tool below and copy its configuration, then swap in your own key.',
  },
  {
    title: 'Send a request',
    description: 'Your first request shows up in your usage logs right away.',
  },
] as const

const CLIENT_GROUPS: readonly {
  kind: LandingClient['kind']
  label: string
}[] = [
  { kind: 'agent', label: 'Coding agents' },
  { kind: 'sdk', label: 'SDKs' },
]

type MapleConnectProps = {
  isAuthenticated: boolean
  origin: string
  siteName: string
  /** Model ids in landing-page order, used to fill in a real example. */
  modelNames: readonly string[]
}

export function MapleConnect(props: MapleConnectProps) {
  const { t } = useTranslation()
  const [clientId, setClientId] = useState(LANDING_CLIENTS[0]?.id ?? '')

  return (
    <LandingSection
      eyebrow={t('Connect')}
      title={t("Change one address and you're in")}
      description={t(
        'Coding agents and official SDKs work as they are. No plugins, no wrappers, no new SDK to learn.'
      )}
    >
      <ol className='maple-hairline-grid md:grid-cols-3'>
        {STEPS.map((step, index) => (
          <li key={step.title} className='p-5'>
            <span className='text-primary font-mono text-xs font-semibold tabular-nums'>
              {String(index + 1).padStart(2, '0')}
            </span>
            <h3 className='mt-3 text-sm font-semibold'>{t(step.title)}</h3>
            <p className='text-muted-foreground mt-1 text-sm leading-relaxed'>
              {t(step.description)}
            </p>
          </li>
        ))}
      </ol>

      {/* The file tabs inside each panel are tabs too. The component styles a
          trigger by the orientation of any enclosing tabs, so this list stays
          horizontal and only its layout turns into a column on wide screens. */}
      <Tabs
        value={clientId}
        onValueChange={(value) => setClientId(String(value))}
        className='bg-card mt-4 grid gap-0 overflow-hidden rounded-xl border lg:min-h-[27rem] lg:grid-cols-[14rem_minmax(0,1fr)]'
      >
        <div className='no-scrollbar overflow-x-auto border-b lg:overflow-visible lg:border-r lg:border-b-0'>
          <TabsList
            aria-label={t('Tools')}
            className='w-max justify-start gap-1 bg-transparent p-2 group-data-horizontal/tabs:h-auto lg:w-full lg:flex-col lg:items-stretch'
          >
            {CLIENT_GROUPS.map((group) => (
              <Fragment key={group.kind}>
                <span
                  aria-hidden='true'
                  className='text-muted-foreground hidden px-2.5 pt-2 pb-1 text-[11px] font-medium tracking-wide uppercase lg:block'
                >
                  {t(group.label)}
                </span>
                {LANDING_CLIENTS.filter(
                  (client) => client.kind === group.kind
                ).map((client) => (
                  <TabsTrigger
                    key={client.id}
                    value={client.id}
                    className='data-active:bg-muted! h-9 flex-none justify-start gap-2.5 rounded-md px-2.5 text-[13px] data-active:shadow-none! dark:data-active:border-transparent!'
                  >
                    <span aria-hidden='true' className='flex shrink-0'>
                      {getLobeIcon(client.icon, 16)}
                    </span>
                    {client.name}
                  </TabsTrigger>
                ))}
              </Fragment>
            ))}
          </TabsList>
        </div>

        {LANDING_CLIENTS.map((client) => (
          <TabsContent key={client.id} value={client.id} className='min-w-0'>
            <ClientSnippets
              client={client}
              isAuthenticated={props.isAuthenticated}
              ctx={{
                origin: props.origin,
                apiKey: API_KEY_PLACEHOLDER,
                model:
                  pickDefaultModel(client, props.modelNames) ||
                  MODEL_PLACEHOLDER,
                siteName: props.siteName,
              }}
            />
          </TabsContent>
        ))}
      </Tabs>

      <p className='text-muted-foreground mt-5 flex flex-wrap items-center gap-x-5 gap-y-2 text-xs'>
        <span>{t('Also works with')}</span>
        {COMPATIBLE_CLIENTS.map((client) => (
          <span
            key={client.name}
            className='text-foreground/75 inline-flex items-center gap-1.5 text-[13px] font-medium'
          >
            <span aria-hidden='true' className='flex'>
              {getLobeIcon(client.icon, 14)}
            </span>
            {client.name}
          </span>
        ))}
      </p>
    </LandingSection>
  )
}
