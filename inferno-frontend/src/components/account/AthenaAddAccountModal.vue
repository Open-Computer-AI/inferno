<template>
  <BaseDialog
    :show="show"
    :title="reauth ? t('admin.accounts.athenaAdd.reauthTitle', { name: suggested }) : t('admin.accounts.athenaAdd.title')"
    width="normal"
    @close="close"
  >
    <div class="space-y-4" data-testid="athena-add">
      <p class="text-sm text-gray-500 dark:text-gray-400">
        {{ reauth ? t('admin.accounts.athenaAdd.reauthIntro') : t('admin.accounts.athenaAdd.intro') }}
      </p>

      <div v-if="!status" class="space-y-2">
        <label class="input-label" for="athena-add-name">{{ t('admin.accounts.athenaAdd.name') }}</label>
        <input id="athena-add-name" v-model.trim="name" class="input" data-testid="athena-add-name" :readonly="reauth" />
        <p v-if="error" class="text-sm text-red-600" data-testid="athena-add-error">{{ error }}</p>
      </div>

      <div v-else class="space-y-3" data-testid="athena-add-status">
        <p v-if="status.state === 'starting'">{{ t('admin.accounts.athenaAdd.starting') }}</p>
        <template v-else-if="status.state === 'waiting_for_sign_in'">
          <p>{{ reauth ? t('admin.accounts.athenaAdd.reauthOpen') : t('admin.accounts.athenaAdd.open') }}</p>
          <a
            :href="status.verification_url"
            target="_blank"
            rel="noopener noreferrer"
            class="break-all text-primary-600 underline"
            data-testid="athena-add-link"
            >{{ status.verification_url }}</a
          >
          <p class="font-mono text-2xl tracking-widest" data-testid="athena-add-code">{{ status.user_code }}</p>
          <p class="text-xs text-gray-500">{{ t('admin.accounts.athenaAdd.expires') }}</p>
        </template>
        <p v-else-if="status.state === 'added'" class="text-green-600">
          {{ reauth ? t('admin.accounts.athenaAdd.reauthDone') : t('admin.accounts.athenaAdd.added') }}
        </p>
        <p v-else-if="status.state === 'expired'" class="text-amber-600">{{ t('admin.accounts.athenaAdd.expired') }}</p>
        <p v-else class="text-red-600">{{ t('admin.accounts.athenaAdd.failed') }}</p>
        <p v-if="error" class="text-sm text-red-600" data-testid="athena-add-error">{{ error }}</p>
      </div>
    </div>

    <template #footer>
      <div class="flex justify-end gap-2">
        <button class="btn btn-secondary" @click="close">{{ t('admin.accounts.athenaAdd.close') }}</button>
        <button
          v-if="!status || status.state === 'expired'"
          class="btn btn-primary"
          :disabled="busy || !validName"
          data-testid="athena-add-start"
          @click="start"
        >
          {{ t('admin.accounts.athenaAdd.start') }}
        </button>
      </div>
    </template>
  </BaseDialog>
  <TotpStepUpDialog :controller="stepUp" />
</template>

<script setup lang="ts">
// OC-482 item 2: add a voice account by device sign-in. The token service holds the sign-in (account_tool.py add through
// the console relay); this dialog only starts it, shows the link and one-time code, and polls until it ends.
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import type { AthenaAddStatus } from '@/api/admin/accounts'
import BaseDialog from '@/components/common/BaseDialog.vue'
import TotpStepUpDialog from '@/components/auth/TotpStepUpDialog.vue'
import { useStepUp, isStepUpBlocked, isStepUpCancelled, stepUpBlockReason } from '@/composables/useStepUp'

// OC-625: reauth = sign the EXISTING account `suggested` in again (name fixed); the old sign-in keeps serving until the
// new one succeeds, then the token service swaps it in.
const props = withDefaults(defineProps<{ show: boolean; suggested?: string; pollMs?: number; reauth?: boolean }>(), {
  suggested: '',
  pollMs: 3000,
  reauth: false
})
const emit = defineEmits<{ close: []; added: [name: string] }>()
const { t } = useI18n()
const stepUp = useStepUp() // the start route sits behind step-up (TOTP), like every other sensitive admin action

const name = ref('')
const status = ref<AthenaAddStatus | null>(null)
const error = ref('')
const busy = ref(false)
let timer: ReturnType<typeof setTimeout> | undefined

const validName = computed(() => /^a\d{1,3}$/.test(name.value))
const finished = (s: AthenaAddStatus['state']) => s === 'added' || s === 'expired' || s === 'failed'

function stop() {
  if (timer !== undefined) clearTimeout(timer)
  timer = undefined
}

function message(e: unknown): string {
  const r = e as { response?: { data?: { message?: string } }; message?: string }
  return r?.response?.data?.message || r?.message || String(e)
}

async function poll() {
  stop()
  if (!status.value || finished(status.value.state)) return
  try {
    status.value = await adminAPI.accounts.athenaAddStatus(status.value.name)
    error.value = ''
  } catch (e) {
    error.value = message(e)
    // 404 = the relay no longer knows this add (it restarted): permanent, so stop. Anything else is a blip: keep polling.
    if ((e as { response?: { status?: number } })?.response?.status === 404 && status.value)
      status.value = { ...status.value, state: 'failed' }
  }
  if (status.value && status.value.state === 'added') emit('added', status.value.name)
  if (status.value && !finished(status.value.state)) timer = setTimeout(poll, props.pollMs)
}

async function start() {
  if (!validName.value || busy.value) return
  busy.value = true
  error.value = ''
  try {
    status.value = await stepUp.run(() =>
      props.reauth ? adminAPI.accounts.athenaAddStart(name.value, true) : adminAPI.accounts.athenaAddStart(name.value)
    )
    timer = setTimeout(poll, props.pollMs)
  } catch (e) {
    status.value = null
    if (isStepUpCancelled(e)) error.value = ''
    else if (isStepUpBlocked(e))
      error.value =
        stepUpBlockReason(e) === 'STEP_UP_ADMIN_API_KEY_FORBIDDEN' ? t('stepUp.adminApiKeyForbidden') : t('stepUp.notEnabled')
    else error.value = message(e)
  } finally {
    busy.value = false
  }
}

function close() {
  stop()
  emit('close')
}

watch(
  () => props.show,
  (open) => {
    if (open) {
      name.value = props.suggested
      status.value = null
      error.value = ''
    } else {
      stop()
    }
  },
  { immediate: true }
)
onBeforeUnmount(stop)
</script>
