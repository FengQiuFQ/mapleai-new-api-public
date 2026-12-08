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
export type ContentPage<T> = {
  items: T[]
  total: number
  page: number
  page_size: number
}
export type Announcement = {
  id: number
  revision: number
  title: string
  content: string
  status: 'draft' | 'active' | 'archived'
  notify_mode: 'silent' | 'popup'
  starts_at?: string | null
  ends_at?: string | null
  updated_at: string
  targeting?: AnnouncementTargeting
}
export type AnnouncementCondition =
  | {
      type: 'balance'
      operator: 'gt' | 'gte' | 'lt' | 'lte' | 'eq'
      value: number
    }
  | { type: 'subscription'; operator: 'in'; groups: string[] }
export type AnnouncementTargeting = {
  any_of: { all_of: AnnouncementCondition[] }[]
}

export type UserAnnouncement = {
  id: number
  revision: number
  title: string
  content: string
  notify_mode: 'silent' | 'popup'
  updated_at: string
  read_at: string | null
}
export type Ticket = {
  id: number
  revision: number
  subject: string
  priority: string
  status: string
  last_message_at: string
  created_at: string
}
export type Attachment = {
  id: number
  file_name: string
  content_type: string
  size_bytes: number
  width: number
  height: number
}
export type TicketMessage = {
  id: number
  author_role: 'owner' | 'platform'
  content: string
  created_at: string
  attachments: Attachment[]
}
export type TicketDetail = {
  ticket: Ticket
  messages: TicketMessage[]
  has_more: boolean
}
