import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Plus, Trash2, Undo2 } from 'lucide-react'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import {
  sideDrawerContentClassName,
  sideDrawerFormClassName,
  sideDrawerHeaderClassName,
  sideDrawerFooterClassName,
} from '@/components/drawer-layout'
import { GroupMultiplierBadge } from '@/components/group-badge'
import { MultiSelect } from '@/components/multi-select'
import { Button } from '@/components/ui/button'
import { Combobox } from '@/components/ui/combobox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { Switch } from '@/components/ui/switch'
import { handleServerError } from '@/lib/handle-server-error'

import { getUserPricingGroups, saveUserPricingGroup } from '../api'
import type { PricingGroups, UserGroupAccess } from '../types'
import { useUsers } from './users-provider'

export function UserPricingGroupsDrawer({ onClose }: { onClose: () => void }) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const { triggerRefresh } = useUsers()
  const [saving, setSaving] = useState(false)
  const [deleting, setDeleting] = useState(false)
  const [selected, setSelected] = useState<string>()
  const [name, setName] = useState('')
  const [draft, setDraft] = useState<Record<string, string>>({})
  const [accessDraft, setAccessDraft] = useState<UserGroupAccess>()
  const [data, setData] = useState<PricingGroups>()
  const query = useQuery({
    queryKey: ['admin-pricing-groups'],
    queryFn: getUserPricingGroups,
    refetchOnMount: 'always',
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
    retry: false,
    gcTime: 0,
  })
  // Keep the editor's original revision, even if another observer refreshes
  // the shared list. The server rejects stale edits instead of overwriting.
  useEffect(() => {
    if (!data && query.isSuccess && !query.isFetching) setData(query.data)
  }, [data, query.data, query.isSuccess, query.isFetching])
  const names = Object.keys(data?.groups ?? {}).sort()
  const current = selected ?? names[0] ?? ''
  const original =
    data && Object.hasOwn(data.groups, current) ? data.groups[current] : {}
  const newName = name.trim()
  const count =
    data && Object.hasOwn(data.counts, current) ? data.counts[current] : 0
  const policy = accessDraft ??
    data?.access?.[current] ?? {
      routes: current ? (data?.channels.map((row) => row.group) ?? []) : [],
      models: null,
    }
  const modelOptions = [
    ...new Set(
      data?.channels
        .filter((row) => policy.routes.includes(row.group))
        .flatMap((row) => row.models ?? []) ?? []
    ),
  ]
    .sort()
    .map((value) => ({ value, label: value }))
  const switchGroup = (group: string) => {
    setSelected(group)
    setName('')
    setDeleting(false)
    setDraft({})
    setAccessDraft(undefined)
  }
  const save = async (catalog: PricingGroups) => {
    const rates = { ...original }
    for (const [group, value] of Object.entries(draft)) {
      if (!value.trim()) delete rates[group]
      else rates[group] = Number(value)
    }
    const rows = Object.entries(rates).map(([group, ratio]) => ({
      group,
      ratio,
    }))
    if (
      !deleting &&
      rows.some(({ group, ratio }) => {
        const channel = catalog.channels.find((row) => row.group === group)
        return (
          !Number.isFinite(ratio) ||
          ratio <= 0 ||
          ((!Object.hasOwn(original, group) || original[group] !== ratio) &&
            (!channel || ratio >= channel.base))
        )
      })
    ) {
      toast.error(
        t(
          'Select each group once and enter a positive multiplier below its regular rate.'
        )
      )
      return
    }
    setSaving(true)
    try {
      const action = current ? 'update' : 'create'
      const updated = await saveUserPricingGroup({
        action: deleting ? 'delete' : action,
        name: current || newName,
        revision: catalog.revision,
        rates: deleting ? [] : rows,
        access: policy,
      })
      client.setQueryData(['admin-pricing-groups'], updated)
      void client.invalidateQueries({ queryKey: ['admin-user-group-names'] })
      setData(updated)
      switchGroup(
        deleting
          ? (Object.keys(updated.groups).sort()[0] ?? '')
          : current || newName
      )
      triggerRefresh()
      toast.success(t('Changes saved'))
    } catch (error) {
      handleServerError(error, t('Failed to save'))
    } finally {
      setSaving(false)
    }
  }
  const saveLabel = saving ? t('Saving...') : t('Save changes')
  return (
    <Sheet
      open
      onOpenChange={(open) => {
        if (!open && !saving) onClose()
      }}
    >
      <SheetContent className={sideDrawerContentClassName('sm:max-w-[620px]')}>
        <SheetHeader className={sideDrawerHeaderClassName()}>
          <SheetTitle>{t('User Group')}</SheetTitle>
          <SheetDescription>
            {t(
              'Choose accessible channels and models, then set their multipliers. Blank rates inherit channel pricing.'
            )}
          </SheetDescription>
        </SheetHeader>
        <div className={sideDrawerFormClassName()}>
          {query.isError && (
            <Button variant='outline' onClick={() => query.refetch()}>
              {t('Retry')}
            </Button>
          )}
          {!data && query.isFetching && <p role='status'>{t('Loading...')}</p>}
          {data && (
            <>
              {names.length > 0 && (
                <div className='flex min-w-0 gap-2'>
                  <Combobox
                    aria-label={t('User Group')}
                    className='min-w-0 flex-1'
                    value={current}
                    disabled={
                      saving ||
                      Object.keys(draft).length > 0 ||
                      !!accessDraft ||
                      !!newName
                    }
                    placeholder={t('Select a group')}
                    onValueChange={(value) => switchGroup(value ?? '')}
                    options={names.map((value) => ({ value, label: value }))}
                  />
                  <Button
                    variant='outline'
                    disabled={
                      !current ||
                      saving ||
                      Object.keys(draft).length > 0 ||
                      !!accessDraft
                    }
                    onClick={() => switchGroup('')}
                  >
                    <Plus />
                    {t('Add user group')}
                  </Button>
                </div>
              )}
              {!current && (
                <div className='space-y-2'>
                  <Label htmlFor='pricing-group-name'>
                    {t('User group name')}
                  </Label>
                  <Input
                    id='pricing-group-name'
                    value={name}
                    disabled={saving}
                    onChange={(event) => setName(event.target.value)}
                    maxLength={64}
                  />
                  {names.includes(newName) && (
                    <p className='text-destructive text-sm' role='alert'>
                      {t('Group name already exists')}
                    </p>
                  )}
                </div>
              )}
              <div className='divide-y'>
                <div className='text-muted-foreground flex justify-between gap-3 pb-2 text-xs'>
                  <span>{t('Channel')}</span>
                  <span>{t('Discounted multiplier')}</span>
                </div>
                {data.channels.map((channel) => {
                  const group = channel.group
                  const saved = Object.hasOwn(original, group)
                    ? original[group]
                    : undefined
                  const value = Object.hasOwn(draft, group)
                    ? draft[group]
                    : String(saved ?? '')
                  const ratio = Number(value)
                  const allowed = policy.routes.includes(group)
                  const invalid =
                    !!value &&
                    ratio !== saved &&
                    (!Number.isFinite(ratio) ||
                      ratio <= 0 ||
                      ratio >= channel.base)
                  return (
                    <div
                      key={group}
                      className='grid grid-cols-[auto_minmax(0,1fr)_6rem] items-center gap-3 py-3'
                    >
                      <Switch
                        checked={allowed}
                        aria-label={`${t('Allow access')}: ${channel.label || group}`}
                        disabled={saving || deleting}
                        onCheckedChange={(checked) => {
                          const routes = checked
                            ? [...policy.routes, group]
                            : policy.routes.filter((route) => route !== group)
                          const available = new Set(
                            data.channels
                              .filter((row) => routes.includes(row.group))
                              .flatMap((row) => row.models ?? [])
                          )
                          setAccessDraft({
                            routes,
                            models:
                              policy.models?.filter((model) =>
                                available.has(model)
                              ) ?? null,
                          })
                        }}
                      />
                      <div className='min-w-0 space-y-1.5'>
                        <div className='text-sm font-medium break-words'>
                          {channel.label || group}
                        </div>
                        {data.channels.some(
                          (c) => c.group !== group && c.label === channel.label
                        ) && (
                          <p className='text-muted-foreground text-xs break-all'>
                            {group}
                          </p>
                        )}
                        {allowed && (
                          <GroupMultiplierBadge
                            ratio={
                              ratio > 0 && !invalid
                                ? Math.min(ratio, channel.base)
                                : channel.base
                            }
                            originalRatio={channel.base}
                          />
                        )}
                      </div>
                      <Input
                        type='number'
                        step='any'
                        inputMode='decimal'
                        aria-label={`${t('Discounted multiplier')}: ${channel.label || group}`}
                        aria-invalid={invalid}
                        placeholder={`${channel.base}x`}
                        disabled={
                          saving ||
                          deleting ||
                          !allowed ||
                          (channel.base <= 0 && saved == null)
                        }
                        value={value}
                        onChange={(event) => {
                          const next = { ...draft, [group]: event.target.value }
                          if (next[group] === String(saved ?? '')) {
                            delete next[group]
                          }
                          setDraft(next)
                        }}
                      />
                    </div>
                  )
                })}
                {Object.entries(original).map(([group, rate]) => {
                  if (data.channels.some((row) => row.group === group)) {
                    return null
                  }
                  const removed =
                    Object.hasOwn(draft, group) && draft[group] === ''
                  const label = removed ? t('Undo') : t('Remove group')
                  return (
                    <div
                      key={group}
                      className='flex items-center gap-3 py-3 text-sm'
                    >
                      <div className='min-w-0 flex-1 break-all'>
                        {group}
                        <p className='text-muted-foreground text-xs'>
                          {t('Unavailable')}
                        </p>
                      </div>
                      <span className={removed ? 'line-through' : undefined}>
                        {rate}x
                      </span>
                      <Button
                        size='icon-sm'
                        variant='ghost'
                        disabled={saving || deleting}
                        title={label}
                        aria-label={`${label}: ${group}`}
                        onClick={() => {
                          const next = { ...draft, [group]: '' }
                          if (removed) delete next[group]
                          setDraft(next)
                        }}
                      >
                        {removed ? <Undo2 /> : <Trash2 />}
                      </Button>
                    </div>
                  )
                })}
              </div>
              <div className='space-y-3 border-t pt-4'>
                <div className='flex items-center justify-between gap-3'>
                  <Label htmlFor='user-group-all-models'>
                    {t('All models in allowed channels')}
                  </Label>
                  <Switch
                    id='user-group-all-models'
                    checked={policy.models === null}
                    disabled={saving || deleting}
                    onCheckedChange={(all) =>
                      setAccessDraft({ ...policy, models: all ? null : [] })
                    }
                  />
                </div>
                {policy.models !== null && (
                  <div className='space-y-2'>
                    <Label htmlFor='user-group-models'>
                      {t('Select allowed models')}
                    </Label>
                    <MultiSelect
                      id='user-group-models'
                      options={modelOptions}
                      selected={policy.models}
                      onChange={(models) =>
                        setAccessDraft({ ...policy, models })
                      }
                      placeholder={t('Select allowed models')}
                      disabled={saving || deleting}
                      maxVisibleChips={5}
                    />
                  </div>
                )}
              </div>
            </>
          )}
        </div>
        <SheetFooter className={sideDrawerFooterClassName()}>
          {current && (
            <Button
              variant='ghost'
              className='text-destructive me-auto'
              disabled={saving || count > 0 || current === 'default'}
              title={
                count
                  ? t('Move all users out of this group before deleting it.')
                  : t('Delete group')
              }
              onClick={() => setDeleting(true)}
            >
              <Trash2 />
              {t('Delete group')}
            </Button>
          )}
          <Button
            variant='outline'
            disabled={saving}
            onClick={() => (deleting ? setDeleting(false) : onClose())}
          >
            {t('Cancel')}
          </Button>
          <Button
            variant={deleting ? 'destructive' : 'default'}
            disabled={
              !data ||
              saving ||
              (!current && (!newName || names.includes(newName)))
            }
            onClick={() => data && save(data)}
          >
            {deleting ? t('Confirm delete') : saveLabel}
          </Button>
        </SheetFooter>
      </SheetContent>
    </Sheet>
  )
}
