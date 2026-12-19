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
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { MapleLeaves, MapleWordmark } from '@/components/maple'
import { Button } from '@/components/ui/button'
import { useStatus } from '@/hooks/use-status'
import { useSystemConfig } from '@/hooks/use-system-config'
import {
  formatCurrencyFromUSD,
  isEnglishUSDDisplay,
  SITE_CREDITS_PER_USD,
} from '@/lib/currency'

type MapleHeroProps = {
  isAuthenticated: boolean
  /** Site origin the API is served from, without a trailing slash. */
  origin: string
}

export function MapleHero(props: MapleHeroProps) {
  const { t } = useTranslation()
  const { status } = useStatus()
  const { systemName } = useSystemConfig()
  const docsUrl = typeof status?.docs_link === 'string' ? status.docs_link : ''
  // Shown only when the operator sells credit at par (top-up price of 1).
  const sellsAtPar = status?.price === 1

  // OpenAI-style clients append their path to `/v1`; Anthropic and Gemini
  // clients take the bare origin and add their own API path.
  const endpoints = [
    {
      label: t('OpenAI compatible'),
      url: `${props.origin}/v1`,
      copyLabel: t('Copy the OpenAI-compatible address'),
    },
    {
      label: 'Anthropic · Gemini',
      url: props.origin,
      copyLabel: t('Copy the Anthropic and Gemini address'),
    },
  ]

  return (
    <section className='relative isolate overflow-hidden px-6 pt-28 pb-20 md:pt-36 md:pb-24'>
      <div
        aria-hidden='true'
        className='pointer-events-none absolute inset-x-0 top-0 -z-10 h-[32rem] bg-[radial-gradient(ellipse_55%_60%_at_50%_0%,color-mix(in_oklch,var(--maple-amber)_9%,transparent),transparent_72%)]'
      />
      <MapleLeaves className='-z-10' count={5} />

      <div className='mx-auto flex max-w-4xl flex-col items-center text-center'>
        <p className='landing-animate-fade-up bg-background text-muted-foreground inline-flex items-center gap-2 rounded-full border px-3 py-1 text-xs font-medium'>
          <span
            aria-hidden='true'
            className='bg-primary size-1.5 rounded-full'
          />
          {t('OpenAI, Anthropic and Gemini compatible')}
        </p>

        <MapleWordmark
          label={systemName}
          className='landing-animate-fade-up mt-8 w-full max-w-[26rem]'
        />

        <h1 className='landing-animate-fade-up mt-6 text-[clamp(1.75rem,3.4vw,2.625rem)] leading-[1.15] font-semibold tracking-tight text-balance wrap-anywhere break-keep'>
          {t('One leaf, every frontier model')}
        </h1>
        <p className='landing-animate-fade-up text-muted-foreground mt-4 max-w-2xl text-base leading-relaxed text-pretty'>
          {t(
            'One {{name}} key speaks the OpenAI, Anthropic and Gemini APIs. Claude Code, Codex and the SDK you already use connect by changing one address. You pay for what you use, and every request is on record in your console.',
            { name: systemName }
          )}
        </p>

        <div className='landing-animate-fade-up mt-8 flex flex-wrap items-center justify-center gap-3'>
          {props.isAuthenticated ? (
            <Button
              size='lg'
              className='group h-11 px-5 text-sm'
              render={<Link to='/dashboard' />}
            >
              {t('Open console')}
              <ArrowRight className='transition-transform group-hover:translate-x-0.5' />
            </Button>
          ) : (
            <Button
              size='lg'
              className='group h-11 px-5 text-sm'
              render={<Link to='/sign-up' />}
            >
              {t('Sign up and get a key')}
              <ArrowRight className='transition-transform group-hover:translate-x-0.5' />
            </Button>
          )}
          <Button
            size='lg'
            variant='outline'
            className='h-11 px-5 text-sm'
            render={<Link to='/pricing' />}
          >
            {t('Models & pricing')}
          </Button>
          {docsUrl && (
            <Button
              size='lg'
              variant='ghost'
              className='h-11 px-4 text-sm'
              render={
                <a href={docsUrl} target='_blank' rel='noopener noreferrer' />
              }
            >
              {t('Docs')}
            </Button>
          )}
        </div>

        <dl className='landing-animate-fade-up bg-card mt-10 w-full max-w-xl divide-y rounded-xl border text-left'>
          {endpoints.map((endpoint) => (
            <div
              key={endpoint.url}
              className='flex flex-col py-1.5 pr-1.5 pl-4 sm:flex-row sm:items-center sm:gap-4'
            >
              <dt className='text-muted-foreground shrink-0 pt-1 text-xs font-medium sm:w-32 sm:pt-0'>
                {endpoint.label}
              </dt>
              <dd className='flex min-w-0 flex-1 items-center gap-2'>
                <code className='min-w-0 flex-1 truncate font-mono text-sm'>
                  {endpoint.url}
                </code>
                <CopyButton
                  value={endpoint.url}
                  tooltip={endpoint.copyLabel}
                  aria-label={endpoint.copyLabel}
                />
              </dd>
            </div>
          ))}
        </dl>
        {sellsAtPar && (
          <p className='landing-animate-fade-up text-muted-foreground mt-4 text-xs'>
            {isEnglishUSDDisplay()
              ? `¥${SITE_CREDITS_PER_USD} = ${formatCurrencyFromUSD(SITE_CREDITS_PER_USD)}`
              : t('Top up at par: ¥1 buys $1 of credit.')}
          </p>
        )}
      </div>
    </section>
  )
}
