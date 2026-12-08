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
import { useState } from 'react'

import { api } from '@/lib/api'

import {
  HumanVerification,
  useHumanVerification,
  withHumanVerification,
  type HumanVerificationScope,
} from '..'

/**
 * A form that follows the documented contract: validate, take the request,
 * reset, submit, and report a failure back to the hook.
 */
export function VerifiedForm(props: { scope: HumanVerificationScope }) {
  const verification = useHumanVerification(props.scope)
  const [code, setCode] = useState('')

  const submit = async () => {
    if (!verification.validate()) return
    const request = verification.request
    verification.reset()
    const res = await api.post(
      '/api/test-action',
      {},
      withHumanVerification({}, request)
    )
    setCode(verification.handleFailure(res.data) ?? '')
  }

  return (
    <>
      <button type='button' onClick={() => void submit()}>
        Submit
      </button>
      <output aria-label='Rejection code'>{code}</output>
      <HumanVerification verification={verification} />
    </>
  )
}
