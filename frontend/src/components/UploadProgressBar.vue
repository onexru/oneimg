<template>
  <div
    class="progress-track"
    :class="{ 'is-indeterminate': value == null, 'is-complete': value != null && clamped >= 100 }"
    role="progressbar"
    :aria-valuenow="value == null ? undefined : clamped"
    aria-valuemin="0"
    aria-valuemax="100"
    :aria-valuetext="value == null ? '进行中' : `${clamped}%`"
    :aria-label="label"
  >
    <span class="progress-fill" :style="value == null ? undefined : { width: `${clamped}%` }">
      <span class="progress-sheen" aria-hidden="true"></span>
    </span>
  </div>
</template>

<script setup>
import { computed } from 'vue';

// value 为 null 表示「总量未知」：此时切到不确定态（来回滑动），
// 而不是让各浏览器各自渲染一套原生 indeterminate 外观。
const props = defineProps({
  value: { type: Number, default: null },
  label: { type: String, default: '上传进度' },
});

const clamped = computed(() => Math.max(0, Math.min(100, Math.round(props.value ?? 0))));
</script>
