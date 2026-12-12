<script lang="ts" setup>
import type { ConfigScalarValueType } from '#/api';

import { computed, watch } from 'vue';

import { Button, Input, InputNumber, Switch } from 'ant-design-vue';

const props = withDefaults(
  defineProps<{
    elementType?: ConfigScalarValueType;
    uniqueItems?: boolean;
  }>(),
  {
    elementType: 'string',
    uniqueItems: false,
  },
);

const model = defineModel<unknown>({ default: () => [] });

const rows = computed({
  get(): unknown[] {
    return Array.isArray(model.value) ? [...model.value] : [];
  },
  set(next: unknown[]) {
    model.value = next;
  },
});

watch(
  () => model.value,
  (value) => {
    if (!Array.isArray(value)) {
      model.value = [];
    }
  },
  { immediate: true },
);

const error = computed(() => {
  if (!props.uniqueItems) return '';
  const seen = new Set<string>();
  for (const item of rows.value) {
    const key = JSON.stringify(item);
    if (seen.has(key)) return '列表项必须唯一';
    seen.add(key);
  }
  return '';
});

defineExpose({ error });

function emptyElement(): unknown {
  switch (props.elementType) {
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

function addRow() {
  rows.value = [...rows.value, emptyElement()];
}

function removeRow(index: number) {
  rows.value = rows.value.filter((_, i) => i !== index);
}

function moveRow(index: number, delta: number) {
  const next = [...rows.value];
  const target = index + delta;
  if (target < 0 || target >= next.length) return;
  const tmp = next[index];
  next[index] = next[target];
  next[target] = tmp;
  rows.value = next;
}

function setRow(index: number, value: unknown) {
  const next = [...rows.value];
  next[index] = value;
  rows.value = next;
}
</script>

<template>
  <div class="space-y-2">
    <div
      v-for="(row, index) in rows"
      :key="index"
      class="flex items-center gap-2"
    >
      <Switch
        v-if="elementType === 'bool'"
        :checked="row === true || row === 'true'"
        @update:checked="(checked) => setRow(index, checked)"
      />
      <InputNumber
        v-else-if="elementType === 'int' || elementType === 'number'"
        class="min-w-0 flex-1"
        :value="typeof row === 'number' ? row : undefined"
        @update:value="
          (value) =>
            setRow(index, value === null || value === undefined ? 0 : value)
        "
      />
      <Input
        v-else
        class="min-w-0 flex-1 font-mono"
        :value="row == null ? '' : String(row)"
        @update:value="(value) => setRow(index, value)"
      />
      <Button type="link" @click="moveRow(index, -1)">上移</Button>
      <Button type="link" @click="moveRow(index, 1)">下移</Button>
      <Button danger type="link" @click="removeRow(index)">删除</Button>
    </div>
    <Button block type="dashed" @click="addRow">添加项</Button>
    <div v-if="error" class="text-destructive text-xs">{{ error }}</div>
  </div>
</template>
