<template>
  <section
    v-if="visible && (capacity || loading)"
    class="mb-4 rounded-xl border border-gray-200 bg-white p-4 shadow-sm dark:border-dark-700 dark:bg-dark-800/90"
    data-testid="athena-capacity-bar"
  >
    <div class="flex flex-wrap items-center justify-between gap-2 pb-3 border-b border-gray-100 dark:border-dark-700/80">
      <div class="flex items-center gap-2.5">
        <span class="inline-flex h-2.5 w-2.5 rounded-full" :class="statusDotClass" />
        <h2 class="text-sm font-semibold text-gray-900 dark:text-white">
          Athena Voice Capacity &amp; Fleet
        </h2>
        <span
          v-if="capacity"
          class="rounded-full px-2 py-0.5 text-[11px] font-medium"
          :class="statusBadgeClass"
        >
          {{ statusLabel }}
        </span>
      </div>
      <div class="flex flex-wrap items-center gap-2">
        <button
          v-if="staleCount > 0"
          type="button"
          class="btn btn-secondary btn-sm text-amber-700 dark:text-amber-300 border-amber-300 dark:border-amber-700/60"
          :disabled="healing"
          @click="handleHealStale"
        >
          {{ healing ? 'Healing...' : `Heal ${staleCount} Stale Box${staleCount > 1 ? 'es' : ''}` }}
        </button>
        <button
          type="button"
          class="btn btn-secondary btn-sm"
          :disabled="bulkResetting || eligibleResetCount === 0"
          :title="eligibleResetCount > 0 ? `Redeem 1 banked reset on ${eligibleResetCount} low/rate-limited account(s)` : 'All active accounts have healthy weekly quota'"
          @click="showBulkResetConfirm = true"
        >
          {{ bulkResetting ? 'Resetting...' : `Reset Low Accounts (${eligibleResetCount})` }}
        </button>
        <button
          type="button"
          class="btn btn-secondary btn-sm"
          :disabled="refreshing"
          @click="handleRefreshNow"
        >
          {{ refreshing ? 'Polling OpenAI...' : 'Refresh Live Usage' }}
        </button>
      </div>
    </div>

    <div v-if="capacity" class="mt-3 grid grid-cols-1 gap-3 md:grid-cols-3">
      <!-- 1. Effective Voice Capacity -->
      <div class="rounded-lg border border-gray-100 bg-gray-50/70 p-3 dark:border-dark-700 dark:bg-dark-900/50">
        <div class="flex items-center justify-between text-xs text-gray-500 dark:text-gray-400">
          <span>Effective Concurrent Capacity</span>
          <span class="font-medium text-gray-700 dark:text-gray-300">{{ capacity.effective.headroom_pct }}% free</span>
        </div>
        <div class="mt-1 flex items-baseline gap-2">
          <span class="text-2xl font-semibold tabular-nums text-gray-900 dark:text-white">
            {{ capacity.effective.live_calls }}
          </span>
          <span class="text-sm text-gray-500 dark:text-gray-400">
            / {{ capacity.effective.effective_concurrent_cap }} live slots
          </span>
        </div>
        <div class="mt-1.5 text-xs text-gray-600 dark:text-gray-300">
          {{ capacity.fleet.warm_call_slots }} instant warm box slots · burst up to {{ capacity.fleet.max_burst_slots }}
        </div>
      </div>

      <!-- 2. Paid GPT Account Pool -->
      <div class="rounded-lg border border-gray-100 bg-gray-50/70 p-3 dark:border-dark-700 dark:bg-dark-900/50">
        <div class="flex items-center justify-between text-xs text-gray-500 dark:text-gray-400">
          <span>Paid GPT Voice Pool</span>
          <span>Free (Mini): {{ capacity.accounts.free_in_pool }}/{{ capacity.accounts.free_total }}</span>
        </div>
        <div class="mt-1 flex items-baseline gap-2">
          <span class="text-2xl font-semibold tabular-nums text-gray-900 dark:text-white">
            {{ capacity.accounts.paid_in_rotation }}/{{ capacity.accounts.paid_total }}
          </span>
          <span class="text-sm text-gray-500 dark:text-gray-400">active</span>
          <span class="ml-auto text-xs font-medium text-emerald-700 dark:text-emerald-400">
            {{ capacity.accounts.banked_resets_paid }} banked resets
          </span>
        </div>
        <div class="mt-1.5 flex flex-wrap items-center gap-2 text-xs text-gray-600 dark:text-gray-300">
          <span v-if="capacity.accounts.avg_weekly_left_pct !== null">
            Avg weekly left: <strong>{{ capacity.accounts.avg_weekly_left_pct }}%</strong>
          </span>
          <span
            v-if="capacity.accounts.needs_sign_in.length > 0"
            class="rounded bg-red-100 px-1.5 py-0.5 text-[11px] font-medium text-red-700 dark:bg-red-900/40 dark:text-red-300"
          >
            {{ capacity.accounts.needs_sign_in.length }} need sign-in ({{ capacity.accounts.needs_sign_in.map(x => x.name).join(', ') }})
          </span>
        </div>
      </div>

      <!-- 3. Live US & India Box Fleet -->
      <div class="rounded-lg border border-gray-100 bg-gray-50/70 p-3 dark:border-dark-700 dark:bg-dark-900/50">
        <div class="flex items-center justify-between text-xs text-gray-500 dark:text-gray-400">
          <span>US &amp; India Call Boxes</span>
          <span>Queued: {{ capacity.fleet.queued_calls }}</span>
        </div>
        <div class="mt-1.5 space-y-1.5">
          <div
            v-for="reg in regionList"
            :key="reg.region"
            class="flex items-center justify-between gap-2 text-xs"
          >
            <span class="font-medium text-gray-700 dark:text-gray-200 uppercase">
              {{ reg.region === 'a37-us' ? 'US (Ashburn)' : reg.region === 'a37-in' ? 'India (Mumbai)' : reg.region }}
            </span>
            <div class="flex flex-wrap items-center gap-1">
              <span
                v-for="b in reg.boxes"
                :key="b.name"
                class="rounded px-1.5 py-0.5 text-[10px] font-medium tabular-nums"
                :class="boxChipClass(b)"
                :title="`${b.name}: ${b.state} · live ${b.live}/${b.cap}`"
              >
                {{ b.name }}{{ b.state === 'RUNNING' && b.heartbeat ? ` (${b.live}/${b.cap})` : '' }}
              </span>
            </div>
          </div>
        </div>
      </div>
    </div>

    <div v-if="capacity?.effective.recommendation || feedback" class="mt-2.5 flex items-center justify-between gap-2 text-xs">
      <span class="text-gray-500 dark:text-gray-400">{{ capacity?.effective.recommendation }}</span>
      <span v-if="feedback" class="font-medium text-emerald-700 dark:text-emerald-400">{{ feedback }}</span>
    </div>

    <ConfirmDialog
      :show="showBulkResetConfirm"
      title="Reset Low / Rate-Limited Accounts"
      :message="bulkResetConfirmMessage"
      confirm-text="Redeem Banked Resets"
      cancel-text="Cancel"
      danger
      @confirm="handleBulkReset"
      @cancel="showBulkResetConfirm = false"
    />
  </section>
</template>

<script setup lang="ts">
import { ref, computed, onMounted, onUnmounted } from 'vue'
import {
  getAthenaCapacity,
  refreshAthenaAccounts,
  resetAthenaAccountsBulk,
  healAthenaStaleBoxes,
  type AthenaCapacityResponse,
  type AthenaBoxStatus
} from '@/api/admin/accounts'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'

const emit = defineEmits<{
  'refreshed': []
}>()

const visible = ref(true)
const loading = ref(false)
const refreshing = ref(false)
const bulkResetting = ref(false)
const healing = ref(false)
const showBulkResetConfirm = ref(false)
const capacity = ref<AthenaCapacityResponse | null>(null)
const feedback = ref<string | null>(null)
let timer: ReturnType<typeof setInterval> | null = null

const regionList = computed(() => {
  const regs = capacity.value?.fleet.regions ?? {}
  return Object.values(regs).sort((a, b) => a.region.localeCompare(b.region))
})

const staleCount = computed(() => capacity.value?.fleet.stale_boxes ?? 0)
const eligibleResetCount = computed(() => capacity.value?.accounts.eligible_bulk_reset.length ?? 0)

const bulkResetConfirmMessage = computed(() => {
  const list = capacity.value?.accounts.eligible_bulk_reset ?? []
  const names = list.map((a) => `${a.name} (${a.weekly_left_pct ?? '?'}% left, ${a.weekly_resets} resets)`).join(', ')
  return `This will redeem 1 banked weekly reset on ${list.length} account(s): ${names}. Continue?`
})

const statusDotClass = computed(() => {
  const b = capacity.value?.effective.bottleneck
  if (b === 'healthy') return 'bg-emerald-500'
  if (b === 'reauth_needed' || b === 'cold_boxes') return 'bg-red-500'
  return 'bg-amber-500'
})

const statusBadgeClass = computed(() => {
  const b = capacity.value?.effective.bottleneck
  if (b === 'healthy') return 'bg-emerald-100 text-emerald-800 dark:bg-emerald-900/40 dark:text-emerald-300'
  if (b === 'reauth_needed' || b === 'cold_boxes') return 'bg-red-100 text-red-800 dark:bg-red-900/40 dark:text-red-300'
  return 'bg-amber-100 text-amber-800 dark:bg-amber-900/40 dark:text-amber-300'
})

const statusLabel = computed(() => {
  switch (capacity.value?.effective.bottleneck) {
    case 'healthy': return 'Ready'
    case 'reauth_needed': return 'Re-auth Needed'
    case 'stale_box': return 'Stale Box Detected'
    case 'accounts': return 'Low Account Headroom'
    case 'cold_boxes': return 'Boxes Cold'
    default: return 'Checking'
  }
})

function boxChipClass(b: AthenaBoxStatus): string {
  if (b.state === 'STALE') return 'bg-amber-100 text-amber-800 dark:bg-amber-900/50 dark:text-amber-200'
  if (b.state === 'RUNNING' && b.heartbeat) return 'bg-emerald-100 text-emerald-800 dark:bg-emerald-900/50 dark:text-emerald-200'
  return 'bg-gray-200/80 text-gray-600 dark:bg-dark-700 dark:text-gray-400'
}

async function loadCapacity() {
  loading.value = true
  try {
    capacity.value = await getAthenaCapacity()
  } catch (err: any) {
    if (err?.response?.status === 404) {
      visible.value = false
    }
  } finally {
    loading.value = false
  }
}

async function handleRefreshNow() {
  refreshing.value = true
  feedback.value = null
  try {
    const res = await refreshAthenaAccounts()
    capacity.value = res.capacity
    feedback.value = `Polled ${res.polled} accounts live`
    emit('refreshed')
  } finally {
    refreshing.value = false
  }
}

async function handleBulkReset() {
  showBulkResetConfirm.value = false
  bulkResetting.value = true
  feedback.value = null
  try {
    const res = await resetAthenaAccountsBulk()
    feedback.value = `Reset ${res.reset_count}/${res.attempted} account(s)`
    await loadCapacity()
    emit('refreshed')
  } finally {
    bulkResetting.value = false
  }
}

async function handleHealStale() {
  healing.value = true
  feedback.value = null
  try {
    const res = await healAthenaStaleBoxes()
    feedback.value = `Slept ${res.count} stale box(es)`
    await loadCapacity()
  } finally {
    healing.value = false
  }
}

onMounted(() => {
  void loadCapacity()
  timer = setInterval(() => {
    if (visible.value) void loadCapacity()
  }, 20_000)
})

onUnmounted(() => {
  if (timer) clearInterval(timer)
})
</script>
