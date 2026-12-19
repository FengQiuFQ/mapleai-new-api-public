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
import { ChevronsUpDown } from 'lucide-react'
import { useMemo, useState, type ReactElement, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { GroupFreeFastBadge } from '@/components/fast-badge'
import { Button } from '@/components/ui/button'
import {
  Command,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
} from '@/components/ui/command'
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover'
import { useMediaQuery } from '@/hooks'
import type { FreeFastSchedule } from '@/lib/free-fast'
import {
  KEY_PROVIDERS,
  KEY_PROVIDER_LABELS,
  KEY_PROVIDER_ICONS,
  GROUP_PLATFORM_INFO,
  getGroupPlatform,
  getKeyProvider,
} from '@/lib/group-provider'
import { getLobeIcon } from '@/lib/lobe-icon'
import { cn } from '@/lib/utils'

import {
  AUTO_GROUP_FRAME_CLASS_NAME,
  AutoGroupFlowBorder,
  GroupRatioBadge,
} from './auto-group-visuals'

export type ApiKeyGroupOption = FreeFastSchedule & {
  value: string
  label: string
  desc?: string
  ratio?: number | string
  originalRatio?: number
  inherited?: boolean
  platform?: string
  order?: number
  hidden?: boolean
}

type ApiKeyGroupComboboxProps = {
  id?: string
  'aria-describedby'?: string
  'aria-invalid'?: boolean
  'data-slot'?: string
  'data-form-root'?: string
  options: ApiKeyGroupOption[]
  value?: string
  onValueChange: (value: string) => void
  placeholder?: string
  disabled?: boolean
  /**
   * Replaces the form-field trigger, for example with a compact badge in a
   * table cell. `triggerContent` is rendered inside it.
   */
  trigger?: ReactElement
  triggerContent?: ReactNode
  /** Extra classes for the dropdown, e.g. a width when the trigger is small. */
  contentClassName?: string
  compact?: boolean
}

export function ApiKeyGroupCombobox(props: ApiKeyGroupComboboxProps) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const [searchValue, setSearchValue] = useState('')
  const shouldReduceMotion = useMediaQuery('(prefers-reduced-motion: reduce)')
  const options = props.options
  const selectedOption = options.find((option) => option.value === props.value)
  const selectedDescription = selectedOption?.desc?.trim()
  const isAutoSelected = selectedOption?.value === 'auto'

  const filteredOptions = useMemo(() => {
    const search = searchValue.trim().toLowerCase()
    return options
      .filter((option) => {
        if (option.hidden) return false
        if (!search) return true
        const ratioText = String(option.ratio ?? '').toLowerCase()
        return (
          option.value.toLowerCase().includes(search) ||
          option.label.toLowerCase().includes(search) ||
          option.desc?.toLowerCase().includes(search) ||
          ratioText.includes(search) ||
          t(KEY_PROVIDER_LABELS[getKeyProvider(option.platform)])
            .toLowerCase()
            .includes(search) ||
          t(GROUP_PLATFORM_INFO[getGroupPlatform(option.platform)].label)
            .toLowerCase()
            .includes(search)
        )
      })
      .sort(
        (a, b) =>
          (a.order ?? 0) - (b.order ?? 0) || a.label.localeCompare(b.label)
      )
  }, [options, searchValue, t])
  const sections = [
    {
      key: 'auto',
      label: t('Auto'),
      icon: undefined,
      options: filteredOptions.filter((option) => option.value === 'auto'),
    },
    ...KEY_PROVIDERS.map((provider) => ({
      key: provider,
      label: t(KEY_PROVIDER_LABELS[provider]),
      icon: KEY_PROVIDER_ICONS[provider][0],
      options: filteredOptions.filter(
        (option) =>
          option.value !== 'auto' &&
          getKeyProvider(option.platform) === provider
      ),
    })),
  ].filter((section) => section.options.length > 0)

  const handleSelect = (selectedValue: string) => {
    props.onValueChange(selectedValue)
    setOpen(false)
    setSearchValue('')
  }

  return (
    <Popover open={open} onOpenChange={setOpen}>
      {props.trigger ? (
        <PopoverTrigger render={props.trigger}>
          {props.triggerContent}
        </PopoverTrigger>
      ) : (
        <PopoverTrigger
          render={
            <Button
              type='button'
              variant='outline'
              role='combobox'
              id={props.id}
              aria-describedby={props['aria-describedby']}
              aria-invalid={props['aria-invalid']}
              data-slot={props['data-slot']}
              data-form-root={props['data-form-root']}
              aria-expanded={open}
              data-auto-group-effect={isAutoSelected ? 'trigger' : undefined}
              disabled={props.disabled}
              className={cn(
                'border-input bg-muted/40 hover:bg-muted/55 hover:text-foreground active:bg-background data-popup-open:border-ring data-popup-open:bg-background data-popup-open:ring-ring/20 relative h-auto min-h-14 w-full justify-between gap-2 rounded-lg px-3 py-2 text-start shadow-none transition-[background-color,border-color,box-shadow] duration-150 data-popup-open:ring-[3px] sm:min-h-20 sm:gap-3 sm:px-4 sm:py-3',
                props.compact && 'min-h-12 sm:min-h-12 sm:px-3 sm:py-2',
                isAutoSelected &&
                  cn(
                    AUTO_GROUP_FRAME_CLASS_NAME,
                    'hover:border-primary/55 data-popup-open:border-primary/55 data-popup-open:ring-primary/20'
                  )
              )}
            />
          }
        >
          {isAutoSelected && (
            <AutoGroupFlowBorder shouldReduceMotion={shouldReduceMotion} />
          )}
          <span className='flex min-w-0 flex-1 items-center justify-between gap-2 sm:gap-3'>
            <span className='min-w-0 flex-1'>
              <span className='bg-muted/60 inline-flex max-w-full items-center gap-2 rounded-md px-2 py-0.5 text-sm font-semibold'>
                {selectedOption && !isAutoSelected && (
                  <span aria-hidden='true' className='shrink-0'>
                    {getLobeIcon(
                      GROUP_PLATFORM_INFO[
                        getGroupPlatform(selectedOption.platform)
                      ].icon,
                      16
                    )}
                  </span>
                )}
                <span className='min-w-0 wrap-anywhere whitespace-normal'>
                  {selectedOption?.label ||
                    props.placeholder ||
                    t('Select a group')}
                </span>
              </span>
              {selectedOption?.free_fast_enabled && !isAutoSelected && (
                <span className='mt-1 block'>
                  <GroupFreeFastBadge {...selectedOption} />
                </span>
              )}
              {selectedDescription && (
                <span
                  data-slot='group-description'
                  className='text-muted-foreground mt-1.5 block text-xs leading-relaxed wrap-anywhere whitespace-pre-line'
                >
                  {selectedDescription}
                </span>
              )}
            </span>
            <span className='shrink-0 self-start pt-0.5'>
              <GroupRatioBadge
                platform={selectedOption?.platform}
                ratio={selectedOption?.ratio}
                originalRatio={selectedOption?.originalRatio}
                isAuto={isAutoSelected}
                shouldReduceMotion={shouldReduceMotion}
              />
            </span>
          </span>
          <ChevronsUpDown
            aria-hidden='true'
            className='size-4 shrink-0 opacity-50'
          />
        </PopoverTrigger>
      )}
      <PopoverContent
        align='start'
        className={cn(
          'data-closed:zoom-out-100 data-open:zoom-in-100 data-[side=bottom]:slide-in-from-top-0 data-[side=left]:slide-in-from-right-0 data-[side=right]:slide-in-from-left-0 data-[side=top]:slide-in-from-bottom-0 w-[var(--anchor-width)] max-w-[calc(100vw-2rem)] overflow-hidden rounded-xl p-0 shadow-lg data-closed:duration-75 data-open:duration-100',
          props.contentClassName
        )}
        onWheel={(event) => event.stopPropagation()}
        onTouchMove={(event) => event.stopPropagation()}
        onPointerDown={(event) => event.stopPropagation()}
      >
        <Command shouldFilter={false} defaultValue={props.value}>
          <CommandInput
            placeholder={t('Search...')}
            value={searchValue}
            onValueChange={setSearchValue}
          />
          <CommandList className='max-h-[360px]'>
            <CommandEmpty>{t('No group found.')}</CommandEmpty>
            {sections.map((section) => (
              <CommandGroup
                key={section.key}
                heading={
                  <span className='flex items-center gap-2 py-1'>
                    {section.icon && (
                      <span aria-hidden='true'>
                        {getLobeIcon(section.icon, 16)}
                      </span>
                    )}
                    {section.label}
                  </span>
                }
              >
                {section.options.map((option) => {
                  const isAutoOption = option.value === 'auto'
                  const description = option.desc?.trim()
                  const icon =
                    GROUP_PLATFORM_INFO[getGroupPlatform(option.platform)].icon

                  return (
                    <CommandItem
                      key={option.value}
                      value={option.value}
                      data-checked={props.value === option.value}
                      data-auto-group-effect={
                        isAutoOption ? 'option' : undefined
                      }
                      onSelect={() => handleSelect(option.value)}
                      className={cn(
                        'data-[selected=true]:bg-muted data-[checked=true]:bg-accent border-border/60 mb-1 items-start gap-2 rounded-xl border-b px-3 py-3 transition-colors last:mb-0 [&>svg]:mt-0.5',
                        isAutoOption &&
                          cn(
                            AUTO_GROUP_FRAME_CLASS_NAME,
                            'border-primary/35 data-[selected=true]:border-primary/55'
                          )
                      )}
                    >
                      {isAutoOption && (
                        <AutoGroupFlowBorder
                          shouldReduceMotion={shouldReduceMotion}
                        />
                      )}
                      <span className='flex min-w-0 flex-1 items-start justify-between gap-3'>
                        <span className='min-w-0 flex-1'>
                          <span className='bg-muted/60 inline-flex max-w-full items-center gap-2 rounded-md px-2 py-0.5 text-xs font-semibold'>
                            {!isAutoOption && (
                              <span aria-hidden='true' className='shrink-0'>
                                {getLobeIcon(icon, 16)}
                              </span>
                            )}
                            <span className='min-w-0 wrap-anywhere'>
                              {option.label}
                            </span>
                          </span>
                          {!isAutoOption && option.free_fast_enabled && (
                            <span className='mt-1 block'>
                              <GroupFreeFastBadge {...option} />
                            </span>
                          )}
                          {description && (
                            <span
                              data-slot='group-description'
                              className='text-muted-foreground mt-1.5 block text-xs leading-relaxed wrap-anywhere whitespace-pre-line'
                            >
                              {description}
                            </span>
                          )}
                        </span>
                        <GroupRatioBadge
                          platform={option.platform}
                          ratio={option.ratio}
                          originalRatio={option.originalRatio}
                          isAuto={isAutoOption}
                          shouldReduceMotion={shouldReduceMotion}
                        />
                      </span>
                    </CommandItem>
                  )
                })}
              </CommandGroup>
            ))}
          </CommandList>
        </Command>
      </PopoverContent>
    </Popover>
  )
}
