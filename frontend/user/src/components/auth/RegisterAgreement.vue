<template>
  <FormField
    v-slot="{ id, hasError, describedBy }"
    :error="invalid ? t('auth.register.errors.agreementRequired') : ''"
    class="dark:[&_[role=alert]]:text-red-300"
  >
    <label
      :for="id"
      class="flex cursor-pointer items-start gap-2.5 rounded-[14px] border px-3.5 py-3 text-sm leading-5 text-foreground transition-colors"
      :class="hasError ? 'border-destructive bg-destructive/5' : 'border-primary/30 bg-primary/5 hover:border-primary/60'"
    >
      <input
        :id="id"
        v-model="agreed"
        type="checkbox"
        required
        class="size-5 shrink-0 cursor-pointer accent-primary focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary"
        :aria-invalid="hasError"
        :aria-describedby="describedBy"
        @invalid.prevent="handleInvalid"
        @change="invalid = false"
      />
      <span class="flex-1 text-balance break-keep">
        <span
          v-if="!agreed"
          aria-hidden="true"
          class="float-right ml-2 rounded-md px-1.5 text-xs font-semibold leading-5"
          :class="hasError ? 'bg-destructive/10 text-destructive dark:text-red-300' : 'bg-primary/10 text-primary dark:text-foreground'"
        >
          {{ t('auth.register.agreementRequiredLabel') }}
        </span>
        {{ t('auth.register.agreementPrefix') }}
        <RouterLink to="/privacy" target="_blank" rel="noopener noreferrer" class="whitespace-nowrap font-semibold underline underline-offset-2">
          {{ t('footer.privacy') }}
        </RouterLink>
        {{ t('auth.register.agreementAnd') }}
        <RouterLink to="/terms" target="_blank" rel="noopener noreferrer" class="whitespace-nowrap font-semibold underline underline-offset-2">
          {{ t('footer.terms') }}
        </RouterLink>
      </span>
    </label>
  </FormField>
</template>

<script setup lang="ts">
import { nextTick, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import FormField from '@/components/FormField.vue'

const { t } = useI18n()
const agreed = defineModel<boolean>({ required: true })
const invalid = ref(false)

async function handleInvalid(event: Event) {
  const checkbox = event.currentTarget as HTMLInputElement
  // 浏览器会依次触发所有未通过校验的字段，优先让用户处理前面的必填项。
  if (checkbox.form?.querySelector(':invalid') !== checkbox) return
  invalid.value = true
  await nextTick()
  checkbox.focus()
}
</script>
