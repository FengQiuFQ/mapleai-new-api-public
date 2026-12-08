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
import { KeyRound, ReceiptText, Route, Wallet } from 'lucide-react'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { ConsolePreview } from './console-preview'
import { LandingSection } from './section'

const FEATURES: readonly {
  icon: ReactNode
  title: string
  description: string
}[] = [
  {
    icon: <Wallet />,
    title: 'Pay as you go',
    description:
      'Top up any amount and spend it on any model. Cached tokens are billed at the cached rate.',
  },
  {
    icon: <ReceiptText />,
    title: 'Every request on record',
    description:
      'Each request is logged with its model, tokens, latency and cost, so every charge can be traced.',
  },
  {
    icon: <KeyRound />,
    title: 'Limits on every key',
    description:
      'Give each key its own spending limit, model allow-list and expiry date.',
  },
  {
    icon: <Route />,
    title: 'Built to stay up',
    description:
      'Requests are routed across redundant channels, and a failing route is taken out of rotation automatically.',
  },
]

type MapleConsoleProps = {
  /** Model ids, most requested first, for the preview's usage rows. */
  modelNames: readonly string[]
}

export function MapleConsole(props: MapleConsoleProps) {
  const { t } = useTranslation()

  return (
    <LandingSection
      eyebrow={t('Console')}
      title={t('You always know where the money went')}
      description={t(
        'Balance, spending and every request sit in one console, the same one you see after signing up.'
      )}
    >
      <div className='grid items-start gap-10 lg:grid-cols-[minmax(0,5fr)_minmax(0,7fr)] lg:gap-16'>
        <ul className='divide-y'>
          {FEATURES.map((feature) => (
            <li
              key={feature.title}
              className='flex gap-4 py-5 first:pt-0 last:pb-0'
            >
              <span
                aria-hidden='true'
                className='bg-muted/40 text-muted-foreground flex size-8 shrink-0 items-center justify-center rounded-md border [&_svg]:size-4'
              >
                {feature.icon}
              </span>
              <div className='min-w-0'>
                <h3 className='text-sm font-semibold'>{t(feature.title)}</h3>
                <p className='text-muted-foreground mt-1 text-sm leading-relaxed'>
                  {t(feature.description)}
                </p>
              </div>
            </li>
          ))}
        </ul>
        <ConsolePreview modelNames={props.modelNames} />
      </div>
    </LandingSection>
  )
}
