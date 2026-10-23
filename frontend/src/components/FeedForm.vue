<script setup lang="ts">
import { nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { FeedFormState } from '../types'

const props = defineProps<{
  isNew: boolean
  saving: boolean
  fieldErrors: Record<string, string>
  disabled?: boolean
}>()

const emit = defineEmits<{
  save: []
  discard: []
}>()

const form = defineModel<FeedFormState>('form', { required: true })
const { t } = useI18n()
const batch = ref('')
const batchError = ref('')

const knownFieldCodes = new Set([
  'required',
  'out_of_range',
  'too_long',
  'invalid_url',
  'duplicate_url',
  'invalid_source',
  'invalid',
])

function fieldMessage(key: string): string {
  const code = props.fieldErrors[key]
  if (!code) return ''
  const safeCode = knownFieldCodes.has(code) ? code : 'invalid'
  return t(`errors.field.${safeCode}`)
}

watch(
  () => props.fieldErrors,
  async (errors) => {
    const first = Object.keys(errors)[0]
    if (!first) return
    await nextTick()
    let id = `field-${first}`
    const sourceMatch = first.match(/^sources\.(\d+)\.url$/)
    if (sourceMatch) id = `source-${sourceMatch[1]}-url`
    if (first === 'sources') id = 'sources-section'
    document.getElementById(id)?.focus()
  },
)

function addSourceRow(): void {
  batchError.value = ''
  if (form.value.sources.length >= 100) {
    batchError.value = t('form.maxSources')
    return
  }
  form.value.sources.push({ url: '', key: clientKey() })
  nextTick(() => {
    const inputs = document.querySelectorAll<HTMLInputElement>('input[data-source-url]')
    inputs[inputs.length - 1]?.focus()
  })
}

function addBatch(): void {
  batchError.value = ''
  const existing = new Set(
    form.value.sources
      .map((source) => normalizedKey(source.url))
      .filter((value): value is string => Boolean(value)),
  )
  const lines = batch.value
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter(Boolean)
  let added = 0
  for (const line of lines) {
    const normalized = normalizedKey(line)
    if (!normalized) {
      batchError.value = t('form.invalidSource')
      continue
    }
    if (existing.has(normalized)) {
      batchError.value = t('form.duplicateSource')
      continue
    }
    if (form.value.sources.length >= 100) {
      batchError.value = t('form.maxSources')
      break
    }
    form.value.sources.push({ url: line, key: clientKey() })
    existing.add(normalized)
    added++
  }
  if (added === 0 && !batchError.value) batchError.value = t('form.noSourcesAdded')
  if (added > 0) batch.value = ''
}

function clientKey(): string {
  if (typeof crypto !== 'undefined' && 'randomUUID' in crypto) return crypto.randomUUID()
  return `row-${Date.now()}-${Math.random().toString(36).slice(2)}`
}

function normalizedKey(raw: string): string | null {
  try {
    const parsed = new URL(raw.trim())
    if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') return null
    if (parsed.username || parsed.password) return null
    return parsed.href.replace(/#.*$/, '')
  } catch {
    return null
  }
}

function removeSource(index: number): void {
  form.value.sources.splice(index, 1)
}

function moveSource(index: number, offset: number): void {
  const target = index + offset
  if (target < 0 || target >= form.value.sources.length) return
  const [source] = form.value.sources.splice(index, 1)
  form.value.sources.splice(target, 0, source)
}
</script>

<template>
  <form class="panel feed-form" novalidate @submit.prevent="emit('save')">
    <div class="panel-heading">
      <h2>{{ isNew ? t('form.newTitle') : t('form.editTitle') }}</h2>
      <p v-if="isNew" class="muted">{{ t('app.tagline') }}</p>
    </div>

    <div class="form-grid">
      <div class="field">
        <label for="field-title">{{ t('form.titleLabel') }}</label>
        <input
          id="field-title"
          v-model="form.title"
          type="text"
          maxlength="120"
          :placeholder="t('form.titlePlaceholder')"
          :disabled="saving || disabled"
          :aria-invalid="Boolean(fieldErrors.title)"
          :aria-describedby="fieldErrors.title ? 'error-title' : undefined"
        />
        <p v-if="fieldErrors.title" id="error-title" class="field-error">{{ fieldMessage('title') }}</p>
      </div>
      <div class="field">
        <label for="field-interval">{{ t('form.intervalLabel') }}</label>
        <input
          id="field-interval"
          v-model.number="form.interval_minutes"
          type="number"
          min="5"
          max="10080"
          step="1"
          :disabled="saving || disabled"
          :aria-invalid="Boolean(fieldErrors.interval_minutes)"
          :aria-describedby="fieldErrors.interval_minutes ? 'error-interval' : 'hint-interval'"
        />
        <p v-if="fieldErrors.interval_minutes" id="error-interval" class="field-error">
          {{ fieldMessage('interval_minutes') }}
        </p>
        <p v-else id="hint-interval" class="field-hint">{{ t('form.intervalHint') }}</p>
      </div>
      <div class="field full">
        <label for="field-description">{{ t('form.descriptionLabel') }}</label>
        <textarea
          id="field-description"
          v-model="form.description"
          rows="2"
          maxlength="2000"
          :placeholder="t('form.descriptionPlaceholder')"
          :disabled="saving || disabled"
          :aria-invalid="Boolean(fieldErrors.description)"
          :aria-describedby="fieldErrors.description ? 'error-description' : undefined"
        />
        <p v-if="fieldErrors.description" id="error-description" class="field-error">
          {{ fieldMessage('description') }}
        </p>
      </div>
      <div class="field">
        <label for="field-max-items">{{ t('form.maxItemsLabel') }}</label>
        <input
          id="field-max-items"
          v-model.number="form.max_items"
          type="number"
          min="1"
          max="5000"
          step="1"
          :disabled="saving || disabled"
          :aria-invalid="Boolean(fieldErrors.max_items)"
          :aria-describedby="fieldErrors.max_items ? 'error-max-items' : 'hint-max-items'"
        />
        <p v-if="fieldErrors.max_items" id="error-max-items" class="field-error">
          {{ fieldMessage('max_items') }}
        </p>
        <p v-else id="hint-max-items" class="field-hint">{{ t('form.maxItemsHint') }}</p>
      </div>
    </div>

    <section id="sources-section" class="sources" tabindex="-1" aria-labelledby="sources-title">
      <div class="section-heading">
        <h3 id="sources-title">{{ t('form.sourcesLabel') }}</h3>
        <p class="muted">{{ t('form.sourcesHint') }}</p>
      </div>
      <p v-if="fieldErrors.sources" class="field-error">{{ fieldMessage('sources') }}</p>
      <ol class="source-list">
        <li v-for="(source, index) in form.sources" :key="source.key ?? source.id ?? index" class="source-row">
          <span class="source-index" aria-hidden="true">{{ index + 1 }}</span>
          <div class="source-input-wrap">
            <label :for="`source-${index}-url`" class="sr-only">{{ t('form.sourcesLabel') }} {{ index + 1 }}</label>
            <input
              :id="`source-${index}-url`"
              v-model="source.url"
              data-source-url
              type="url"
              inputmode="url"
              :placeholder="t('form.sourcePlaceholder')"
              :disabled="saving || disabled"
              :aria-invalid="Boolean(fieldErrors[`sources.${index}.url`])"
              :aria-describedby="fieldErrors[`sources.${index}.url`] ? `source-${index}-error` : undefined"
            />
            <p v-if="fieldErrors[`sources.${index}.url`]" :id="`source-${index}-error`" class="field-error">
              {{ fieldMessage(`sources.${index}.url`) }}
            </p>
          </div>
          <div class="source-actions">
            <button
              type="button"
              class="icon-button"
              :aria-label="t('form.moveUp')"
              :disabled="saving || disabled || index === 0"
              @click="moveSource(index, -1)"
            >
              ↑
            </button>
            <button
              type="button"
              class="icon-button"
              :aria-label="t('form.moveDown')"
              :disabled="saving || disabled || index === form.sources.length - 1"
              @click="moveSource(index, 1)"
            >
              ↓
            </button>
            <button
              type="button"
              class="icon-button danger-text"
              :aria-label="t('form.removeSource')"
              :disabled="saving || disabled"
              @click="removeSource(index)"
            >
              ×
            </button>
          </div>
        </li>
      </ol>
      <button type="button" class="button secondary small" :disabled="saving || disabled" @click="addSourceRow">
        + {{ t('form.addSourcesButton') }}
      </button>

      <div class="field batch">
        <label for="batch-sources">{{ t('form.addSourcesLabel') }}</label>
        <textarea
          id="batch-sources"
          v-model="batch"
          rows="3"
          :placeholder="t('form.addSourcesPlaceholder')"
          :disabled="saving || disabled"
          :aria-describedby="batchError ? 'batch-error' : undefined"
        />
        <div class="batch-actions">
          <button type="button" class="button secondary small" :disabled="saving || disabled" @click="addBatch">
            {{ t('form.addSourcesButton') }}
          </button>
          <span v-if="batchError" id="batch-error" class="field-error" role="alert">{{ batchError }}</span>
        </div>
      </div>
    </section>

    <div class="form-actions">
      <button type="submit" class="button primary" :disabled="saving || disabled">
        {{ saving ? t('common.saving') : isNew ? t('form.createFeed') : t('form.saveFeed') }}
      </button>
      <button type="button" class="button secondary" :disabled="saving" @click="emit('discard')">
        {{ t('form.discard') }}
      </button>
    </div>
  </form>
</template>
