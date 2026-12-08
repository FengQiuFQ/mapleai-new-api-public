import { describe, expect, it } from 'vitest'

import {
  parseSubsiteOAuthHandoff,
  subsiteOAuthHandoffURL,
} from '../subsite-oauth'

const ticket = 'a'.repeat(43)
const state = 'b'.repeat(43)
const fragment = `#ticket=${ticket}&provider=github&intent=login&state=${state}`

describe('subsite OAuth broker handoff', () => {
  it('accepts a short opaque ticket in a HTTPS fragment without session credentials', () => {
    expect(parseSubsiteOAuthHandoff(fragment)).toEqual({
      ticket,
      provider: 'github',
      intent: 'login',
      state,
    })
    expect(
      subsiteOAuthHandoffURL(
        `https://tenant.example.com/oauth/subsite${fragment}`
      )
    ).toBe(`https://tenant.example.com/oauth/subsite${fragment}`)
  })

  it.each([
    `http://tenant.example.com/oauth/subsite${fragment}`,
    `https://user:secret@tenant.example.com/oauth/subsite${fragment}`,
    `https://tenant.example.com/other${fragment}`,
    `https://tenant.example.com/oauth/subsite?ticket=${ticket}${fragment}`,
    `https://tenant.example.com/oauth/subsite#ticket=invalid&provider=github&intent=login&state=${state}`,
    `https://tenant.example.com/oauth/subsite#ticket=${ticket}&provider=../bad&intent=login&state=${state}`,
    `https://tenant.example.com/oauth/subsite#ticket=${ticket}&provider=github&intent=unknown&state=${state}`,
  ])('rejects malformed transport or broker parameters: %s', (value) => {
    expect(subsiteOAuthHandoffURL(value)).toBeNull()
  })
})
