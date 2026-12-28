import { describe, expect, it, vi, beforeEach } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { defineComponent } from 'vue'
import AccountsView from '../AccountsView.vue'

const { listAccounts, listProxies, listGroups, getBatchTodayStats, getBatchUsage } = vi.hoisted(() => ({
  listAccounts: vi.fn(),
  listProxies: vi.fn(),
  listGroups: vi.fn(),
  getBatchTodayStats: vi.fn(),
  getBatchUsage: vi.fn()
}))

vi.mock('vue-i18n', async (importOriginal) => {
  const actual = await importOriginal<typeof import('vue-i18n')>()
  return {
    ...actual,
    useI18n: () => ({ t: (key: string) => key, locale: { value: 'en' } })
  }
})

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    showError: vi.fn(),
    showSuccess: vi.fn(),
    showInfo: vi.fn(),
    showWarning: vi.fn(),
    athenaConsoleAdd: true,
    athenaConsoleReauth: true
  })
}))

vi.mock('@/stores/auth', () => ({
  useAuthStore: () => ({ isAdmin: true, user: { id: 1, role: 'admin' } })
}))

vi.mock('@/api/admin', () => ({
  adminAPI: {
    accounts: {
      list: listAccounts,
      listWithEtag: vi.fn(),
      getBatchTodayStats,
      getBatchUsage,
      getById: vi.fn(),
      getUpstreamBillingProbeSettings: vi.fn().mockResolvedValue({ enabled: false })
    },
    proxies: { getAll: listProxies },
    groups: { getAll: listGroups },
    settings: { get: vi.fn().mockResolvedValue({}) }
  }
}))

vi.mock('@/composables/useStepUp', () => ({
  useStepUp: () => ({ run: (fn: () => unknown) => fn() }),
  isStepUpBlocked: () => false,
  isStepUpCancelled: () => false,
  stepUpBlockReason: () => ''
}))

const PassThrough = defineComponent({ template: '<div><slot /><slot name="filters" /><slot name="table" /><slot name="pagination" /><slot name="beforeCreate" /><slot name="after" /></div>' })

const DataTableStub = defineComponent({
  name: 'DataTable',
  props: {
    data: { type: Array, default: () => [] },
    columns: { type: Array, default: () => [] },
    loading: { type: Boolean, default: false }
  },
  template: `
    <div data-testid="datatable-stub">
      <div v-for="row in data" :key="row.id" class="stub-row" :data-row-id="row.id">
        <slot name="cell-name" :row="row" :value="row.name" />
        <slot name="cell-platform_type" :row="row" />
      </div>
    </div>
  `
})

const PlatformTypeBadgeStub = defineComponent({
  name: 'PlatformTypeBadge',
  props: { platform: String, type: String, planType: String },
  template: '<span data-testid="platform-plan-type">{{ planType }}</span>'
})

const mockAccounts = [
  {
    id: 47,
    name: 'a8 · archit@tryopencomputer.com',
    platform: 'openai',
    type: 'oauth',
    concurrency: 5,
    status: 'active',
    schedulable: true,
    group_ids: [34],
    extra: { email: 'archit@tryopencomputer.com', athena_pool: 'paid', athena_plan: 'plus', athena_slot: 'a8' }
  },
  {
    id: 62,
    name: 'a21 · archit@tryopencomputer.com',
    platform: 'openai',
    type: 'oauth',
    concurrency: 5,
    status: 'active',
    schedulable: true,
    group_ids: [34],
    extra: { email: 'archit@tryopencomputer.com', athena_pool: 'paid', athena_plan: 'team', athena_slot: 'a21' }
  },
  {
    id: 49,
    name: 'a10 · sankalpkrish7567@gmail.com',
    platform: 'openai',
    type: 'oauth',
    concurrency: 5,
    status: 'error',
    schedulable: false,
    group_ids: [34],
    extra: { email: 'sankalpkrish7567@gmail.com', athena_pool: 'paid', athena_plan: 'plus', athena_slot: 'a10' }
  },
  {
    id: 39,
    name: 'a0 · openslides.ai@gmail.com',
    platform: 'openai',
    type: 'oauth',
    concurrency: 1,
    status: 'error',
    schedulable: false,
    group_ids: [35],
    extra: { email: 'openslides.ai@gmail.com', athena_pool: 'free', athena_plan: 'free', athena_slot: 'a0' }
  },
  {
    id: 41,
    name: 'a2 · hello@coleadsedgeworks.com',
    platform: 'openai',
    type: 'oauth',
    concurrency: 1,
    status: 'active',
    schedulable: true,
    group_ids: [35],
    extra: { email: 'hello@coleadsedgeworks.com', athena_pool: 'free', athena_plan: 'free', athena_slot: 'a2' }
  }
]

const mountView = async (items = mockAccounts) => {
  listAccounts.mockResolvedValue({ items, total: items.length, page: 1, page_size: 50, pages: 1 })
  listProxies.mockResolvedValue([])
  listGroups.mockResolvedValue([
    { id: 34, name: 'Athena Plus Pool', platform: 'openai', status: 'active' },
    { id: 35, name: 'Athena Free & Go Pool', platform: 'openai', status: 'active' }
  ])
  getBatchTodayStats.mockResolvedValue({ stats: {} })
  getBatchUsage.mockResolvedValue({ usage: {}, errors: {} })

  const wrapper = mount(AccountsView, {
    global: {
      stubs: {
        AppLayout: PassThrough,
        TablePageLayout: PassThrough,
        DataTable: DataTableStub,
        PlatformTypeBadge: PlatformTypeBadgeStub,
        AccountTableFilters: true,
        AccountTableActions: PassThrough,
        AccountBulkActionsBar: defineComponent({
          name: 'AccountBulkActionsBar',
          emits: ['edit-filtered'],
          template: '<button data-testid="trigger-edit-filtered" @click="$emit(\'edit-filtered\')">Update</button>'
        }),
        BulkEditAccountModal: defineComponent({
          name: 'BulkEditAccountModal',
          props: { show: Boolean, target: Object },
          template: '<div v-if="show" data-testid="bulk-edit-target">{{ JSON.stringify(target) }}</div>'
        }),
        Pagination: true,
        AthenaAddAccountModal: true,
        ChatGPTConnections: true,
        CreateAccountModal: true,
        EditAccountModal: true,
        ReAuthAccountModal: true,
        AccountTestModal: true,
        AccountStatsModal: true,
        ScheduledTestsPanel: true,
        AccountActionMenu: true,
        SyncFromCrsModal: true,
        ImportDataModal: true,
        TempUnschedStatusModal: true,
        ConfirmDialog: true,
        ErrorPassthroughRulesModal: true,
        TLSFingerprintProfilesModal: true,
        TotpStepUpDialog: true,
        HelpTooltip: true,
        Checkbox: true,
        Icon: true,
        AccountStatusIndicator: true,
        AccountUsageCell: true,
        AccountPriorityCell: true,
        AccountTodayStatsCell: true,
        AccountGroupsCell: true,
        AccountCapacityCell: true,
        UpstreamBillingRateCell: true
      }
    }
  })

  await flushPromises()
  return wrapper
}

describe('AccountsView Paid/Free/All pool tabs and plan badges', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    localStorage.clear()
  })

  it('defaults to Paid Accounts tab with accurate counts and shows Plus vs Team badges', async () => {
    const wrapper = await mountView()

    expect(wrapper.find('[data-testid="account-pool-tabs"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="pool-tab-paid"]').text()).toContain('Paid Accounts')
    expect(wrapper.find('[data-testid="pool-tab-paid"]').text()).toContain('3')
    expect(wrapper.find('[data-testid="pool-tab-paid"]').text()).toContain('2 active')
    expect(wrapper.find('[data-testid="pool-tab-free"]').text()).toContain('Free Accounts')
    expect(wrapper.find('[data-testid="pool-tab-free"]').text()).toContain('2')
    expect(wrapper.find('[data-testid="pool-tab-free"]').text()).toContain('1 active')

    const rows = wrapper.findAll('.stub-row')
    expect(rows.map(r => r.attributes('data-row-id'))).toEqual(['47', '62', '49'])

    const badges = wrapper.findAll('[data-testid="athena-plan-badge"]').map(b => b.text())
    expect(badges).toEqual(['Plus', 'Team', 'Plus'])

    const platformPlanTypes = wrapper.findAll('[data-testid="platform-plan-type"]').map(b => b.text())
    expect(platformPlanTypes).toEqual(['plus', 'team', 'plus'])
  })

  it('switches cleanly between Free Accounts and All tabs', async () => {
    const wrapper = await mountView()

    await wrapper.find('[data-testid="pool-tab-free"]').trigger('click')
    expect(wrapper.findAll('.stub-row').map(r => r.attributes('data-row-id'))).toEqual(['39', '41'])
    expect(wrapper.findAll('[data-testid="athena-plan-badge"]').map(b => b.text())).toEqual(['Free', 'Free'])

    await wrapper.find('[data-testid="pool-tab-all"]').trigger('click')
    expect(wrapper.findAll('.stub-row').map(r => r.attributes('data-row-id'))).toEqual(['47', '62', '49', '39', '41'])
  })

  it('shows a 1-click cross-tab switch hint when filtered results only exist in the other pool', async () => {
    const freeOnly = mockAccounts.filter(a => a.extra.athena_pool === 'free')
    const wrapper = await mountView(freeOnly)

    expect(wrapper.findAll('.stub-row')).toHaveLength(0)
    const hint = wrapper.find('[data-testid="pool-tab-cross-hint"]')
    expect(hint.exists()).toBe(true)
    expect(hint.text()).toContain('2 matching accounts found in Free Accounts')

    await wrapper.find('[data-testid="pool-tab-cross-switch"]').trigger('click')
    expect(wrapper.findAll('.stub-row').map(r => r.attributes('data-row-id'))).toEqual(['39', '41'])
  })

  it('scopes Update Accounts (edit-filtered) strictly to the active Paid or Free tab', async () => {
    const wrapper = await mountView()

    await wrapper.find('[data-testid="trigger-edit-filtered"]').trigger('click')
    await flushPromises()
    const paidTarget = JSON.parse(wrapper.find('[data-testid="bulk-edit-target"]').text())
    expect(paidTarget.mode).toBe('selected')
    expect(paidTarget.accountIds).toEqual([47, 62, 49])

    await wrapper.find('[data-testid="pool-tab-free"]').trigger('click')
    await wrapper.find('[data-testid="trigger-edit-filtered"]').trigger('click')
    await flushPromises()
    const freeTarget = JSON.parse(wrapper.find('[data-testid="bulk-edit-target"]').text())
    expect(freeTarget.mode).toBe('selected')
    expect(freeTarget.accountIds).toEqual([39, 41])
  })
})
