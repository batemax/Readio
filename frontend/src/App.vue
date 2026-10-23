<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watchEffect } from 'vue'
import { useI18n } from 'vue-i18n'
import { ApiError, api } from './api/client'
import type { Feed, FeedFormState, FeedSummary, Item, JobStatus, Source, SourceStatus } from './types'
import ConfirmDialog from './components/ConfirmDialog.vue'
import FeedForm from './components/FeedForm.vue'
import FeedPreview from './components/FeedPreview.vue'
import LanguageSwitcher from './components/LanguageSwitcher.vue'
import LoginView from './views/LoginView.vue'

type SessionState = 'loading' | 'anon' | 'auth'
type DialogKind = 'reset' | 'delete'

interface StashedForm {
  form: FeedFormState
  baseline: string
  selectedId: string | null
  creating: boolean
}

interface Banner {
  kind: 'info' | 'warning' | 'error' | 'success'
  text: string
}

interface ConfirmationState {
  open: boolean
  kind: DialogKind
  title: string
  message: string
  confirmLabel: string
  danger: boolean
}

const { t, locale } = useI18n()

const session = ref<SessionState>('loading')
const authError = ref('')
const loginLoading = ref(false)

const feeds = ref<FeedSummary[]>([])
const feedsCursor = ref<string | null>(null)
const feedsLoading = ref(false)

const selectedId = ref<string | null>(null)
const detail = ref<Feed | null>(null)
const detailLoading = ref(false)
const creating = ref(false)

const form = ref<FeedFormState>(emptyForm())
const baseline = ref(JSON.stringify(form.value))
const saving = ref(false)
const fieldErrors = ref<Record<string, string>>({})
const feedError = ref('')
const conflict = ref(false)
const stashed = ref<StashedForm | null>(null)

const items = ref<Item[]>([])
const itemsCursor = ref<string | null>(null)
const itemsGeneration = ref(0)
const snapshotReady = ref(false)
const itemsLoading = ref(false)

const toast = ref<{ message: string; kind: 'ok' | 'error' } | null>(null)
let toastTimer: ReturnType<typeof setTimeout> | undefined

const dialog = reactive<ConfirmationState>({
  open: false,
  kind: 'reset',
  title: '',
  message: '',
  confirmLabel: '',
  danger: false,
})

let pollTimer: ReturnType<typeof setTimeout> | undefined

const isDirty = computed(() => JSON.stringify(form.value) !== baseline.value)
const hasFeeds = computed(() => feeds.value.length > 0)

const currentJobLabel = computed(() => {
  if (!detail.value) return ''
  if (detail.value.active_job) return t(`status.job.${detail.value.active_job.status}`)
  if (detail.value.last_job_status) return t(`status.job.${detail.value.last_job_status}`)
  return t('common.never')
})

const banners = computed<Banner[]>(() => {
  const feed = detail.value
  if (!feed) return []
  const result: Banner[] = []
  if (feed.active_job) {
    result.push({
      kind: 'info',
      text: t('status.activeJob', {
        succeeded: feed.active_job.source_succeeded,
        total: feed.active_job.source_total,
        failed: feed.active_job.source_failed,
      }),
    })
  } else if (feed.last_job_status === 'partial') {
    result.push({ kind: 'warning', text: t('status.partial') })
  } else if (feed.last_job_status === 'failed') {
    result.push({
      kind: 'error',
      text: feed.snapshot_ready ? t('status.allFailedKeepOld') : t('status.allFailedNoSnapshot'),
    })
  }
  if (!feed.snapshot_ready && !feed.active_job && feed.last_job_status !== 'failed') {
    result.push({ kind: 'info', text: t('status.notReady') })
  }
  if (feed.snapshot_ready && feed.config_version > feed.published_config_version) {
    result.push({ kind: 'warning', text: t('status.savedAwaitingRefresh') })
  }
  if (feed.snapshot_ready && feed.item_count === 0) {
    result.push({ kind: 'info', text: t('status.emptySource') })
  }
  return result
})

function emptyForm(): FeedFormState {
  return { title: '', description: '', interval_minutes: 30, max_items: 500, sources: [] }
}

function formFromFeed(feed: Feed): FeedFormState {
  return {
    title: feed.title,
    description: feed.description,
    interval_minutes: feed.interval_minutes,
    max_items: feed.max_items,
    sources: feed.sources.map((source) => ({ id: source.id, url: source.url })),
  }
}

function setToast(message: string, kind: 'ok' | 'error' = 'ok'): void {
  toast.value = { message, kind }
  if (toastTimer) clearTimeout(toastTimer)
  toastTimer = setTimeout(() => {
    toast.value = null
  }, 4000)
}

function errorMessage(error: unknown): string {
  if (!(error instanceof ApiError)) return t('errors.generic')
  if (error.status === 0) return t('errors.network')
  if (error.status === 401) return t('errors.unauthorized')
  if (error.status === 404) return t('errors.notFound')
  if (error.status === 429) return t('errors.rateLimited')
  if (error.status === 409) return t('errors.conflict')
  if (error.status === 422) return t('errors.validation')
  return t('errors.generic')
}

function clone<T>(value: T): T {
  return JSON.parse(JSON.stringify(value)) as T
}

function handleUnauthorized(): void {
  if (session.value !== 'auth') return
  stashed.value = {
    form: clone(form.value),
    baseline: baseline.value,
    selectedId: selectedId.value,
    creating: creating.value,
  }
  session.value = 'anon'
  authError.value = t('errors.unauthorized')
  stopPolling()
}

function handleApiError(error: unknown, mode: 'save' | 'load' | 'action' = 'action'): void {
  if (error instanceof ApiError && error.status === 401) {
    handleUnauthorized()
    return
  }
  if (error instanceof ApiError && error.code === 'config_version_conflict') {
    conflict.value = true
    feedError.value = t('status.conflict')
    return
  }
  if (error instanceof ApiError && error.code === 'snapshot_changed') {
    setToast(t('errors.snapshotChanged'), 'error')
    if (selectedId.value) void loadItems(selectedId.value, true)
    return
  }
  if (error instanceof ApiError && error.status === 422 && Object.keys(error.fields).length > 0) {
    fieldErrors.value = error.fields
    feedError.value = t('errors.validation')
    return
  }
  const message = errorMessage(error)
  if (mode === 'save' || mode === 'load') feedError.value = message
  else setToast(message, 'error')
}

async function onMountedSession(): Promise<void> {
  try {
    await api.session()
    session.value = 'auth'
    await afterAuthenticated()
  } catch {
    session.value = 'anon'
  }
}

async function afterAuthenticated(): Promise<void> {
  authError.value = ''
  await loadFeeds(true)
  if (stashed.value) {
    const saved = stashed.value
    stashed.value = null
    form.value = saved.form
    baseline.value = saved.baseline
    creating.value = saved.creating
    selectedId.value = saved.selectedId
    if (saved.selectedId) {
      await loadDetail(saved.selectedId, false)
      await loadItems(saved.selectedId, true)
    } else {
      detail.value = null
    }
    return
  }
  if (feeds.value.length > 0 && !selectedId.value && !creating.value) {
    await selectFeed(feeds.value[0].id, true)
  }
}

async function login(password: string): Promise<void> {
  loginLoading.value = true
  authError.value = ''
  try {
    await api.login(password)
    session.value = 'auth'
    await afterAuthenticated()
  } catch (error) {
    if (error instanceof ApiError) {
      if (error.status === 401) authError.value = t('login.invalid')
      else if (error.status === 429) authError.value = t('login.rateLimited')
      else if (error.status === 0) authError.value = t('login.network')
      else authError.value = t('login.generic')
    } else {
      authError.value = t('login.generic')
    }
  } finally {
    loginLoading.value = false
  }
}

async function logout(): Promise<void> {
  try {
    await api.logout()
  } catch {
    // Local state must be cleared even if the request fails.
  }
  stopPolling()
  session.value = 'anon'
  authError.value = ''
  feeds.value = []
  selectedId.value = null
  detail.value = null
  items.value = []
  snapshotReady.value = false
  creating.value = false
  form.value = emptyForm()
  baseline.value = JSON.stringify(form.value)
  stashed.value = null
}

async function loadFeeds(reset: boolean): Promise<void> {
  if (feedsLoading.value && !reset) return
  feedsLoading.value = true
  try {
    const page = await api.listFeeds(reset ? null : feedsCursor.value)
    if (reset) feeds.value = page.items
    else feeds.value = [...feeds.value, ...page.items]
    feedsCursor.value = page.next_cursor
  } catch (error) {
    handleApiError(error, 'load')
  } finally {
    feedsLoading.value = false
  }
}

async function loadDetail(id: string, applyForm = true): Promise<void> {
  detailLoading.value = true
  try {
    const feed = await api.getFeed(id)
    if (selectedId.value !== id) return
    detail.value = feed
    if (applyForm) {
      form.value = formFromFeed(feed)
      baseline.value = JSON.stringify(form.value)
      fieldErrors.value = {}
      feedError.value = ''
      conflict.value = false
    }
    if (feed.active_job) schedulePoll()
    else stopPolling()
  } catch (error) {
    handleApiError(error, 'load')
    if (error instanceof ApiError && error.status === 404) {
      detail.value = null
    }
  } finally {
    detailLoading.value = false
  }
}

async function loadItems(id: string, reset: boolean): Promise<void> {
  if (itemsLoading.value && !reset) return
  if (reset) {
    items.value = []
    itemsCursor.value = null
    itemsGeneration.value = 0
    snapshotReady.value = false
  }
  itemsLoading.value = true
  try {
    const page = await api.getItems(id, reset ? null : itemsCursor.value)
    if (selectedId.value !== id) return
    items.value = reset ? page.items : [...items.value, ...page.items]
    itemsCursor.value = page.next_cursor
    itemsGeneration.value = page.generation
    snapshotReady.value = page.snapshot_ready
  } catch (error) {
    handleApiError(error, 'load')
  } finally {
    itemsLoading.value = false
  }
}

async function selectFeed(id: string, force = false): Promise<void> {
  if (!id) return
  if (id === selectedId.value && !creating.value) return
  if (!force && isDirty.value && !window.confirm(t('form.unsavedMessage'))) return
  selectedId.value = id
  creating.value = false
  fieldErrors.value = {}
  feedError.value = ''
  conflict.value = false
  await loadDetail(id)
  await loadItems(id, true)
}

async function startCreate(): Promise<void> {
  if (isDirty.value && !window.confirm(t('form.unsavedMessage'))) return
  creating.value = true
  selectedId.value = null
  detail.value = null
  items.value = []
  itemsCursor.value = null
  snapshotReady.value = false
  fieldErrors.value = {}
  feedError.value = ''
  conflict.value = false
  stopPolling()
  form.value = emptyForm()
  baseline.value = JSON.stringify(form.value)
  await nextTick()
  document.getElementById('field-title')?.focus()
}

function discard(): void {
  if (detail.value) {
    form.value = formFromFeed(detail.value)
    baseline.value = JSON.stringify(form.value)
  } else {
    form.value = emptyForm()
    baseline.value = JSON.stringify(form.value)
  }
  fieldErrors.value = {}
  feedError.value = ''
  conflict.value = false
}

function normalizedURL(raw: string): string | null {
  try {
    const parsed = new URL(raw.trim())
    if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') return null
    if (parsed.username || parsed.password) return null
    return parsed.href.replace(/#.*$/, '')
  } catch {
    return null
  }
}

function validateForm(): boolean {
  const errors: Record<string, string> = {}
  const value = form.value
  const title = value.title.trim()
  if (title.length === 0) errors.title = 'required'
  else if ([...title].length > 120) errors.title = 'too_long'
  if ([...value.description].length > 2000) errors.description = 'too_long'
  const interval = Number(value.interval_minutes)
  if (!Number.isInteger(interval) || interval < 5 || interval > 10080) errors.interval_minutes = 'out_of_range'
  const maxItems = Number(value.max_items)
  if (!Number.isInteger(maxItems) || maxItems < 1 || maxItems > 5000) errors.max_items = 'out_of_range'
  if (value.sources.length === 0 || value.sources.length > 100) errors.sources = 'out_of_range'
  const seen = new Set<string>()
  value.sources.forEach((source, index) => {
    const key = normalizedURL(source.url)
    if (!key) {
      errors[`sources.${index}.url`] = 'invalid_url'
      return
    }
    if (seen.has(key)) {
      errors[`sources.${index}.url`] = 'duplicate_url'
      return
    }
    seen.add(key)
  })
  fieldErrors.value = errors
  if (Object.keys(errors).length > 0) {
    feedError.value = t('errors.validation')
    return false
  }
  feedError.value = ''
  return true
}

async function save(): Promise<void> {
  if (saving.value) return
  if (!validateForm()) return
  saving.value = true
  fieldErrors.value = {}
  feedError.value = ''
  conflict.value = false
  const sources = form.value.sources.map((source) =>
    source.id ? { id: source.id, url: source.url.trim() } : { url: source.url.trim() },
  )
  try {
    let saved: Feed
    if (creating.value) {
      saved = await api.createFeed({
        title: form.value.title.trim(),
        description: form.value.description.trim(),
        interval_minutes: Number(form.value.interval_minutes),
        max_items: Number(form.value.max_items),
        sources,
      })
      setToast(t('toast.created'))
    } else if (detail.value) {
      saved = await api.updateFeed(detail.value.id, {
        title: form.value.title.trim(),
        description: form.value.description.trim(),
        interval_minutes: Number(form.value.interval_minutes),
        max_items: Number(form.value.max_items),
        sources,
        config_version: detail.value.config_version,
      })
      setToast(t('toast.saved'))
    } else {
      return
    }
    selectedId.value = saved.id
    creating.value = false
    detail.value = saved
    form.value = formFromFeed(saved)
    baseline.value = JSON.stringify(form.value)
    feedError.value = ''
    conflict.value = false
    await loadFeeds(true)
    await loadItems(saved.id, true)
    if (saved.active_job) schedulePoll()
    else stopPolling()
  } catch (error) {
    handleApiError(error, 'save')
  } finally {
    saving.value = false
  }
}

async function refresh(): Promise<void> {
  if (!detail.value) return
  if (isDirty.value && !window.confirm(t('form.unsavedMessage'))) return
  try {
    await api.refreshFeed(detail.value.id)
    setToast(t('toast.refreshed'))
    await loadDetail(detail.value.id, !isDirty.value)
    schedulePoll()
  } catch (error) {
    handleApiError(error, 'action')
  }
}

async function reloadDetail(): Promise<void> {
  if (!selectedId.value) return
  conflict.value = false
  feedError.value = ''
  await loadDetail(selectedId.value)
  await loadItems(selectedId.value, true)
}

async function copyURL(): Promise<void> {
  if (!detail.value) return
  try {
    await navigator.clipboard.writeText(detail.value.output_url)
    setToast(t('common.copied'))
  } catch {
    setToast(t('output.copyFailed'), 'error')
  }
}

function openReset(): void {
  dialog.kind = 'reset'
  dialog.title = t('output.resetTitle')
  dialog.message = t('output.resetMessage')
  dialog.confirmLabel = t('output.resetConfirm')
  dialog.danger = true
  dialog.open = true
}

function openDelete(): void {
  dialog.kind = 'delete'
  dialog.title = t('output.deleteTitle')
  dialog.message = t('output.deleteMessage')
  dialog.confirmLabel = t('output.deleteConfirm')
  dialog.danger = true
  dialog.open = true
}

function closeDialog(): void {
  dialog.open = false
}

async function confirmDialog(): Promise<void> {
  const kind = dialog.kind
  dialog.open = false
  if (kind === 'reset') {
    if (!detail.value) return
    try {
      const response = await api.resetToken(detail.value.id)
      detail.value = { ...detail.value, output_url: response.output_url }
      const summary = feeds.value.find((feed) => feed.id === detail.value?.id)
      if (summary) summary.output_url = response.output_url
      setToast(t('output.resetDone'))
    } catch (error) {
      handleApiError(error, 'action')
    }
    return
  }
  if (!detail.value) return
  const deletingId = detail.value.id
  const index = feeds.value.findIndex((feed) => feed.id === deletingId)
  const next = feeds.value[index + 1] ?? feeds.value[index - 1] ?? null
  try {
    await api.deleteFeed(deletingId)
    feeds.value = feeds.value.filter((feed) => feed.id !== deletingId)
    setToast(t('toast.deleted'))
    if (selectedId.value === deletingId) {
      selectedId.value = null
      detail.value = null
      items.value = []
      snapshotReady.value = false
      creating.value = false
      if (next) await selectFeed(next.id, true)
      else {
        form.value = emptyForm()
        baseline.value = JSON.stringify(form.value)
      }
    }
  } catch (error) {
    handleApiError(error, 'action')
  }
}

function schedulePoll(): void {
  if (pollTimer) clearTimeout(pollTimer)
  if (!detail.value?.active_job) return
  pollTimer = setTimeout(() => void pollOnce(), 2000)
}

function stopPolling(): void {
  if (pollTimer) clearTimeout(pollTimer)
  pollTimer = undefined
}

async function pollOnce(): Promise<void> {
  if (session.value !== 'auth' || !detail.value || document.hidden) return
  const id = detail.value.id
  try {
    const feed = await api.getFeed(id)
    if (selectedId.value !== id) return
    detail.value = feed
    if (feed.active_job) {
      schedulePoll()
      return
    }
    stopPolling()
    await loadItems(id, true)
    await loadFeeds(true)
    if (feed.last_job_status === 'succeeded') setToast(t('toast.jobSucceeded'))
    else if (feed.last_job_status === 'partial') setToast(t('toast.jobPartial'), 'error')
    else if (feed.last_job_status === 'failed') setToast(t('toast.jobFailed'), 'error')
  } catch (error) {
    handleApiError(error, 'load')
    if (error instanceof ApiError && error.status === 401) return
    schedulePoll()
  }
}

function onVisibilityChange(): void {
  if (!document.hidden && detail.value?.active_job) {
    void pollOnce()
  }
}

function feedStatusLabel(feed: FeedSummary): string {
  const status = feed.last_job_status
  return status ? t(`status.job.${status}`) : t('common.never')
}

function sourceStatusLabel(source: Source): string {
  return t(`status.source.${source.status as SourceStatus}`)
}

function sourceName(source: Source): string {
  if (source.title) return source.title
  try {
    return new URL(source.url).hostname
  } catch {
    return source.url
  }
}

function formatDate(value: string | null | undefined): string {
  if (!value) return t('common.never')
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  return new Intl.DateTimeFormat(locale.value, { dateStyle: 'medium', timeStyle: 'short' }).format(date)
}

function formatNumber(value: number): string {
  return new Intl.NumberFormat(locale.value).format(value)
}

function errorCodeLabel(code: string): string {
  const key = `errorCode.${code}`
  const translated = t(key)
  return translated === key ? code : translated
}

function jobTone(status: JobStatus | undefined): string {
  if (status === 'succeeded') return 'success'
  if (status === 'partial') return 'warning'
  if (status === 'failed' || status === 'interrupted') return 'error'
  return 'info'
}

watchEffect(() => {
  document.documentElement.lang = locale.value
  document.title = t('app.documentTitle')
})

onMounted(() => {
  document.addEventListener('visibilitychange', onVisibilityChange)
  void onMountedSession()
})

onBeforeUnmount(() => {
  document.removeEventListener('visibilitychange', onVisibilityChange)
  stopPolling()
  if (toastTimer) clearTimeout(toastTimer)
})
</script>

<template>
  <div v-if="session === 'loading'" class="page-loading" role="status">
    <span class="spinner" aria-hidden="true" />
    {{ t('common.loading') }}
  </div>

  <LoginView v-else-if="session === 'anon'" :loading="loginLoading" :error="authError" @login="login" />

  <div v-else class="app-shell">
    <a class="skip-link" href="#main-content">{{ t('a11y.skip') }}</a>
    <header class="topbar">
      <div class="brand">
        <span class="brand-mark" aria-hidden="true">R</span>
        <div>
          <p class="brand-name">{{ t('app.name') }}</p>
          <p class="brand-tagline">{{ t('app.tagline') }}</p>
        </div>
      </div>
      <div class="topbar-actions">
        <LanguageSwitcher />
        <button type="button" class="button secondary small" @click="logout">{{ t('common.logout') }}</button>
      </div>
    </header>

    <div class="layout">
      <aside class="sidebar" :aria-label="t('nav.feedList')">
        <div class="sidebar-heading">
          <h2>{{ t('nav.feeds') }}</h2>
          <button type="button" class="button primary small" @click="startCreate">+ {{ t('nav.newFeed') }}</button>
        </div>

        <label class="field mobile-only">
          <span>{{ t('nav.selectFeed') }}</span>
          <select :value="selectedId ?? ''" :disabled="!hasFeeds" @change="selectFeed(($event.target as HTMLSelectElement).value)">
            <option value="" disabled>{{ t('nav.selectFeed') }}</option>
            <option v-for="feed in feeds" :key="feed.id" :value="feed.id">{{ feed.title }}</option>
          </select>
        </label>

        <p v-if="feedsLoading && feeds.length === 0" class="muted" role="status">{{ t('common.loading') }}</p>
        <p v-else-if="!hasFeeds" class="muted">{{ t('nav.noFeeds') }}</p>
        <ul v-else class="feed-list desktop-only">
          <li v-for="feed in feeds" :key="feed.id">
            <button
              type="button"
              class="feed-list-item"
              :class="{ active: feed.id === selectedId && !creating }"
              :aria-current="feed.id === selectedId ? 'true' : undefined"
              @click="selectFeed(feed.id)"
            >
              <span class="feed-list-title">{{ feed.title }}</span>
              <span class="feed-list-meta">
                <span class="status-dot" :class="jobTone(feed.last_job_status)" aria-hidden="true" />
                {{ feedStatusLabel(feed) }}
                <span aria-hidden="true">·</span>
                {{ formatNumber(feed.item_count) }} {{ t('common.items') }}
              </span>
            </button>
          </li>
        </ul>
        <button
          v-if="feedsCursor"
          type="button"
          class="button secondary small wide"
          :disabled="feedsLoading"
          @click="loadFeeds(false)"
        >
          {{ t('nav.loadMoreFeeds') }}
        </button>
      </aside>

      <main id="main-content" class="content">
        <div v-if="(creating || detail) && !detailLoading" class="content-stack">
          <FeedForm
            v-model:form="form"
            :is-new="creating"
            :saving="saving"
            :field-errors="fieldErrors"
            :disabled="false"
            @save="save"
            @discard="discard"
          />

          <section v-if="feedError" class="panel notice error" role="alert">
            <p>{{ feedError }}</p>
            <button v-if="conflict" type="button" class="button secondary small" @click="reloadDetail">
              {{ t('status.reload') }}
            </button>
          </section>

          <template v-if="detail">
            <div class="banner-stack" aria-live="polite">
              <p v-for="banner in banners" :key="banner.text" class="notice" :class="banner.kind">
                {{ banner.text }}
              </p>
            </div>

            <section class="panel output-panel" aria-labelledby="output-title">
              <div class="panel-heading">
                <div>
                  <h2 id="output-title">{{ t('output.title') }}</h2>
                  <p class="muted">{{ t('output.addressHint') }}</p>
                </div>
                <div class="output-actions">
                  <button type="button" class="button secondary small" :disabled="Boolean(detail.active_job)" @click="refresh">
                    {{ detail.active_job ? t('common.refreshing') : t('output.refresh') }}
                  </button>
                  <button type="button" class="button secondary small" @click="openReset">{{ t('output.reset') }}</button>
                  <button type="button" class="button danger small" @click="openDelete">{{ t('output.delete') }}</button>
                </div>
              </div>

              <div class="field output-address">
                <label for="output-url">{{ t('output.addressLabel') }}</label>
                <div class="copy-row">
                  <input
                    id="output-url"
                    :value="detail.output_url"
                    type="url"
                    readonly
                    @focus="($event.target as HTMLInputElement).select()"
                  />
                  <button type="button" class="button secondary" @click="copyURL">{{ t('output.copy') }}</button>
                </div>
              </div>

              <dl class="meta-grid">
                <div>
                  <dt>{{ t('output.publishedAt') }}</dt>
                  <dd>{{ formatDate(detail.last_published_at) }}</dd>
                </div>
                <div>
                  <dt>{{ t('output.nextFetchAt') }}</dt>
                  <dd>{{ formatDate(detail.next_fetch_at) }}</dd>
                </div>
                <div>
                  <dt>{{ t('output.itemCount') }}</dt>
                  <dd>{{ formatNumber(detail.item_count) }}</dd>
                </div>
                <div>
                  <dt>{{ t('output.snapshotGeneration') }}</dt>
                  <dd>{{ detail.snapshot_ready ? formatNumber(detail.snapshot_generation) : t('output.notPublished') }}</dd>
                </div>
                <div>
                  <dt>{{ t('a11y.feedStatus') }}</dt>
                  <dd>
                    <span class="status-dot" :class="jobTone(detail.active_job?.status ?? detail.last_job_status)" aria-hidden="true" />
                    {{ currentJobLabel }}
                  </dd>
                </div>
              </dl>

              <div class="source-status">
                <h3>{{ t('form.sourcesLabel') }}</h3>
                <ul class="source-status-list">
                  <li v-for="source in detail.sources" :key="source.id">
                    <div class="source-status-name">
                      <span
                        class="status-dot"
                        :class="source.status === 'ok' ? 'success' : source.status === 'error' ? 'error' : 'info'"
                        aria-hidden="true"
                      />
                      <span>{{ sourceName(source) }}</span>
                    </div>
                    <div class="source-status-detail">
                      <span>{{ sourceStatusLabel(source) }}</span>
                      <span v-if="source.last_success_at" class="muted">
                        {{ t('status.lastSuccess') }} {{ formatDate(source.last_success_at) }}
                      </span>
                      <span v-if="source.last_error_code" class="error-text">
                        {{ t('status.lastError') }}: {{ errorCodeLabel(source.last_error_code) }}
                      </span>
                    </div>
                  </li>
                </ul>
              </div>
            </section>

            <FeedPreview
              :items="items"
              :loading="itemsLoading"
              :has-more="Boolean(itemsCursor)"
              :snapshot-ready="snapshotReady"
              :generation="itemsGeneration"
              :job-active="Boolean(detail.active_job)"
              @load-more="selectedId && loadItems(selectedId, false)"
              @refresh="selectedId && loadItems(selectedId, true)"
            />
          </template>
        </div>

        <section v-else-if="detailLoading" class="panel" role="status">
          <p>{{ t('common.loading') }}</p>
        </section>

        <section v-else class="panel empty-state-panel">
          <p class="eyebrow">PODCAST RSS MERGER</p>
          <h1>{{ t('nav.emptyTitle') }}</h1>
          <p>{{ t('nav.emptyBody') }}</p>
          <button type="button" class="button primary" @click="startCreate">+ {{ t('nav.newFeed') }}</button>
        </section>
      </main>
    </div>

    <ConfirmDialog
      :open="dialog.open"
      :title="dialog.title"
      :message="dialog.message"
      :confirm-label="dialog.confirmLabel"
      :danger="dialog.danger"
      @confirm="confirmDialog"
      @cancel="closeDialog"
    />

    <div class="toast-region" aria-live="polite" aria-atomic="true">
      <p v-if="toast" class="toast" :class="toast.kind">{{ toast.message }}</p>
    </div>
  </div>
</template>
