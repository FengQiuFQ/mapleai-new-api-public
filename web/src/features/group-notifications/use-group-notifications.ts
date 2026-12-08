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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useEffect, useRef } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { useActorScope } from '@/hooks/use-actor-scope'
import { handleServerError } from '@/lib/handle-server-error'

import {
  getGroupNotifications,
  setGroupSubscription,
  updateGroupNotificationPreferences,
  type GroupNotifications,
} from './api'

type Activation = { actor: string; revision: number }
type ScopedChange<T> = { value: T; activation: Activation }
type SubscriptionChange = { group: string; subscribed: boolean }

export function useGroupNotifications() {
  const { t } = useTranslation()
  const actor = useActorScope()
  const current = useRef({ actor, revision: 0, mounted: true })
  if (current.current.actor !== actor) {
    current.current = {
      actor,
      revision: current.current.revision + 1,
      mounted: true,
    }
  }
  useEffect(() => {
    current.current.mounted = true
    return () => {
      current.current.mounted = false
    }
  }, [])
  const activation = { actor, revision: current.current.revision }
  const isCurrent = (scope: Activation) =>
    current.current.mounted &&
    current.current.actor === scope.actor &&
    current.current.revision === scope.revision
  const client = useQueryClient()
  const queryKey = ['group-notifications', actor]
  const query = useQuery({
    queryKey,
    queryFn: ({ signal }) => getGroupNotifications(signal),
    staleTime: 60_000,
    refetchOnMount: 'always',
    meta: { errorToast: false },
  })
  const subscriptionMutation = useMutation({
    mutationKey: ['group-subscription', actor],
    mutationFn: ({
      value,
      activation: scope,
    }: ScopedChange<SubscriptionChange>) => {
      if (!isCurrent(scope)) throw new Error('Operation scope changed')
      return setGroupSubscription(value.group, value.subscribed)
    },
    onMutate: async ({ value: { group, subscribed }, activation: scope }) => {
      const key = ['group-notifications', scope.actor]
      await client.cancelQueries({ queryKey: key })
      if (!isCurrent(scope)) return { wasSubscribed: false }
      const wasSubscribed =
        client
          .getQueryData<GroupNotifications>(key)
          ?.subscriptions.some((item) => item.group === group) ?? false
      client.setQueryData<GroupNotifications>(key, (previous) =>
        previous
          ? {
              ...previous,
              subscriptions: [
                ...previous.subscriptions.filter(
                  (item) => item.group !== group
                ),
                ...(subscribed ? [{ group }] : []),
              ],
            }
          : previous
      )
      return { wasSubscribed }
    },
    onError: (error, { value: { group }, activation: scope }, context) => {
      if (!isCurrent(scope)) return
      client.setQueryData<GroupNotifications>(
        ['group-notifications', scope.actor],
        (previous) =>
          previous
            ? {
                ...previous,
                subscriptions: [
                  ...previous.subscriptions.filter(
                    (item) => item.group !== group
                  ),
                  ...(context?.wasSubscribed ? [{ group }] : []),
                ],
              }
            : previous
      )
      handleServerError(error, t('Could not update group subscription'))
    },
    onSuccess: (_data, { value: { subscribed }, activation: scope }) => {
      if (isCurrent(scope)) {
        toast.success(t(subscribed ? 'Group followed' : 'Group unfollowed'))
      }
    },
  })
  const preferenceMutation = useMutation({
    mutationKey: ['group-notification-preferences', actor],
    mutationFn: ({
      value,
      activation: scope,
    }: ScopedChange<Partial<GroupNotifications['preferences']>>) => {
      if (!isCurrent(scope)) throw new Error('Operation scope changed')
      return updateGroupNotificationPreferences(value)
    },
    onMutate: ({ activation: scope }) =>
      client.cancelQueries({ queryKey: ['group-notifications', scope.actor] }),
    onSuccess: async (value, { activation: scope }) => {
      if (!isCurrent(scope)) return
      const key = ['group-notifications', scope.actor]
      await client.cancelQueries({ queryKey: key })
      if (!isCurrent(scope)) return
      client.setQueryData<GroupNotifications>(key, (previous) =>
        previous ? { ...previous, preferences: value } : previous
      )
      toast.success(t('Notification preferences saved'))
    },
    onError: (error, { activation: scope }) => {
      if (isCurrent(scope)) {
        handleServerError(error, t('Could not save notification preferences'))
      }
    },
  })
  const subscriptions = {
    ...subscriptionMutation,
    mutate: (value: SubscriptionChange) =>
      subscriptionMutation.mutate({ value, activation }),
    mutateAsync: (value: SubscriptionChange) =>
      subscriptionMutation.mutateAsync({ value, activation }),
  }
  const preferences = {
    ...preferenceMutation,
    mutate: (value: Partial<GroupNotifications['preferences']>) =>
      preferenceMutation.mutate({ value, activation }),
    mutateAsync: (value: Partial<GroupNotifications['preferences']>) =>
      preferenceMutation.mutateAsync({ value, activation }),
  }
  return { query, subscriptions, preferences }
}
