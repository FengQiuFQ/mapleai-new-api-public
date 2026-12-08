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
import { useFormState, useWatch, type UseFormReturn } from 'react-hook-form'

import { TokenAdmissionFields } from '@/components/token-admission-fields'
import type { TokenAdmissionPolicy } from '@/lib/token-admission'

import type { ApiKeyFormValues } from '../lib/api-key-form'

export function ApiKeyAdmissionFields(props: {
  form: UseFormReturn<ApiKeyFormValues>
}) {
  const admission = useWatch({ control: props.form.control, name: 'admission' })
  const { errors, isSubmitted } = useFormState({ control: props.form.control })
  const messages: Partial<Record<keyof TokenAdmissionPolicy, string>> = {}
  for (const field of Object.keys(
    admission
  ) as (keyof TokenAdmissionPolicy)[]) {
    const source = field.startsWith('quota_') ? `${field}_dollars` : field
    const error = errors.admission?.[source as keyof typeof admission]
    if (error?.message) messages[field] = error.message
  }
  return (
    <TokenAdmissionFields
      value={admission}
      errors={messages}
      onChange={(value) => {
        for (const field of Object.keys(
          value
        ) as (keyof TokenAdmissionPolicy)[]) {
          if (value[field] !== admission[field]) {
            props.form.setValue(`admission.${field}`, value[field], {
              shouldDirty: true,
              shouldValidate: isSubmitted,
            })
          }
        }
      }}
      spendingDraft={{
        quota_5h: admission.quota_5h_dollars,
        quota_1d: admission.quota_1d_dollars,
        quota_7d: admission.quota_7d_dollars,
      }}
      onSpendingDraftChange={(field, amount) => {
        props.form.setValue(`admission.${field}_dollars`, amount, {
          shouldDirty: true,
          shouldValidate: isSubmitted,
        })
      }}
    />
  )
}
