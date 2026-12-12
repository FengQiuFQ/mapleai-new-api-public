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
import { z } from 'zod'

export const legalSettingsSchema = z.object({
  default_documents_enabled: z.boolean().optional(),
  user_agreement: z.string().optional(),
  privacy_policy: z.string().optional(),
  acceptable_use_policy: z.string().optional(),
  refund_policy: z.string().optional(),
  disclaimer: z.string().optional(),
  data_processing: z.string().optional(),
  business_statement: z.string().optional(),
  supported_regions: z.string().optional(),
})

export type LegalSettingsValues = z.infer<typeof legalSettingsSchema>

export function normalizeLegalSettings(
  values?: LegalSettingsValues
): LegalSettingsValues {
  return {
    default_documents_enabled: values?.default_documents_enabled === true,
    user_agreement: values?.user_agreement ?? '',
    privacy_policy: values?.privacy_policy ?? '',
    acceptable_use_policy: values?.acceptable_use_policy ?? '',
    refund_policy: values?.refund_policy ?? '',
    disclaimer: values?.disclaimer ?? '',
    data_processing: values?.data_processing ?? '',
    business_statement: values?.business_statement ?? '',
    supported_regions: values?.supported_regions ?? '',
  }
}
