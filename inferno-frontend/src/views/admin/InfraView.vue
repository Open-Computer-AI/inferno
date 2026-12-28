<template>
  <AppLayout>
    <div class="mx-auto w-full max-w-[1440px] space-y-6 p-4 sm:p-6">
      <!-- Page header -->
      <div class="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 class="text-xl font-semibold tracking-tight text-gray-900 dark:text-white">
            Infrastructure &amp; Voice Fleet
          </h1>
          <p class="mt-0.5 text-xs text-gray-500 dark:text-dark-400">
            Live voice concurrency, OpenAI account pool, Agent 37 call boxes, AWS control plane, and Microsoft Azure shadow nodes.
          </p>
        </div>
        <button
          type="button"
          class="btn btn-secondary btn-sm"
          :disabled="loading"
          @click="loadCapacity"
        >
          {{ loading ? 'Refreshing...' : 'Refresh Telemetry' }}
        </button>
      </div>

      <!-- 1. Live Athena Voice Capacity & Fleet Command Bar (moved cleanly from Accounts) -->
      <AthenaCapacityBar @refreshed="loadCapacity" />

      <!-- 2. Agent 37 Call Boxes (Live Fleet Table) -->
      <section class="overflow-hidden rounded-xl border border-gray-200 bg-white shadow-sm dark:border-dark-700 dark:bg-dark-800/90">
        <div class="flex flex-wrap items-center justify-between gap-2 border-b border-gray-100 px-4 py-3 dark:border-dark-700">
          <div>
            <h2 class="text-sm font-semibold text-gray-900 dark:text-white">Agent 37 Voice Call Boxes</h2>
            <p class="text-xs text-gray-500 dark:text-dark-400">
              Live warm &amp; sleeping regional callboxes synced from the scaler (auto-burst up to {{ capacity?.fleet.max_burst_slots ?? 408 }} slots).
            </p>
          </div>
          <span class="rounded-full bg-gray-100 px-2.5 py-0.5 text-xs font-medium text-gray-700 dark:bg-dark-700 dark:text-dark-200">
            {{ allA37Boxes.length }} boxes · {{ runningA37Count }} warm
          </span>
        </div>
        <div class="overflow-x-auto">
          <table class="w-full text-left text-xs">
            <thead class="border-b border-gray-100 bg-gray-50/70 text-[11px] uppercase tracking-wider text-gray-500 dark:border-dark-700 dark:bg-dark-900/50 dark:text-dark-400">
              <tr>
                <th class="px-4 py-2.5">Box Name</th>
                <th class="px-4 py-2.5">Region</th>
                <th class="px-4 py-2.5">State</th>
                <th class="px-4 py-2.5">Live / Cap Slots</th>
                <th class="px-4 py-2.5">Heartbeat</th>
                <th class="px-4 py-2.5">Role</th>
              </tr>
            </thead>
            <tbody class="divide-y divide-gray-100 dark:divide-dark-700/60">
              <tr v-if="allA37Boxes.length === 0">
                <td colspan="6" class="px-4 py-6 text-center text-gray-500 dark:text-dark-400">
                  {{ loading ? 'Loading live fleet...' : 'No Agent 37 boxes reported by scaler.' }}
                </td>
              </tr>
              <tr
                v-for="b in allA37Boxes"
                :key="`${b.region}-${b.name}`"
                class="hover:bg-gray-50/60 dark:hover:bg-dark-700/30"
              >
                <td class="px-4 py-2.5 font-mono font-medium text-gray-900 dark:text-white">{{ b.name }}</td>
                <td class="px-4 py-2.5 text-gray-600 dark:text-dark-300">
                  {{ b.region === 'a37-in' ? 'India (Mumbai)' : b.region === 'a37-us' ? 'US (Ashburn)' : b.region }}
                </td>
                <td class="px-4 py-2.5">
                  <span
                    class="inline-flex items-center gap-1.5 rounded-full px-2 py-0.5 text-[11px] font-medium"
                    :class="b.state === 'RUNNING' ? 'bg-emerald-100 text-emerald-800 dark:bg-emerald-900/40 dark:text-emerald-300' : 'bg-gray-100 text-gray-600 dark:bg-dark-700 dark:text-dark-300'"
                  >
                    <span class="h-1.5 w-1.5 rounded-full" :class="b.state === 'RUNNING' ? 'bg-emerald-500' : 'bg-gray-400'" />
                    {{ b.state === 'RUNNING' ? 'Warm' : 'Sleeping' }}
                  </span>
                </td>
                <td class="px-4 py-2.5 font-mono tabular-nums text-gray-800 dark:text-dark-200">
                  {{ b.live }} / {{ b.cap }}
                </td>
                <td class="px-4 py-2.5 text-gray-600 dark:text-dark-300">
                  {{ b.state === 'RUNNING' ? (b.heartbeat ? 'Healthy' : 'Stale') : 'Asleep' }}
                </td>
                <td class="px-4 py-2.5 text-gray-500 dark:text-dark-400">
                  {{ b.region === 'a37-in' ? 'India PSTN + Browser Voice Worker' : 'US PSTN + Browser Voice Worker' }}
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </section>

      <!-- 3. Microsoft Azure Infrastructure (Shadow & Migration Target) -->
      <section class="overflow-hidden rounded-xl border border-sky-200/80 bg-white shadow-sm dark:border-sky-800/50 dark:bg-dark-800/90">
        <div class="flex flex-wrap items-center justify-between gap-2 border-b border-gray-100 px-4 py-3 dark:border-dark-700">
          <div>
            <h2 class="text-sm font-semibold text-gray-900 dark:text-white">
              Microsoft Azure Infrastructure (Shadow &amp; Migration)
            </h2>
            <p class="text-xs text-gray-500 dark:text-dark-400">
              Co-located on Microsoft AS8075 backbone directly beside OpenAI Voice Relays (0.33 ms US / 0.42 ms India RTT).
            </p>
          </div>
          <span class="rounded-full bg-sky-100 px-2.5 py-0.5 text-xs font-medium text-sky-800 dark:bg-sky-900/40 dark:text-sky-300">
            Startups Credits: ₹464,237.15 ($0/mo cash)
          </span>
        </div>
        <div class="overflow-x-auto">
          <table class="w-full text-left text-xs">
            <thead class="border-b border-gray-100 bg-gray-50/70 text-[11px] uppercase tracking-wider text-gray-500 dark:border-dark-700 dark:bg-dark-900/50 dark:text-dark-400">
              <tr>
                <th class="px-4 py-2.5">Resource</th>
                <th class="px-4 py-2.5">Region</th>
                <th class="px-4 py-2.5">SKU / Specs</th>
                <th class="px-4 py-2.5">Public IP / State</th>
                <th class="px-4 py-2.5">Measured OpenAI Relay RTT</th>
                <th class="px-4 py-2.5 text-right">Est. Monthly (Gross)</th>
              </tr>
            </thead>
            <tbody class="divide-y divide-gray-100 dark:divide-dark-700/60">
              <tr v-for="row in azureNodes" :key="row.name" class="hover:bg-gray-50/60 dark:hover:bg-dark-700/30">
                <td class="px-4 py-2.5 font-mono font-medium text-gray-900 dark:text-white">{{ row.name }}</td>
                <td class="px-4 py-2.5 text-gray-600 dark:text-dark-300">{{ row.region }}</td>
                <td class="px-4 py-2.5 font-mono text-gray-700 dark:text-dark-200">{{ row.sku }}</td>
                <td class="px-4 py-2.5 font-mono text-gray-600 dark:text-dark-300">{{ row.endpoint }}</td>
                <td class="px-4 py-2.5 font-mono font-medium text-emerald-700 dark:text-emerald-400">{{ row.rtt }}</td>
                <td class="px-4 py-2.5 text-right font-mono tabular-nums text-gray-800 dark:text-dark-200">{{ row.cost }}</td>
              </tr>
            </tbody>
          </table>
        </div>
      </section>

      <!-- 4. AWS Production Infrastructure (Current Baseline - Untouched) -->
      <section class="overflow-hidden rounded-xl border border-gray-200 bg-white shadow-sm dark:border-dark-700 dark:bg-dark-800/90">
        <div class="flex flex-wrap items-center justify-between gap-2 border-b border-gray-100 px-4 py-3 dark:border-dark-700">
          <div>
            <h2 class="text-sm font-semibold text-gray-900 dark:text-white">AWS Production Infrastructure</h2>
            <p class="text-xs text-gray-500 dark:text-dark-400">
              Active baseline control plane, Mumbai LiveKit SIP edge, Inferno gateway, and Lightsail CRM (kept live until Azure cutover).
            </p>
          </div>
          <span class="rounded-full bg-amber-100 px-2.5 py-0.5 text-xs font-medium text-amber-800 dark:bg-amber-900/40 dark:text-amber-300">
            ~$154/mo steady-state gross
          </span>
        </div>
        <div class="overflow-x-auto">
          <table class="w-full text-left text-xs">
            <thead class="border-b border-gray-100 bg-gray-50/70 text-[11px] uppercase tracking-wider text-gray-500 dark:border-dark-700 dark:bg-dark-900/50 dark:text-dark-400">
              <tr>
                <th class="px-4 py-2.5">Instance</th>
                <th class="px-4 py-2.5">Region</th>
                <th class="px-4 py-2.5">Type</th>
                <th class="px-4 py-2.5">Public IP</th>
                <th class="px-4 py-2.5">Role</th>
                <th class="px-4 py-2.5 text-right">Est. Monthly</th>
              </tr>
            </thead>
            <tbody class="divide-y divide-gray-100 dark:divide-dark-700/60">
              <tr v-for="row in awsNodes" :key="row.name" class="hover:bg-gray-50/60 dark:hover:bg-dark-700/30">
                <td class="px-4 py-2.5 font-mono font-medium text-gray-900 dark:text-white">{{ row.name }}</td>
                <td class="px-4 py-2.5 text-gray-600 dark:text-dark-300">{{ row.region }}</td>
                <td class="px-4 py-2.5 font-mono text-gray-700 dark:text-dark-200">{{ row.type }}</td>
                <td class="px-4 py-2.5 font-mono text-gray-600 dark:text-dark-300">{{ row.ip }}</td>
                <td class="px-4 py-2.5 text-gray-600 dark:text-dark-300">{{ row.role }}</td>
                <td class="px-4 py-2.5 text-right font-mono tabular-nums text-gray-800 dark:text-dark-200">{{ row.cost }}</td>
              </tr>
            </tbody>
          </table>
        </div>
      </section>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { ref, computed, onMounted, onUnmounted } from 'vue'
import AppLayout from '@/components/layout/AppLayout.vue'
import AthenaCapacityBar from '@/components/admin/account/AthenaCapacityBar.vue'
import { getAthenaCapacity, type AthenaCapacityResponse, type AthenaBoxStatus } from '@/api/admin/accounts'

const loading = ref(false)
const capacity = ref<AthenaCapacityResponse | null>(null)
let timer: ReturnType<typeof setInterval> | null = null

const allA37Boxes = computed(() => {
  const regs = capacity.value?.fleet.regions ?? {}
  const list: Array<AthenaBoxStatus & { region: string }> = []
  for (const reg of Object.values(regs)) {
    for (const b of reg.boxes) {
      list.push({ ...b, region: reg.region })
    }
  }
  return list.sort((a, b) => a.region.localeCompare(b.region) || a.name.localeCompare(b.name))
})

const runningA37Count = computed(() => allA37Boxes.value.filter((b) => b.state === 'RUNNING').length)

const azureNodes = [
  {
    name: 'az-shadow-us',
    region: 'East US 2 (Virginia)',
    sku: 'Standard_D2pls_v7 (Cobalt 200 ARM64 Spot)',
    endpoint: '52.247.6.232 · Running',
    rtt: '0.33 ms min / 0.74 ms avg (172.203.39.49)',
    cost: '$8.36/mo (Spot)'
  },
  {
    name: 'az-shadow-in',
    region: 'Central India (Pune)',
    sku: 'Standard_D2pls_v5 (ARM64 Spot)',
    endpoint: '20.235.96.211 · Running',
    rtt: '0.42 ms min / 0.46 ms avg (13.71.25.29)',
    cost: '$5.50/mo (Spot)'
  },
  {
    name: 'azmain-os-20261202',
    region: 'East US',
    sku: 'Managed OS Snapshot (Standard LRS)',
    endpoint: 'rg-azure-athena-hold · Available',
    rtt: '—',
    cost: '~$1.50/mo'
  }
]

const awsNodes = [
  {
    name: 'athena-main-aws2',
    region: 'us-east-1',
    type: 't4g.large (2 vCPU / 8 GB)',
    ip: '184.72.156.238',
    role: 'Main API, Next.js UI, Postgres, Redis, MinIO, Token Authority',
    cost: '~$55/mo'
  },
  {
    name: 'athena-lk-sfu-in',
    region: 'ap-south-1 (Mumbai)',
    type: 'c7g.large (2 vCPU / 4 GB)',
    ip: '13.232.181.65',
    role: 'Mumbai LiveKit SFU + livekit-sip-fir2 (Plivo & Exotel)',
    cost: '~$54/mo'
  },
  {
    name: 'inferno-stage-aws-oc464',
    region: 'us-east-1',
    type: 't4g.small (2 vCPU / 2 GB)',
    ip: '13.220.136.21',
    role: 'Inferno Console & Account Sync',
    cost: '~$14/mo'
  },
  {
    name: 'athena-crm-rehearsal',
    region: 'ap-south-1',
    type: 'Lightsail medium_3_1',
    ip: '13.234.94.139',
    role: 'Athena CRM',
    cost: '~$22/mo'
  }
]

async function loadCapacity() {
  loading.value = true
  try {
    capacity.value = await getAthenaCapacity()
  } catch {
    // keep prior snapshot
  } finally {
    loading.value = false
  }
}

onMounted(() => {
  void loadCapacity()
  timer = setInterval(loadCapacity, 20000)
})

onUnmounted(() => {
  if (timer) clearInterval(timer)
})
</script>
