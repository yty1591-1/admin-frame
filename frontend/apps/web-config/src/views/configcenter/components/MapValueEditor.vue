<script lang="ts" setup>
import type { ConfigScalarValueType } from '#/api';

import { computed, ref, watch } from 'vue';

import { Button, Input, InputNumber, Switch } from 'ant-design-vue';

const props = withDefaults(
  defineProps<{
    mapValueType?: ConfigScalarValueType;
  }>(),
  {
    mapValueType: 'string',
  },
);

const model = defineModel<unknown>({ default: () => ({}) });

interface MapRow {
  key: string;
  value: unknown;
}

const rows = ref<MapRow[]>([]);
let syncing = false;

function emptyValue(): unknown {
  switch (props.mapValueType) {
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

function parseObject(value: unknown): MapRow[] {
  if (!value || typeof value !== 'object' || Array.isArray(value)) {
    return [];
  }
  return Object.entries(value as Record<string, unknown>).map(([key, v]) => ({
    key,
    value: v,
  }));
}

function emitObject(nextRows: MapRow[]) {
  const next: Record<string, unknown> = {};
  for (const row of nextRows) {
    const key = row.key.trim();
    if (!key) continue;
    next[key] = row.value;
  }
  syncing = true;
  model.value = next;
  syncing = false;
}

watch(
  () => model.value,
  (value) => {
    if (syncing) return;
    if (!value || typeof value !== 'object' || Array.isArray(value)) {
      rows.value = [];
      syncing = true;
      model.value = {};
      syncing = false;
      return;
    }
    rows.value = parseObject(value);
  },
  { immediate: true },
);

const error = computed(() => {
  const keys = rows.value.map((row) => row.key.trim());
  if (keys.some((key) => !key)) return '键不能为空';
  if (new Set(keys).size !== keys.length) return '键不能重复';
  return '';
});

defineExpose({ error });

function addRow() {
  rows.value = [...rows.value, { key: '', value: emptyValue() }];
}

function removeRow(index: number) {
  rows.value = rows.value.filter((_, i) => i !== index);
  emitObject(rows.value);
}

function setKey(index: number, key: string) {
  const next = [...rows.value];
  const current = next[index] ?? { key: '', value: emptyValue() };
  next[index] = { ...current, key };
  rows.value = next;
  emitObject(next);
}

function setValue(index: number, value: unknown) {
  const next = [...rows.value];
  const current = next[index] ?? { key: '', value: emptyValue() };
  next[index] = { ...current, value };
  rows.value = next;
  emitObject(next);
}
</script>

<template>
  <div class="space-y-2">
    <div
      v-for="(row, index) in rows"
      :key="index"
      class="flex items-center gap-2"
    >
      <Input
        class="w-36 font-mono"
        placeholder="键"
        :value="row.key"
        @update:value="(value) => setKey(index, value)"
      />
      <Switch
        v-if="mapValueType === 'bool'"
        :checked="row.value === true || row.value === 'true'"
        @update:checked="(checked) => setValue(index, checked)"
      />
      <InputNumber
        v-else-if="mapValueType === 'int' || mapValueType === 'number'"
        class="min-w-0 flex-1"
        :value="typeof row.value === 'number' ? row.value : undefined"
        @update:value="
          (value) =>
            setValue(index, value === null || value === undefined ? 0 : value)
        "
      />
      <Input
        v-else
        class="min-w-0 flex-1 font-mono"
        :value="row.value == null ? '' : String(row.value)"
        @update:value="(value) => setValue(index, value)"
      />
      <Button danger type="link" @click="removeRow(index)">删除</Button>
    </div>
    <Button block type="dashed" @click="addRow">添加键值</Button>
    <div v-if="error" class="text-destructive text-xs">{{ error }}</div>
  </div>
</template>
