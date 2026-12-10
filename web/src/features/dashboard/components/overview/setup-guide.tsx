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
import {
  ArrowRight,
  Check,
  ChevronDown,
  ChevronUp,
  Circle,
  CreditCard,
  KeyRound,
  TerminalSquare,
} from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import { resolveApiOrigin } from '@/features/connect/lib/site-origin'
import { bashSingleString } from '@/features/connect/lib/snippet-values'
import { useStatus } from '@/hooks/use-status'
import type { AuthUser } from '@/stores/auth-store'

export function DashboardSetupGuide({
  user,
  hasEnabledKey,
}: {
  user: AuthUser
  hasEnabledKey: boolean
}) {
  const { t } = useTranslation()
  const { status } = useStatus()
  const storageKey = `dashboard_setup_guide_expanded:${user.subsite_id ?? 0}:${user.id}`
  const [expanded, setExpanded] = useState(() => {
    try {
      return localStorage.getItem(storageKey) !== 'collapsed'
    } catch {
      return true
    }
  })
  const steps = [
    {
      title: t('Create API Key'),
      description: t('Create a key for your app or service'),
      to: '/keys',
      icon: KeyRound,
      completed: hasEnabledKey,
    },
    {
      title: t('Add credits'),
      description: t('Keep enough balance before production traffic'),
      to: '/wallet',
      icon: CreditCard,
      completed: (user.quota ?? 0) > 0,
    },
    {
      title: t('Send a request'),
      description: t('Set up Claude Code, Codex and other tools'),
      to: '/connect',
      icon: TerminalSquare,
      completed: (user.request_count ?? 0) > 0,
    },
  ] as const
  const completed = steps.filter((step) => step.completed).length
  const origin = resolveApiOrigin(status, window.location.origin)
  const example = [
    `curl ${bashSingleString(`${origin}/v1/chat/completions`)} \\`,
    '  -H "Authorization: Bearer sk-..." \\',
    '  -H "Content-Type: application/json" \\',
    `  -d '${JSON.stringify({ model: 'MODEL_NAME', messages: [{ role: 'user', content: 'Hello' }], stream: true })}'`,
  ].join('\n')

  return (
    <Card role='region' aria-label={t('Setup guide')}>
      <Collapsible
        open={expanded}
        onOpenChange={(open) => {
          setExpanded(open)
          try {
            localStorage.setItem(storageKey, open ? 'expanded' : 'collapsed')
          } catch {
            // The guide remains usable when browser storage is disabled.
          }
        }}
      >
        <CardHeader className='flex flex-wrap items-center justify-between gap-3'>
          <div className='min-w-0 space-y-1'>
            <CardTitle>{t('Get started')}</CardTitle>
            <CardDescription>
              {expanded
                ? t('Build on your API gateway in minutes')
                : t('Setup guide is collapsed. Expand it anytime.')}
            </CardDescription>
          </div>
          <div className='flex flex-wrap items-center gap-2'>
            <Badge variant='outline' className='tabular-nums'>
              {completed === steps.length
                ? t('Setup guide complete')
                : t('Setup progress: {{completed}}/{{total}}', {
                    completed,
                    total: steps.length,
                  })}
            </Badge>
            <CollapsibleTrigger render={<Button variant='ghost' size='sm' />}>
              {expanded ? (
                <ChevronUp aria-hidden='true' />
              ) : (
                <ChevronDown aria-hidden='true' />
              )}
              {expanded ? t('Hide setup guide') : t('Show setup guide')}
            </CollapsibleTrigger>
          </div>
        </CardHeader>
        <CollapsibleContent>
          <CardContent className='grid gap-4 pt-4 lg:grid-cols-2'>
            <ol className='grid gap-2'>
              {steps.map((step) => (
                <li key={step.to}>
                  <Button
                    role='link'
                    variant='outline'
                    className='maple-press h-full min-h-16 w-full justify-start gap-3 px-3 py-3 text-left whitespace-normal'
                    render={<Link to={step.to} />}
                  >
                    <span className='text-muted-foreground shrink-0'>
                      {step.completed ? (
                        <Check
                          className='text-success size-4'
                          aria-hidden='true'
                        />
                      ) : (
                        <Circle className='size-4' aria-hidden='true' />
                      )}
                      <span className='sr-only'>
                        {step.completed ? t('Completed') : t('Pending')}
                      </span>
                    </span>
                    <span className='bg-muted/40 text-muted-foreground flex size-8 shrink-0 items-center justify-center rounded-md border'>
                      <step.icon className='size-4' aria-hidden='true' />
                    </span>
                    <span className='flex min-w-0 flex-1 flex-col gap-1'>
                      <span className='text-sm font-medium'>{step.title}</span>
                      <span className='text-muted-foreground text-xs leading-relaxed font-normal'>
                        {step.description}
                      </span>
                    </span>
                    <ArrowRight
                      className='text-muted-foreground size-4'
                      aria-hidden='true'
                    />
                  </Button>
                </li>
              ))}
            </ol>
            <div className='bg-muted/30 min-w-0 rounded-lg border p-4'>
              <div className='mb-3 flex items-center justify-between gap-3'>
                <span className='flex items-center gap-2 text-sm font-medium'>
                  <TerminalSquare className='size-4' aria-hidden='true' />
                  {t('First API request')}
                </span>
                <CopyButton value={example} aria-label={t('Copy code')} />
              </div>
              <pre className='text-muted-foreground overflow-x-auto font-mono text-xs leading-relaxed'>
                <code>{example}</code>
              </pre>
            </div>
          </CardContent>
        </CollapsibleContent>
      </Collapsible>
    </Card>
  )
}
