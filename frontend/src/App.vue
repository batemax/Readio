<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { checkHealth } from './api/client'

const status = ref('正在检查后端连接…')
onMounted(async () => {
  try {
    await checkHealth()
    status.value = '后端连接正常'
  } catch {
    status.value = '后端暂不可用，请检查 Go 服务是否启动'
  }
})
</script>

<template>
  <main>
    <p class="eyebrow">PODCAST XML MERGER</p>
    <h1>Readio</h1>
    <p>集中管理播客订阅，将多个 RSS 源合并为一个订阅地址。</p>
    <p role="status">{{ status }}</p>
    <section aria-labelledby="progress-title">
      <h2 id="progress-title">项目已初始化</h2>
      <p>订阅管理、合并规则和 Feed 输出将在后续实现。</p>
    </section>
  </main>
</template>
