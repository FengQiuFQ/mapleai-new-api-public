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
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { DateTimePicker } from '@/components/datetime-picker'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { formatTimestampToDate } from '@/lib/format'

import { getPresetExpiry } from '../lib'

const NEVER = 'never'
const CUSTOM = 'custom'

type ApiKeyExpiryFieldProps = {
  value: Date | null
  onChange: (value: Date | null) => void
  /**
   * Expiry stored on the key being edited, or `null`. While it is still in
   * the future the presets extend it instead of counting from now.
   */
  currentExpiry: Date | null
}

/**
 * Expiry as quick choices (never, 7 / 30 / 90 days, custom) with the exact
 * date and time below for anything else. Remount it (via `key`) for another
 * key so the highlighted choice starts over.
 */
export function ApiKeyExpiryField(props: ApiKeyExpiryFieldProps) {
  const { t } = useTranslation()
  // The last choice the user made; until then it follows the loaded value.
  const [pickedChoice, setPickedChoice] = useState<string | null>(null)
  const choice = pickedChoice ?? (props.value ? CUSTOM : NEVER)
  const now = Date.now()
  const isExtending =
    props.currentExpiry !== null && props.currentExpiry.getTime() > now
  const presets = [
    { days: 7, label: t('7 days') },
    { days: 30, label: t('30 days') },
    { days: 90, label: t('90 days') },
  ]

  const handleChoice = (values: unknown[]) => {
    const next = values[0]
    // Pressing the active choice again keeps it.
    if (typeof next !== 'string') return

    setPickedChoice(next)
    if (next === NEVER) {
      props.onChange(null)
      return
    }
    if (next === CUSTOM) return
    props.onChange(getPresetExpiry(Number(next), now, props.currentExpiry))
  }

  return (
    <div className='flex min-w-0 flex-col gap-2'>
      <ToggleGroup
        aria-label={t('Expiration Time')}
        variant='outline'
        size='sm'
        spacing={1}
        value={[choice]}
        onValueChange={handleChoice}
        className='flex-wrap'
      >
        <ToggleGroupItem value={NEVER}>{t('Never')}</ToggleGroupItem>
        {presets.map((preset) => (
          <ToggleGroupItem key={preset.days} value={String(preset.days)}>
            {isExtending
              ? t('Extend by {{duration}}', { duration: preset.label })
              : preset.label}
          </ToggleGroupItem>
        ))}
        <ToggleGroupItem value={CUSTOM}>{t('Custom')}</ToggleGroupItem>
      </ToggleGroup>

      {choice !== NEVER && (
        <DateTimePicker
          value={props.value ?? undefined}
          onChange={(date) => {
            // Clearing the date is the same as choosing never.
            setPickedChoice(date ? CUSTOM : NEVER)
            props.onChange(date ?? null)
          }}
          className='min-w-0 [&_input[type=time]]:w-28 sm:[&_input[type=time]]:w-32'
        />
      )}

      {isExtending && props.currentExpiry && (
        <p className='text-muted-foreground text-xs tabular-nums'>
          {t('Currently expires {{date}}', {
            date: formatTimestampToDate(
              props.currentExpiry.getTime(),
              'milliseconds'
            ),
          })}
        </p>
      )}
    </div>
  )
}
