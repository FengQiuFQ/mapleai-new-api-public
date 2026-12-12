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
import {
  ArrowLeft,
  ExternalLink,
  Eye,
  EyeOff,
  KeyRound,
  Zap,
} from 'lucide-react'
import {
  Children,
  isValidElement,
  useEffect,
  useRef,
  useState,
  type ReactNode,
} from 'react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { EmptyState } from '@/components/empty-state'
import { SectionPageLayout } from '@/components/layout/components/section-page-layout'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Combobox } from '@/components/ui/combobox'
import { Label } from '@/components/ui/label'
import { Skeleton } from '@/components/ui/skeleton'
import { resolveChatUrl } from '@/features/chat/lib/chat-links'
import {
  ApiKeysProvider,
  useApiKeys,
} from '@/features/keys/components/api-keys-provider'
import { API_KEY_STATUS } from '@/features/keys/constants'
import { useKeyActorScope } from '@/features/keys/hooks/use-key-actor-scope'
import { getApiKeyDisplayStatus } from '@/features/keys/lib/api-key-status'
import {
  discoverKeyModels,
  getGuideApiKeys,
  isGuideTextModel,
  previewKeyModels,
} from '@/features/keys/lib/key-models'
import { useStatus } from '@/hooks/use-status'
import { useSystemConfig } from '@/hooks/use-system-config'
import { getLobeIcon } from '@/lib/lobe-icon'
import { useAuthStore } from '@/stores/auth-store'

import {
  API_KEY_PLACEHOLDER,
  buildCcSwitchImportUrl,
  MODEL_PLACEHOLDER,
  pickDefaultModel,
  PROTOCOL_LABELS,
  type ConnectAgent,
  type ConnectContext,
} from '../lib/agents'
import { resolveApiOrigin } from '../lib/site-origin'
import { SnippetTabs } from './snippet-tabs'

const CHERRY_STUDIO_IMPORT_TEMPLATE =
  'cherrystudio://providers/api-keys?v=1&data={cherryConfig}'

/** Keeps the prefix and last four characters; hides the rest. */
function maskApiKey(key: string): string {
  if (key.length <= 11) return key
  return `${key.slice(0, 7)}${'•'.repeat(12)}${key.slice(-4)}`
}

function GuideStep(props: {
  index: number
  title: string
  description?: string
  children: ReactNode
}) {
  return (
    <section className='bg-card rounded-xl border p-4 sm:p-6'>
      <header className='mb-4 flex items-start gap-3'>
        <span className='text-primary border-primary/25 bg-primary/5 flex size-7 shrink-0 items-center justify-center rounded-full border font-mono text-xs font-semibold'>
          {props.index}
        </span>
        <div className='min-w-0'>
          <h2 className='text-base leading-7 font-semibold'>{props.title}</h2>
          {props.description && (
            <p className='text-muted-foreground text-sm'>{props.description}</p>
          )}
        </div>
      </header>
      {props.children}
    </section>
  )
}

/** Step-by-step setup for one agent, filled in with the visitor's own key. */
type ConnectAgentGuideProps = {
  agent: ConnectAgent
  publicView?: boolean
  mobile?: boolean
  keysOnly?: boolean
}

export function ConnectAgentGuide(props: ConnectAgentGuideProps) {
  return (
    <ApiKeysProvider>
      <ConnectAgentGuideContent {...props} />
    </ApiKeysProvider>
  )
}

function ConnectAgentGuideContent(props: ConnectAgentGuideProps) {
  const { t } = useTranslation()
  const { status } = useStatus()
  const { systemName } = useSystemConfig()
  const [selectedKeyId, setSelectedKeyId] = useState<number | null>(null)
  const [selectedModel, setSelectedModel] = useState<string | null>(null)
  const [revealed, setRevealed] = useState(false)
  const userId = useAuthStore((state) => state.auth.user?.id)
  const apiKeys = useApiKeys()
  const actorScope = useKeyActorScope()

  const keysQuery = useQuery({
    queryKey: ['connect', 'keys', actorScope, apiKeys.refreshTrigger],
    queryFn: ({ signal }) => getGuideApiKeys(signal),
    enabled: userId != null,
  })

  const keys = (keysQuery.data ?? []).filter(
    (key) => getApiKeyDisplayStatus(key, Date.now()) === API_KEY_STATUS.ENABLED
  )
  const keyId = keys.some((key) => key.id === selectedKeyId)
    ? selectedKeyId
    : (keys[0]?.id ?? null)

  const secret = keyId == null ? '' : (apiKeys.resolvedKeys[keyId] ?? '')
  const modelInput = useRef({ secret, generation: 0 })
  if (modelInput.current.secret !== secret) {
    modelInput.current = {
      secret,
      generation: modelInput.current.generation + 1,
    }
  }
  useEffect(() => {
    setRevealed(false)
  }, [keyId, secret])

  const origin = resolveApiOrigin(status, window.location.origin)
  const modelsQuery = useQuery({
    queryKey: [
      'connect',
      'models',
      actorScope,
      keyId,
      props.agent.protocol,
      origin,
      modelInput.current.generation,
    ],
    queryFn: async ({ signal }) => {
      if (keyId == null) return []
      return secret
        ? discoverKeyModels(origin, secret, signal)
        : previewKeyModels(keyId, signal)
    },
    enabled: keyId != null,
    staleTime: 0,
    gcTime: 0,
    retry: false,
  })
  const models = (modelsQuery.data ?? []).filter(isGuideTextModel)
  let modelPlaceholder = t('Select a model')
  if (modelsQuery.isLoading) modelPlaceholder = t('Loading...')
  else if (modelsQuery.isError) modelPlaceholder = t('Failed to load models')
  else if (models.length === 0) modelPlaceholder = t('No models available')
  const model =
    (selectedModel && models.includes(selectedModel) ? selectedModel : null) ||
    pickDefaultModel(props.agent, models) ||
    MODEL_PLACEHOLDER
  const copyContext: ConnectContext = {
    origin,
    apiKey: secret || API_KEY_PLACEHOLDER,
    model,
    siteName: systemName,
  }
  const displayContext: ConnectContext = {
    ...copyContext,
    apiKey: secret && !revealed ? maskApiKey(secret) : copyContext.apiKey,
  }

  const agent = props.agent
  const hasOneClick =
    !props.mobile && Boolean(agent.ccSwitchApp || agent.cherryImport)
  let stepIndex = 0
  const nextStep = () => {
    stepIndex += 1
    return stepIndex
  }

  let keyField: ReactNode
  if (userId == null) {
    keyField = (
      <Button render={<Link to='/sign-in' search={{ redirect: '/connect' }} />}>
        {t('Sign in')}
      </Button>
    )
  } else if (keysQuery.isLoading) {
    keyField = <Skeleton className='h-8 w-full' />
  } else if (keys.length === 0) {
    keyField = (
      <EmptyState
        icon={KeyRound}
        title={t('No active API key')}
        description={t('Create a key first, then come back to this page.')}
        className='min-h-0 py-6'
        bordered
        action={
          <Button render={<Link to='/keys' />}>{t('Create a key')}</Button>
        }
      />
    )
  } else {
    keyField = (
      <div className='grid gap-4 sm:grid-cols-2'>
        <div className='min-w-0 space-y-1.5'>
          <Label htmlFor='connect-key'>{t('API key')}</Label>
          <div className='flex items-center gap-1.5'>
            <Combobox
              id='connect-key'
              className='min-w-0 flex-1'
              options={keys.map((key) => ({
                value: String(key.id),
                label: key.name || `#${key.id}`,
              }))}
              value={keyId == null ? null : String(keyId)}
              onValueChange={(value) => {
                if (value) {
                  setSelectedKeyId(Number(value))
                  setSelectedModel(null)
                  setRevealed(false)
                }
              }}
              placeholder={t('Select a key')}
            />
            <Button
              type='button'
              variant='outline'
              size='icon'
              aria-pressed={revealed}
              disabled={!secret}
              aria-label={
                revealed ? t('Hide key in snippets') : t('Show key in snippets')
              }
              onClick={() => setRevealed((value) => !value)}
            >
              {revealed ? <EyeOff /> : <Eye />}
            </Button>
          </div>
          {!secret && (
            <Button
              type='button'
              variant='outline'
              size='sm'
              disabled={keyId == null || Boolean(apiKeys.loadingKeys[keyId])}
              onClick={() => {
                if (keyId != null) void apiKeys.resolveRealKey(keyId)
              }}
            >
              {t('Unlock selected key')}
            </Button>
          )}
        </div>
        <div className='min-w-0 space-y-1.5'>
          <Label htmlFor='connect-model'>{t('Model')}</Label>
          <Combobox
            id='connect-model'
            options={models.map((name) => ({ value: name, label: name }))}
            value={model === MODEL_PLACEHOLDER ? null : model}
            onValueChange={(value) => setSelectedModel(value)}
            disabled={models.length === 0}
            placeholder={modelPlaceholder}
          />
          {modelsQuery.isError && (
            <Button
              variant='ghost'
              size='sm'
              onClick={() => void modelsQuery.refetch()}
            >
              {t('Retry')}
            </Button>
          )}
        </div>
      </div>
    )
  }

  if (props.keysOnly) {
    return (
      <section className='space-y-3 rounded-xl border p-4'>
        {keyField}
        {secret && (
          <div className='flex min-w-0 items-center gap-2'>
            <code className='text-muted-foreground min-w-0 flex-1 truncate font-mono text-xs'>
              {maskApiKey(secret)}
            </code>
            <CopyButton
              value={secret}
              tooltip={t('Copy API key')}
              aria-label={t('Copy API key')}
            />
          </div>
        )}
      </section>
    )
  }

  return (
    <GuideLayout embedded={!!props.publicView}>
      <SectionPageLayout.Breadcrumb>
        <Button
          variant='ghost'
          size='sm'
          className='text-muted-foreground -ml-2'
          render={<Link to='/connect' />}
        >
          <ArrowLeft />
          {t('All tools')}
        </Button>
      </SectionPageLayout.Breadcrumb>
      <SectionPageLayout.Title>
        <span className='flex items-center gap-3'>
          {getLobeIcon(agent.icon, 26)}
          {agent.name}
          <Badge variant='outline' className='font-normal'>
            {PROTOCOL_LABELS[agent.protocol]}
          </Badge>
        </span>
      </SectionPageLayout.Title>
      <SectionPageLayout.Actions>
        <Button
          variant='outline'
          render={
            <a href={agent.docsUrl} target='_blank' rel='noopener noreferrer' />
          }
        >
          {t('Official docs')}
          <ExternalLink />
        </Button>
      </SectionPageLayout.Actions>
      <SectionPageLayout.Content>
        <div className='mx-auto max-w-4xl space-y-4'>
          <p className='text-muted-foreground text-sm'>
            {t(agent.descriptionKey)}
          </p>

          <GuideStep
            index={nextStep()}
            title={t('Choose a key and a model')}
            description={t(
              'The snippets below are filled in with your choice. Your key stays masked on screen; copying always uses the real key.'
            )}
          >
            {keyField}
            {secret && (
              <div className='mt-3 flex items-center gap-2'>
                <code className='text-muted-foreground min-w-0 truncate font-mono text-xs'>
                  {maskApiKey(secret)}
                </code>
                <CopyButton
                  value={secret}
                  tooltip={t('Copy API key')}
                  aria-label={t('Copy API key')}
                />
              </div>
            )}
            <div className='bg-muted/40 mt-4 flex items-center gap-3 rounded-lg border py-1 pr-1 pl-3'>
              <span className='text-muted-foreground shrink-0 text-[11px] font-semibold tracking-[0.12em] uppercase'>
                {t('Base URL')}
              </span>
              <code className='min-w-0 flex-1 truncate font-mono text-sm'>
                {origin}
              </code>
              <CopyButton
                value={origin}
                tooltip={t('Copy base URL')}
                aria-label={t('Copy base URL')}
              />
            </div>
          </GuideStep>

          {hasOneClick && (
            <GuideStep
              index={nextStep()}
              title={t('Import in one click')}
              description={t(
                'Opens the desktop app and adds this site as a provider with the key and model above.'
              )}
            >
              <div className='flex flex-wrap items-center gap-2'>
                {agent.ccSwitchApp && (
                  <Button
                    disabled={!secret || model === MODEL_PLACEHOLDER}
                    render={
                      <a
                        href={
                          secret && model !== MODEL_PLACEHOLDER
                            ? buildCcSwitchImportUrl(
                                agent.ccSwitchApp,
                                copyContext
                              )
                            : undefined
                        }
                      />
                    }
                  >
                    <Zap />
                    {t('Import to CC Switch')}
                  </Button>
                )}
                {agent.cherryImport && (
                  <Button
                    disabled={!secret || model === MODEL_PLACEHOLDER}
                    render={
                      <a
                        href={
                          secret
                            ? resolveChatUrl({
                                template: CHERRY_STUDIO_IMPORT_TEMPLATE,
                                apiKey: secret,
                                serverAddress: origin,
                              })
                            : undefined
                        }
                      />
                    }
                  >
                    <Zap />
                    {t('Import to Cherry Studio')}
                  </Button>
                )}
                {agent.ccSwitchApp && (
                  <Button
                    variant='ghost'
                    render={
                      <a
                        href='https://github.com/farion1231/cc-switch'
                        target='_blank'
                        rel='noopener noreferrer'
                      />
                    }
                  >
                    {t('Get CC Switch')}
                    <ExternalLink />
                  </Button>
                )}
              </div>
            </GuideStep>
          )}

          {agent.install.length > 0 && (
            <GuideStep index={nextStep()} title={t('Install')}>
              <SnippetTabs
                snippets={agent.install}
                aria-label={t('Install method')}
              />
            </GuideStep>
          )}

          <GuideStep
            index={nextStep()}
            title={hasOneClick ? t('Or configure manually') : t('Configure')}
          >
            <SnippetTabs
              snippets={agent.configure(displayContext)}
              copySnippets={agent.configure(copyContext)}
              copyDisabled={
                !secret ||
                !modelsQuery.isSuccess ||
                modelsQuery.isFetching ||
                model === MODEL_PLACEHOLDER
              }
              aria-label={t('Configuration file')}
            />
            {agent.noteKeys.length > 0 && (
              <ul className='text-muted-foreground mt-3 list-disc space-y-1 pl-5 text-sm'>
                {agent.noteKeys.map((noteKey) => (
                  <li key={noteKey}>{t(noteKey)}</li>
                ))}
              </ul>
            )}
          </GuideStep>

          {agent.launchCommand && (
            <GuideStep index={nextStep()} title={t('Launch')}>
              <SnippetTabs
                snippets={[
                  {
                    id: 'launch',
                    label: 'Terminal',
                    translateLabel: true,
                    language: 'bash',
                    code: agent.launchCommand,
                  },
                ]}
                aria-label={t('Launch')}
              />
            </GuideStep>
          )}
        </div>
      </SectionPageLayout.Content>
    </GuideLayout>
  )
}

function GuideLayout(props: { embedded: boolean; children: ReactNode }) {
  if (!props.embedded) {
    return <SectionPageLayout>{props.children}</SectionPageLayout>
  }
  const content = Children.toArray(props.children).find(
    (child) => isValidElement(child) && child.type === SectionPageLayout.Content
  )
  return isValidElement<{ children: ReactNode }>(content) ? (
    <div className='min-w-0'>{content.props.children}</div>
  ) : null
}
