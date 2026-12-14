<script setup lang="ts">
import Icon from './Icon.vue'
withDefaults(defineProps<{ title: string; size?: string }>(), { size: '' })
const emit = defineEmits<{ (e: 'close'): void }>()
</script>

<template>
  <div class="modal-mask" @mousedown.self="emit('close')">
    <div class="modal" :class="size">
      <div class="modal-head">
        <span>{{ title }}</span>
        <button class="btn ghost icon" type="button" title="关闭" @click="emit('close')"><Icon name="x" /></button>
      </div>
      <div class="modal-body">
        <slot />
      </div>
      <div v-if="$slots.footer" class="modal-foot">
        <slot name="footer" />
      </div>
    </div>
  </div>
</template>
