import {
  useAuthStore,
  type AuthUser,
  type LoginSession,
} from '@/stores/auth-store'

export function actorScope(auth: {
  user: Pick<AuthUser, 'id' | 'subsite_id'> | null
  session: Pick<LoginSession, 'sid'> | null
}): string {
  return JSON.stringify([
    auth.user?.id ?? 0,
    auth.user?.subsite_id ?? 0,
    auth.session?.sid ?? '',
  ])
}

export function useActorScope(): string {
  return useAuthStore((state) => actorScope(state.auth))
}
