<script lang="ts" setup>
import type { ConfigDeclaredKey, ConfigItem } from '#/api';

import { computed, ref, watch } from 'vue';

import {
  Button,
  Descriptions,
  DescriptionsItem,
  Drawer,
  Switch,
} from 'ant-design-vue';

const props = defineProps<{
  item: ConfigItem | null;
  meta?: ConfigDeclaredKey;
  saving?: boolean;
}>();

const emit = defineEmits<{
  save: [value: string];
}>();

const open = defineModel<boolean>('open', { default: false });

const checked = ref(false);

watch(
  () => [open.value, props.item?.id, props.item?.value] as const,
  ([isOpen]) => {
    if (isOpen && props.item) {
      checked.value =
        props.item.value === true || props.item.value === 'true';
    }
  },
  { immediate: true },
);

const title = computed(() =>
  props.item ? `功能开关 · ${props.item.key}` : '功能开关',
);

function boolLabel(value?: unknown) {
  if (value === true || value === 'true') return '开启';
  if (value === false || value === 'false') return '关闭';
  return '—';
}

function formatTime(value?: null | string) {
  if (!value) return '—';
  return value.replace('T', ' ').replace(/\.\d+Z$/, '').slice(0, 16);
}

const relatedText = computed(() => {
  const keys = (props.meta?.related_keys ?? []).map(
    (key) => key.split('.').pop() ?? key,
  );
  return keys.length ? `开启后必须配置 ${keys.join('、')}。` : '';
});
</script>

<template>
  <Drawer v-model:open="open" :title="title" destroy-on-close width="480">
    <template v-if="item">
      <div class="mb-4 flex items-center justify-between">
        <div class="flex items-center gap-2">
          <Switch v-model:checked="checked" />
          <span class="text-sm">启用</span>
        </div>
        <span class="text-muted-foreground text-xs">
          版本 {{ item.version }}
        </span>
      </div>

      <Descriptions :column="1" size="small">
        <DescriptionsItem label="默认值">
          {{ boolLabel(meta?.default) }}
        </DescriptionsItem>
        <DescriptionsItem label="永久开关">
          {{ item.expires_at ? '否' : '是' }}
        </DescriptionsItem>
        <DescriptionsItem label="到期时间">
          {{ formatTime(item.expires_at) }}
        </DescriptionsItem>
        <DescriptionsItem label="描述">
          {{ item.description || '—' }}
        </DescriptionsItem>
      </Descriptions>

      <div class="mt-4">
        <div class="mb-1 text-sm font-medium">规则摘要</div>
        <div class="text-muted-foreground text-sm">
          {{ checked ? '全量开启。' : '全量关闭。' }}
        </div>
      </div>

      <div v-if="relatedText" class="mt-4">
        <div class="mb-1 text-sm font-medium">连带配置</div>
        <div class="text-muted-foreground text-sm">{{ relatedText }}</div>
      </div>
    </template>

    <template #footer>
      <div class="flex justify-between">
        <Button @click="open = false">取消</Button>
        <Button
          :loading="saving"
          type="primary"
          @click="emit('save', checked ? 'true' : 'false')"
        >
          保存
        </Button>
      </div>
    </template>
  </Drawer>
</template>
