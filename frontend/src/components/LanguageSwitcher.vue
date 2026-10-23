<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { setLocale, type Locale } from '../i18n'

const { locale, t } = useI18n()

function change(event: Event): void {
  const value = (event.target as HTMLSelectElement).value as Locale
  setLocale(value)
}
</script>

<template>
  <label class="language-switcher">
    <span class="sr-only">{{ t('a11y.languageSwitch') }}</span>
    <select :value="locale" :aria-label="t('a11y.languageSwitch')" @change="change">
      <option value="zh-CN">简体中文</option>
      <option value="en">English</option>
    </select>
  </label>
</template>
