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
import { useTranslation } from 'react-i18next'

import { Label } from '@/components/ui/label'
import { ApiKeyGroupCombobox } from '@/features/keys/components/api-key-group-combobox'
import { useUserGroupOptions } from '@/features/keys/hooks/use-user-groups'

export function TeamKeyGroupField(props: {
  value: string
  disabled: boolean
  onChange: (value: string) => void
}) {
  const { t } = useTranslation()
  const options = useUserGroupOptions()
  return (
    <div className='space-y-2'>
      <Label htmlFor='team-key-group'>{t('Group')}</Label>
      <ApiKeyGroupCombobox
        id='team-key-group'
        compact
        value={props.value}
        options={options}
        disabled={props.disabled}
        placeholder={props.value || t('User default')}
        onValueChange={props.onChange}
      />
    </div>
  )
}
