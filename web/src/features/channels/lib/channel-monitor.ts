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
import type { ChannelFormValues } from './channel-form'
import type { ChannelGroupDisplay } from './channel-groups'

// Mirror the server's public GPT-family selection; private aliases and image
// models do not expose an identification control.
export function getChannelIdentificationModel(
  values: Pick<ChannelFormValues, 'models'> &
    Partial<Pick<ChannelFormValues, 'group'>>,
  catalog: readonly Pick<ChannelGroupDisplay, 'value' | 'platform'>[] = []
): string | undefined {
  if (
    values.group?.length &&
    values.group.every((value) => {
      const platform = catalog.find((group) => group.value === value)?.platform
      return platform && platform !== 'openai'
    })
  ) {
    return undefined
  }
  return values.models
    .split(',')
    .map((name) => name.trim())
    .find(
      (name) =>
        /^(?:openai\/)?(?:gpt|chatgpt|codex|o[134])(?:$|[-_.:]|[0-9])/i.test(
          name
        ) &&
        !name.toLowerCase().includes('gpt-image') &&
        !name.toLowerCase().includes('codex-auto')
    )
}
