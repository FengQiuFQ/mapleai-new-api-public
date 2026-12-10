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
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'

import type { Subsite } from '../api'
import type { useSubsiteAction } from '../hooks/use-subsite-action'
import { SubsiteFulfillmentPanel } from './fulfillment'

export function AdminSubsiteOpening(props: {
  site: Subsite
  actions: Pick<ReturnType<typeof useSubsiteAction>, 'run' | 'busy'>
}) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const fulfillment = props.site.fulfillment
  const disabled = props.actions.busy || props.site.status !== 'active'
  const retry = (target: 'domain' | 'email') =>
    props.actions.run({
      method: 'post',
      path: `/admin/subsites/${props.site.id}/fulfillment/retry`,
      body: { revision: props.site.revision, target },
      authorization: {
        subsite_id: props.site.id,
        action: 'fulfillment_retry',
        target_id: 0,
        revision: props.site.revision,
      },
      successMessage: 'Opening retry requested',
    })
  return (
    <>
      <Button size='sm' variant='outline' onClick={() => setOpen(true)}>
        {t('Opening progress')}
      </Button>
      <Dialog
        open={open}
        onOpenChange={setOpen}
        title={t('Subsite opening progress')}
        description={props.site.site_name}
        contentClassName='sm:max-w-3xl'
      >
        <SubsiteFulfillmentPanel
          fulfillment={fulfillment}
          actions={
            fulfillment && (
              <>
                {['queued', 'failed'].includes(fulfillment.status) && (
                  <Button
                    variant='outline'
                    disabled={disabled}
                    onClick={() => void retry('domain')}
                  >
                    {t('Retry domain setup')}
                  </Button>
                )}
                {['pending', 'failed', 'no_recipient', 'uncertain'].includes(
                  fulfillment.email_status
                ) && (
                  <Button
                    variant='outline'
                    disabled={disabled || fulfillment.status !== 'ready'}
                    onClick={() => void retry('email')}
                  >
                    {t('Retry opening email')}
                  </Button>
                )}
              </>
            )
          }
        />
      </Dialog>
    </>
  )
}
