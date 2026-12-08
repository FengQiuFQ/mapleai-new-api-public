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
import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

export interface GroupNotificationPreferences {
  enabled: boolean
  price_changes: boolean
  availability: boolean
  email: boolean
  bark: boolean
}
export interface GroupNotifications {
  subscriptions: Array<{ group: string }>
  preferences: GroupNotificationPreferences
  channels: { email: boolean; bark: boolean }
  delivery_summary: Partial<
    Record<'pending' | 'sent' | 'cancelled' | 'unknown' | 'sending', number>
  >
}
export async function getGroupNotifications(
  signal?: AbortSignal
): Promise<GroupNotifications> {
  const response = requireServerSuccess(
    (await api.get('/api/group-notifications', { signal })).data
  )
  return response.data as GroupNotifications
}
export async function setGroupSubscription(group: string, subscribed: boolean) {
  const response = subscribed
    ? await api.put('/api/group-notifications/subscriptions', { group })
    : await api.delete(
        `/api/group-notifications/subscriptions?${new URLSearchParams({ group })}`
      )
  requireServerSuccess(response.data)
}
export async function updateGroupNotificationPreferences(
  preferences: Partial<GroupNotificationPreferences>
): Promise<GroupNotificationPreferences> {
  const response = requireServerSuccess(
    (await api.put('/api/group-notifications/preferences', preferences)).data
  )
  return response.data as GroupNotificationPreferences
}
