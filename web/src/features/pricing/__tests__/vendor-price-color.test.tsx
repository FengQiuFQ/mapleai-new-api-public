import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it, vi } from 'vitest'

import { ModelSquare } from '../components/model-square'
import { PricingTable } from '../components/pricing-table'
import type { PricingModel } from '../types'

vi.mock('@tanstack/react-router', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@tanstack/react-router')>()),
  useSearch: () => ({}),
}))
vi.mock('../components/model-details', () => ({
  ModelDetailsDrawer: () => null,
}))
vi.mock('../hooks/use-pricing-data', () => ({
  usePricingData: () => ({
    models,
    vendors: [
      { id: 1, name: 'OpenAI' },
      { id: 2, name: 'Anthropic' },
      { id: 3, name: 'Custom provider' },
    ],
    groupRatio: {},
    usableGroup: {},
    endpointMap: {},
    autoGroups: [],
    isLoading: false,
    error: null,
    refetch: vi.fn(),
    priceRate: 1,
    usdExchangeRate: 1,
  }),
}))

const models: PricingModel[] = ['OpenAI', 'Anthropic', 'Custom provider'].map(
  (vendor_name, index) => ({
    id: index + 1,
    model_name: `fixture-${vendor_name}`,
    vendor_name,
    quota_type: 0,
    model_ratio: 1,
    completion_ratio: 2,
    enable_groups: ['default'],
  })
)

afterEach(() => document.documentElement.classList.remove('dark'))

function paidAccent(): string {
  const table = screen.getByRole('table').closest<HTMLElement>('.pricing-table')
  expect(table).not.toBeNull()
  return table?.style.getPropertyValue('--pricing-paid-accent') ?? ''
}

it('changes the paid-price accent when the user selects another vendor', async () => {
  const user = userEvent.setup()
  render(<ModelSquare />)
  const tabs = within(screen.getByRole('tablist', { name: 'Vendors' }))

  await user.click(tabs.getByRole('tab', { name: 'OpenAI' }))
  expect(paidAccent()).toBe('#22c55e')
  expect(screen.getByText('fixture-OpenAI')).toBeVisible()
  const paid = screen.getByRole('columnheader', { name: /Price you pay/ })
  const list = screen.getByRole('columnheader', { name: /List price/ })
  expect(paid).toHaveClass('pricing-paid-column')
  expect(list).not.toHaveClass('pricing-paid-column')

  await user.click(tabs.getByRole('tab', { name: 'Anthropic' }))
  expect(paidAccent()).toBe('#f97316')
  expect(screen.getByText('fixture-Anthropic')).toBeVisible()
  expect(screen.queryByText('fixture-OpenAI')).not.toBeInTheDocument()

  await user.click(tabs.getByRole('tab', { name: 'All' }))
  expect(paidAccent()).toBe('var(--primary)')
})

it.each(['light', 'dark'])(
  'uses the active brand token for an unknown vendor in the %s theme',
  async (theme) => {
    document.documentElement.classList.toggle('dark', theme === 'dark')
    const user = userEvent.setup()
    render(<ModelSquare />)
    expect(paidAccent()).toBe('var(--primary)')

    await user.click(
      screen.getByRole('tab', { name: 'Custom provider' })
    )
    expect(paidAccent()).toBe('var(--primary)')
    expect(screen.getByText('fixture-Custom provider')).toBeVisible()
  }
)

it('keeps the brand fallback when no vendor or model options are available', () => {
  render(
    <PricingTable
      models={[]}
      emptyContent='No models available'
      onModelClick={() => undefined}
    />
  )
  expect(screen.getByText('No models available')).toBeVisible()
  expect(paidAccent()).toBe('var(--primary)')
})
