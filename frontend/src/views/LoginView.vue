<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import LanguageSwitcher from '../components/LanguageSwitcher.vue'

const props = defineProps<{
  loading: boolean
  error: string
}>()

const emit = defineEmits<{
  login: [password: string]
}>()

const { t } = useI18n()
const password = ref('')
const localError = ref('')
const inputRef = ref<HTMLInputElement | null>(null)

onMounted(() => inputRef.value?.focus())

function submit(): void {
  if (props.loading) return
  if (!password.value.trim()) {
    localError.value = t('login.required')
    inputRef.value?.focus()
    return
  }
  localError.value = ''
  emit('login', password.value)
}
</script>

<template>
  <main class="login-page">
    <div class="login-language"><LanguageSwitcher /></div>
    <section class="login-card" aria-labelledby="login-title">
      <p class="eyebrow">PODCAST RSS MERGER</p>
      <h1 id="login-title">{{ t('app.name') }}</h1>
      <p class="login-subtitle">{{ t('login.subtitle') }}</p>
      <form class="stack" novalidate @submit.prevent="submit">
        <div class="field">
          <label for="password">{{ t('login.passwordLabel') }}</label>
          <input
            id="password"
            ref="inputRef"
            v-model="password"
            type="password"
            autocomplete="current-password"
            :aria-invalid="Boolean(localError || error)"
            :aria-describedby="localError || error ? 'login-error' : undefined"
            :disabled="loading"
          />
        </div>
        <p v-if="localError || error" id="login-error" class="field-error" role="alert">{{ localError || error }}</p>
        <button type="submit" class="button primary wide" :disabled="loading">
          {{ loading ? t('login.submitting') : t('login.submit') }}
        </button>
      </form>
      <p class="tagline">{{ t('app.tagline') }}</p>
    </section>
  </main>
</template>
