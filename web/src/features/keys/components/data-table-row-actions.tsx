import { useNavigate } from '@tanstack/react-router'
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
import type { Row } from '@tanstack/react-table'
import {
  ExternalLink,
  Import,
  Link,
  Loader2,
  MoreHorizontal,
  Pencil,
  Power,
  PowerOff,
  Terminal,
  Trash2,
} from 'lucide-react'
import { useEffect, useRef, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { DataTableRowActionMenu } from '@/components/data-table'
import { Button } from '@/components/ui/button'
import {
  DropdownMenuItem,
  DropdownMenuShortcut,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
} from '@/components/ui/dropdown-menu'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { useChatPresets } from '@/features/chat/hooks/use-chat-presets'
import {
  chatLinkRequiresApiKey,
  resolveChatUrl,
  type ChatPreset,
} from '@/features/chat/lib/chat-links'
import { sendToFluent } from '@/features/chat/lib/send-to-fluent'
import {
  buildCcSwitchImportUrl,
  CONNECT_AGENTS,
  pickDefaultModel,
  type CcSwitchApp,
} from '@/features/connect/lib/agents'
import { useStatus } from '@/hooks/use-status'
import { encodeChannelConnectionInfo } from '@/lib/channel-connection-info'
import { copyToClipboard } from '@/lib/copy-to-clipboard'
import { handleServerError } from '@/lib/handle-server-error'
import { useAuthStore } from '@/stores/auth-store'

import { updateApiKeyStatus } from '../api'
import { API_KEY_STATUS, ERROR_MESSAGES, SUCCESS_MESSAGES } from '../constants'
import { keyActorScope } from '../hooks/use-key-actor-scope'
import { previewKeyModels, isGuideTextModel } from '../lib/key-models'
import { apiKeySchema, type ApiKey } from '../types'
import { useApiKeys } from './api-keys-provider'

/** One monochrome icon action; the tooltip and the accessible name agree. */
function RowActionButton(props: {
  label: string
  onClick: () => void
  disabled?: boolean
  children: ReactNode
}) {
  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <Button
            variant='ghost'
            size='icon-sm'
            onClick={props.onClick}
            disabled={props.disabled}
            aria-label={props.label}
          />
        }
      >
        {props.children}
      </TooltipTrigger>
      <TooltipContent>{props.label}</TooltipContent>
    </Tooltip>
  )
}

export function DataTableRowActions(props: { row: Row<ApiKey> }) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const apiKey = apiKeySchema.parse(props.row.original)
  const apiKeys = useApiKeys()
  const { chatPresets, serverAddress } = useChatPresets()
  const { status } = useStatus()
  const alive = useRef(true)
  useEffect(() => {
    alive.current = true
    return () => {
      alive.current = false
    }
  }, [apiKey.id])
  const [importing, setImporting] = useState(false)
  const [isTogglingStatus, setIsTogglingStatus] = useState(false)
  const isEnabled = apiKey.status === API_KEY_STATUS.ENABLED
  const isRealKeyLoading = importing || Boolean(apiKeys.loadingKeys[apiKey.id])

  const handleOpenChatPreset = async (preset: ChatPreset) => {
    const realKey = await apiKeys.resolveRealKey(apiKey.id)
    if (!realKey) return

    if (preset.type === 'fluent') {
      const success = sendToFluent(realKey, serverAddress)
      if (success) {
        toast.success(t('Sent the API key to FluentRead.'))
      } else {
        toast.info(
          t(
            'FluentRead extension not detected. Please ensure it is installed and active.'
          )
        )
      }
      return
    }

    const webSecret =
      preset.type === 'web' && chatLinkRequiresApiKey(preset.url)
    let template = preset.url
    if (webSecret) {
      if (!(await copyToClipboard(realKey))) return
      toast.success(t('Key copied. Paste it in the opened client.'))
      template = template.replaceAll(
        /\{(?:key|cherryConfig|aionuiConfig|deepchatConfig|aqbotConfig)\}/g,
        ''
      )
    }
    const resolvedUrl = resolveChatUrl({
      template,
      apiKey: webSecret ? undefined : realKey,
      serverAddress,
    })

    if (!resolvedUrl) {
      toast.error(t('Invalid chat link. Please contact your administrator.'))
      return
    }

    if (typeof window === 'undefined') return

    try {
      window.open(resolvedUrl, '_blank', 'noopener,noreferrer')
    } catch {
      toast.error(t('Open the client manually and paste the copied key.'))
    }
  }

  const handleToggleStatus = async () => {
    const newStatus = isEnabled
      ? API_KEY_STATUS.DISABLED
      : API_KEY_STATUS.ENABLED

    setIsTogglingStatus(true)
    try {
      const result = await updateApiKeyStatus(apiKey.id, newStatus)
      if (result.success) {
        const message = isEnabled
          ? t(SUCCESS_MESSAGES.API_KEY_DISABLED)
          : t(SUCCESS_MESSAGES.API_KEY_ENABLED)
        toast.success(message)
        apiKeys.triggerRefresh()
      } else {
        handleServerError(result, t(ERROR_MESSAGES.STATUS_UPDATE_FAILED))
      }
    } catch (error) {
      handleServerError(error, t(ERROR_MESSAGES.UNEXPECTED))
    } finally {
      setIsTogglingStatus(false)
    }
  }

  const handleOpenWithKey = async (dialog: 'connect' | 'cc-switch') => {
    if (dialog === 'cc-switch') {
      if (importing) return
      const actor = keyActorScope(useAuthStore.getState().auth)
      setImporting(true)
      try {
        const [realKey, models] = await Promise.all([
          apiKeys.resolveRealKey(apiKey.id),
          previewKeyModels(apiKey.id),
        ])
        if (
          !realKey ||
          !alive.current ||
          actor !== keyActorScope(useAuthStore.getState().auth)
        ) {
          return
        }
        const platform = apiKey.group_display?.platform
        let app: CcSwitchApp = 'gemini'
        if (platform === 'openai') app = 'codex'
        else if (
          platform === 'anthropic' ||
          models.some((model) => /claude/i.test(model))
        ) {
          app = 'claude'
        } else if (models.some((model) => /(?:gpt|codex)/i.test(model))) {
          app = 'codex'
        }
        const agent = CONNECT_AGENTS.find((item) => item.ccSwitchApp === app)
        const model = agent
          ? pickDefaultModel(agent, models.filter(isGuideTextModel))
          : ''
        if (!model) {
          toast.error(t('No models found'))
          return
        }
        window.location.assign(
          buildCcSwitchImportUrl(app, {
            origin: serverAddress.replace(/\/v1\/?$/, ''),
            apiKey: realKey,
            model,
            siteName: status?.system_name || 'MapleAI',
          })
        )
      } catch (error) {
        if (
          alive.current &&
          actor === keyActorScope(useAuthStore.getState().auth)
        ) {
          handleServerError(error)
        }
      } finally {
        if (alive.current) setImporting(false)
      }
      return
    }
    const realKey = await apiKeys.resolveRealKey(apiKey.id)
    if (!realKey) return
    apiKeys.setResolvedKey(realKey)
    apiKeys.setCurrentRow(apiKey)
    apiKeys.setOpen(dialog)
  }

  const handleCopyConnectionInfo = async () => {
    const realKey = await apiKeys.resolveRealKey(apiKey.id)
    if (!realKey) return
    const connStr = encodeChannelConnectionInfo(realKey, serverAddress)
    const ok = await copyToClipboard(connStr)
    if (ok) toast.success(t('Copied'))
  }

  let statusIcon = <Power aria-hidden='true' />
  if (isTogglingStatus) {
    statusIcon = <Loader2 className='animate-spin' aria-hidden='true' />
  } else if (isEnabled) {
    statusIcon = <PowerOff aria-hidden='true' />
  }

  if (apiKey.team_id) {
    return (
      <Button
        variant='outline'
        size='sm'
        onClick={() => void navigate({ to: '/teams' })}
      >
        {t('Manage in Teams')}
      </Button>
    )
  }

  return (
    <div className='-ml-1.5 flex items-center gap-0.5'>
      <RowActionButton
        label={t('Use key')}
        onClick={() => handleOpenWithKey('connect')}
        disabled={isRealKeyLoading}
      >
        <Terminal aria-hidden='true' />
      </RowActionButton>

      <RowActionButton
        label={t('Import to CC Switch')}
        onClick={() => handleOpenWithKey('cc-switch')}
        disabled={isRealKeyLoading}
      >
        <Import aria-hidden='true' />
      </RowActionButton>

      <RowActionButton
        label={isEnabled ? t('Disable') : t('Enable')}
        onClick={handleToggleStatus}
        disabled={isTogglingStatus}
      >
        {statusIcon}
      </RowActionButton>

      <RowActionButton
        label={t('Edit')}
        onClick={() => {
          apiKeys.setCurrentRow(apiKey)
          apiKeys.setOpen('update')
        }}
      >
        <Pencil aria-hidden='true' />
      </RowActionButton>

      <RowActionButton
        label={t('Delete')}
        onClick={() => {
          apiKeys.setCurrentRow(apiKey)
          apiKeys.setOpen('delete')
        }}
      >
        <Trash2 aria-hidden='true' />
      </RowActionButton>

      <DataTableRowActionMenu
        ariaLabel={t('More actions')}
        contentClassName='w-[200px]'
        modal={false}
        trigger={
          <Button
            variant='ghost'
            size='icon-sm'
            className='data-popup-open:bg-muted'
          >
            <MoreHorizontal aria-hidden='true' />
          </Button>
        }
      >
        <DropdownMenuItem
          disabled={isRealKeyLoading}
          onClick={handleCopyConnectionInfo}
        >
          {t('Copy Connection Info')}
          <DropdownMenuShortcut>
            <Link size={16} aria-hidden='true' />
          </DropdownMenuShortcut>
        </DropdownMenuItem>
        {chatPresets.length > 0 && (
          <DropdownMenuSub>
            <DropdownMenuSubTrigger>{t('Chat')}</DropdownMenuSubTrigger>
            <DropdownMenuSubContent>
              {chatPresets.map((preset) => (
                <DropdownMenuItem
                  key={preset.id}
                  onClick={() => handleOpenChatPreset(preset)}
                >
                  {preset.name}
                  {preset.type !== 'web' && (
                    <DropdownMenuShortcut>
                      <ExternalLink size={16} aria-hidden='true' />
                    </DropdownMenuShortcut>
                  )}
                </DropdownMenuItem>
              ))}
            </DropdownMenuSubContent>
          </DropdownMenuSub>
        )}
      </DataTableRowActionMenu>
    </div>
  )
}
