<script lang="ts" setup>
import type { ConfigObjectField } from '#/api';

import { computed, watch } from 'vue';

import {
  Form,
  FormItem,
  Input,
  InputNumber,
  Select,
  Switch,
} from 'ant-design-vue';

const props = defineProps<{
  fields?: ConfigObjectField[];
}>();

const model = defineModel<unknown>({ default: () => ({}) });

const fieldList = computed(() => props.fields ?? []);

const objectValue = computed({
  get(): Record<string, unknown> {
    if (
      !model.value ||
      typeof model.value !== 'object' ||
      Array.isArray(model.value)
    ) {
      return {};
    }
    return model.value as Record<string, unknown>;
  },
  set(next: Record<string, unknown>) {
    model.value = next;
  },
});

watch(
  () => [model.value, fieldList.value] as const,
  () => {
    if (
      !model.value ||
      typeof model.value !== 'object' ||
      Array.isArray(model.value)
    ) {
      const seeded: Record<string, unknown> = {};
      for (const field of fieldList.value) {
        seeded[field.name] = defaultForField(field);
      }
      model.value = seeded;
    }
  },
  { immediate: true },
);

function defaultForField(field: ConfigObjectField): unknown {
  switch (field.value_type) {
    case 'bool': {
      return false;
    }
    case 'int':
    case 'number': {
      return 0;
    }
    default: {
      return '';
    }
  }
}

const error = computed(() => {
  for (const field of fieldList.value) {
    if (!field.required) continue;
    const value = objectValue.value[field.name];
    if (value === undefined || value === null || value === '') {
      return `请填写 ${field.name}`;
    }
  }
  return '';
});

defineExpose({ error });

function setField(name: string, value: unknown) {
  objectValue.value = {
    ...objectValue.value,
    [name]: value,
  };
}

function enumOptions(field: ConfigObjectField) {
  return (field.enum ?? []).map((item) => ({ label: item, value: item }));
}
</script>

<template>
  <Form layout="vertical">
    <FormItem
      v-for="field in fieldList"
      :key="field.name"
      :label="field.required ? `${field.name} *` : field.name"
      :required="field.required"
    >
      <Switch
        v-if="field.value_type === 'bool'"
        :checked="
          objectValue[field.name] === true || objectValue[field.name] === 'true'
        "
        @update:checked="(checked) => setField(field.name, checked)"
      />
      <InputNumber
        v-else-if="field.value_type === 'int' || field.value_type === 'number'"
        class="w-full"
        :value="
          typeof objectValue[field.name] === 'number'
            ? (objectValue[field.name] as number)
            : undefined
        "
        @update:value="
          (value) =>
            setField(
              field.name,
              value === null || value === undefined ? 0 : value,
            )
        "
      />
      <Select
        v-else-if="enumOptions(field).length"
        class="w-full"
        :options="enumOptions(field)"
        :value="
          objectValue[field.name] == null
            ? undefined
            : String(objectValue[field.name])
        "
        @update:value="(value) => setField(field.name, value)"
      />
      <Input
        v-else
        class="font-mono"
        :value="
          objectValue[field.name] == null ? '' : String(objectValue[field.name])
        "
        @update:value="(value) => setField(field.name, value)"
      />
    </FormItem>
    <div v-if="error" class="text-destructive text-xs">{{ error }}</div>
  </Form>
</template>
