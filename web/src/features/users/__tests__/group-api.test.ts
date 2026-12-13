import { afterEach, expect, it, vi } from 'vitest'

import { getGroups as getChannelGroups } from '@/features/channels/api'
import en from '@/i18n/locales/en.json'
import fr from '@/i18n/locales/fr.json'
import ja from '@/i18n/locales/ja.json'
import ru from '@/i18n/locales/ru.json'
import viLocale from '@/i18n/locales/vi.json'
import tw from '@/i18n/locales/zh-TW.json'
import zh from '@/i18n/locales/zh.json'
import { api } from '@/lib/api'

import { getUserGroupNames } from '../api'

afterEach(() => vi.restoreAllMocks())

it.each([en, zh, tw, fr, ru, ja, viLocale])(
  'translates unified group settings in the active namespace',
  (locale) => {
    for (const key of [
      'Choose accessible channels and models, then set their multipliers. Blank rates inherit channel pricing.',
      'Allow access',
      'All models in allowed channels',
      'Select allowed models',
      'This user group is used by a subscription plan.',
    ] as const) {
      expect(locale.translation[key]).toBeTruthy()
    }
  }
)

it('loads user memberships without replacing the channel catalog', async () => {
  const get = vi.spyOn(api, 'get').mockImplementation(async (url) => ({
    data: {
      success: true,
      data: url === '/api/group/?type=user' ? ['default', 'VIP'] : ['Pro'],
    },
  }))

  expect((await getUserGroupNames()).data).toEqual(['default', 'VIP'])
  expect((await getChannelGroups()).data).toEqual(['Pro'])
  expect(get).toHaveBeenNthCalledWith(1, '/api/group/?type=user')
  expect(get).toHaveBeenNthCalledWith(2, '/api/group/')
})
