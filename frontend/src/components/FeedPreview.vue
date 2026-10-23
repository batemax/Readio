<script setup lang="ts">
import { reactive } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Item } from '../types'

const props = defineProps<{
  items: Item[]
  loading: boolean
  hasMore: boolean
  snapshotReady: boolean
  generation: number
  jobActive: boolean
}>()

const emit = defineEmits<{
  loadMore: []
  refresh: []
}>()

const { t, locale } = useI18n()
const expanded = reactive<Record<string, boolean>>({})
const audioErrors = reactive<Record<string, boolean>>({})

function formatDate(value: string): string {
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  return new Intl.DateTimeFormat(locale.value, { dateStyle: 'medium', timeStyle: 'short' }).format(date)
}

function isLong(item: Item): boolean {
  return item.summary_html.length > 700
}

function toggleSummary(item: Item): void {
  expanded[item.id] = !expanded[item.id]
}

function audioFailed(item: Item): void {
  audioErrors[item.id] = true
}

function isAudio(item: Item): boolean {
  if (!item.enclosure) return false
  const type = item.enclosure.type.toLowerCase()
  return type === '' || type.startsWith('audio/')
}
</script>

<template>
  <section class="panel preview" aria-labelledby="preview-title">
    <div class="panel-heading preview-heading">
      <div>
        <h2 id="preview-title">{{ t('preview.title') }}</h2>
        <p v-if="snapshotReady && generation > 0" class="muted">
          {{ t('preview.pageInfo', { generation }) }} · {{ props.items.length }} {{ t('common.items') }}
        </p>
      </div>
      <button type="button" class="button secondary small" :disabled="loading" @click="emit('refresh')">
        {{ t('preview.refresh') }}
      </button>
    </div>

    <p v-if="loading && items.length === 0" class="empty-state" role="status">{{ t('common.loading') }}</p>
    <template v-else>
      <p v-if="!snapshotReady" class="empty-state">
        {{ jobActive ? t('preview.notReady') : t('preview.noSnapshot') }}
      </p>
      <p v-else-if="items.length === 0" class="empty-state">{{ t('preview.empty') }}</p>

      <ol v-else class="item-list">
        <li v-for="item in items" :key="item.id" class="item-card">
          <div class="item-meta">
            <span class="source-label">{{ item.source_title || t('common.source') }}</span>
            <span aria-hidden="true">·</span>
            <time :datetime="item.published_at">{{ formatDate(item.published_at) }}</time>
            <span v-if="item.podcast_metadata.duration" class="chip">
              {{ t('preview.duration') }} {{ item.podcast_metadata.duration }}
            </span>
          </div>
          <h3 class="item-title">
            <a v-if="item.link" :href="item.link" target="_blank" rel="noopener noreferrer">
              {{ item.title || t('common.source') }}
            </a>
            <span v-else>{{ item.title || t('common.source') }}</span>
          </h3>
          <div
            v-if="item.summary_html"
            class="summary"
            :class="{ clamped: isLong(item) && !expanded[item.id] }"
            v-html="item.summary_html"
          />
          <button
            v-if="isLong(item)"
            type="button"
            class="link-button"
            :aria-expanded="Boolean(expanded[item.id])"
            @click="toggleSummary(item)"
          >
            {{ expanded[item.id] ? t('preview.showLess') : t('preview.showMore') }}
          </button>

          <div v-if="isAudio(item) && item.enclosure" class="audio-block">
            <audio
              controls
              preload="none"
              :src="item.enclosure.url"
              :aria-label="t('preview.audioLabel', { title: item.title })"
              @error="audioFailed(item)"
            />
            <p v-if="audioErrors[item.id]" class="field-error" role="status">
              {{ t('preview.audioError') }}
              <a :href="item.enclosure.url" target="_blank" rel="noopener noreferrer">{{ t('preview.openMedia') }}</a>
            </p>
          </div>

          <div class="item-actions">
            <a v-if="item.link" :href="item.link" target="_blank" rel="noopener noreferrer" class="text-link">
              {{ t('preview.openLink') }}
            </a>
            <a
              v-if="item.source_url"
              :href="item.source_url"
              target="_blank"
              rel="noopener noreferrer"
              class="text-link muted-link"
            >
              {{ item.source_title || t('common.source') }}
            </a>
          </div>
        </li>
      </ol>

      <div v-if="hasMore" class="load-more">
        <button type="button" class="button secondary" :disabled="loading" @click="emit('loadMore')">
          {{ loading ? t('common.loading') : t('preview.loadMore') }}
        </button>
      </div>
    </template>
  </section>
</template>
