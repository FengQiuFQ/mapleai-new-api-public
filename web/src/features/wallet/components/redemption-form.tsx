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
import { ExternalLink, Gift, Loader2 } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  InputGroup,
  InputGroupAddon,
  InputGroupInput,
} from '@/components/ui/input-group'
import { Label } from '@/components/ui/label'

interface RedemptionFormProps {
  code: string
  onCodeChange: (code: string) => void
  onRedeem: () => void
  redeeming: boolean
  /** Where a code can be bought, when the site sells them */
  topupLink?: string
}

/** Adding balance with a redemption code. */
export function RedemptionForm(props: RedemptionFormProps) {
  const { t } = useTranslation()

  return (
    <div className='space-y-2.5'>
      <Label
        htmlFor='redemption-code'
        className='text-muted-foreground text-xs font-medium tracking-wide uppercase'
      >
        {t('Redemption Code')}
      </Label>
      <div className='grid gap-2 sm:grid-cols-[minmax(0,1fr)_auto]'>
        <InputGroup className='h-10'>
          <InputGroupAddon>
            <Gift aria-hidden='true' />
          </InputGroupAddon>
          <InputGroupInput
            id='redemption-code'
            value={props.code}
            onChange={(e) => props.onCodeChange(e.target.value)}
            placeholder={t('Enter your redemption code')}
          />
        </InputGroup>
        <Button
          onClick={props.onRedeem}
          disabled={props.redeeming}
          className='h-10 px-5'
        >
          {props.redeeming && <Loader2 className='animate-spin' />}
          {t('Redeem')}
        </Button>
      </div>
      {props.topupLink && (
        <p className='text-muted-foreground text-xs'>
          {t('Need a redemption code?')}{' '}
          <a
            href={props.topupLink}
            target='_blank'
            rel='noopener noreferrer'
            className='text-foreground inline-flex items-center gap-1 underline-offset-4 hover:underline'
          >
            {t('Get one here')}
            <ExternalLink className='size-3' aria-hidden='true' />
          </a>
        </p>
      )}
    </div>
  )
}
