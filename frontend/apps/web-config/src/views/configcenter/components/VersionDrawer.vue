<script lang="ts" setup>
import type { ConfigItem, ConfigItemVersion } from '#/api';

import { computed, ref, watch } from 'vue';

import {
  Button,
  Descriptions,
  DescriptionsItem,
  Drawer,
  Empty,
  Input,
  message,
  Modal,
  Space,
  Tag,
} from 'ant-design-vue';

import { archiveConfigItemApi, listConfigItemVersionsApi } from '#/api';

const props = defineProps<{
  item: ConfigItem | null;
}>();

const emit = defineEmits<{
  archived: [];
}>();

const open = defineModel<boolean>('open', { default: false });

const TYPE_LABELS: Record<string, string> = {
  array: '列表',
  bool: '开关',
  duration: '时长',
  int: '整数',
  json: 'JSON',
  map: '映射',
  number: '数值',
  object: '对象',
  string: '字符串',
};

function formatValue(value: unknown) {
  if (value === undefined || value === null) return '—';
  if (typeof value === 'string') return value;
  return JSON.stringify(value);
}

const loading = ref(false);
const rows = ref<ConfigItemVersion[]>([]);

const viewOpen = ref(false);
const viewTarget = ref<ConfigItemVersion | null>(null);

const compareOpen = ref(false);
const compareLeft = ref<ConfigItemVersion | null>(null);
const compareRight = ref<ConfigItemVersion | null>(null);

const archiveOpen = ref(false);
const archiveReason = ref('');
const archiveSubmitting = ref(false);

const title = computed(() =>
  props.item ? `版本 · ${props.item.key}` : '版本',
);

function typeLabel(value: string) {
  return TYPE_LABELS[value] ?? value;
}

function shortHash(hash: string) {
  if (!hash) return '—';
  if (hash.length <= 12) return hash;
  return `${hash.slice(0, 8)}…${hash.slice(-2)}`;
}

function formatTime(value: string) {
  return value
    .replace('T', ' ')
    .replace(/\.\d+Z$/, '')
    .slice(0, 16);
}

function statusOf(row: ConfigItemVersion) {
  if (!props.item) return '历史';
  return row.version === props.item.current_version ? '当前' : '历史';
}

async function loadVersions() {
  if (!props.item) {
    rows.value = [];
    return;
  }
  loading.value = true;
  try {
    const data = await listConfigItemVersionsApi(props.item.id, {
      page: 1,
      pageSize: 50,
    });
    rows.value = data.items;
  } finally {
    loading.value = false;
  }
}

watch(
  () => [open.value, props.item?.id] as const,
  ([isOpen]) => {
    if (isOpen && props.item) {
      void loadVersions();
    }
  },
);

function openView(row: ConfigItemVersion) {
  viewTarget.value = row;
  viewOpen.value = true;
}

function openCompare(row: ConfigItemVersion) {
  compareRight.value = row;
  compareLeft.value =
    rows.value.find((item) => item.version === row.version + 1) ??
    rows.value.find((item) => item.version !== row.version) ??
    null;
  compareOpen.value = true;
}

function openArchive() {
  archiveReason.value = '';
  archiveOpen.value = true;
}

async function confirmArchive() {
  if (!props.item) return;
  if (!archiveReason.value.trim()) {
    message.warning('请填写原因后再提交');
    return;
  }
  archiveSubmitting.value = true;
  try {
    await archiveConfigItemApi(props.item.id, archiveReason.value);
    message.success('已归档');
    archiveOpen.value = false;
    open.value = false;
    emit('archived');
  } catch (error) {
    message.error(error instanceof Error ? error.message : '归档失败');
  } finally {
    archiveSubmitting.value = false;
  }
}
</script>

<template>
  <Drawer v-model:open="open" :title="title" destroy-on-close width="480">
    <template v-if="item">
      <p class="text-muted-foreground mb-3 text-xs leading-relaxed">
        编辑在配置项列表完成；此处只读版本历史。查看/对比用居中弹窗，不叠第二抽屉。
      </p>

      <Descriptions :column="1" size="small" class="mb-4">
        <DescriptionsItem label="环境">{{ item.env }}</DescriptionsItem>
        <DescriptionsItem label="命名空间">
          {{ item.namespace }}
        </DescriptionsItem>
        <DescriptionsItem label="当前版本">
          {{ item.current_version }}
        </DescriptionsItem>
        <DescriptionsItem label="类型">
          {{ typeLabel(item.value_type) }}
        </DescriptionsItem>
        <DescriptionsItem label="状态">
          <Tag
            :bordered="false"
            :color="item.status === 'active' ? 'success' : undefined"
          >
            {{
              item.status === 'active'
                ? '生效'
                : item.status === 'draft'
                  ? '草稿'
                  : item.status === 'archived'
                    ? '归档'
                    : item.status
            }}
          </Tag>
        </DescriptionsItem>
      </Descriptions>

      <div v-if="loading" class="text-muted-foreground text-sm">加载中…</div>
      <Empty v-else-if="!rows.length" description="暂无版本记录" />
      <div v-else class="flex flex-col gap-2">
        <div
          v-for="row in rows"
          :key="row.id"
          class="rounded-lg border px-3 py-2"
        >
          <div class="mb-1 flex items-center gap-2">
            <span class="font-mono text-sm font-medium">{{ row.version }}</span>
            <Tag
              :bordered="false"
              :color="statusOf(row) === '当前' ? 'success' : undefined"
            >
              {{ statusOf(row) }}
            </Tag>
            <code class="text-muted-foreground font-mono text-xs">
              {{ shortHash(row.value_hash) }}
            </code>
          </div>
          <div class="text-muted-foreground mb-2 text-xs">
            {{ row.change_summary || '—' }} · {{ row.created_by }} ·
            {{ formatTime(row.created_at) }}
          </div>
          <div class="flex justify-end">
            <Space>
              <Button type="link" @click="openView(row)">查看</Button>
              <Button type="link" @click="openCompare(row)">对比</Button>
            </Space>
          </div>
        </div>
      </div>
    </template>

    <template #footer>
      <div class="flex justify-between">
        <Button @click="open = false">关闭</Button>
        <Button
          :disabled="!item || item.status === 'archived'"
          danger
          type="link"
          @click="openArchive"
        >
          归档
        </Button>
      </div>
    </template>
  </Drawer>

  <Modal
    v-model:open="viewOpen"
    :footer="null"
    :title="`查看版本：v${viewTarget?.version ?? ''}`"
    :width="420"
  >
    <Descriptions v-if="viewTarget" :column="1" size="small">
      <DescriptionsItem label="哈希">
        <code class="font-mono text-xs">{{ viewTarget.value_hash }}</code>
      </DescriptionsItem>
      <DescriptionsItem label="摘要">
        {{ viewTarget.change_summary || '—' }}
      </DescriptionsItem>
      <DescriptionsItem label="作者">
        {{ viewTarget.created_by }}
      </DescriptionsItem>
      <DescriptionsItem label="时间">
        {{ formatTime(viewTarget.created_at) }}
      </DescriptionsItem>
      <DescriptionsItem label="数值">
        <code class="font-mono text-xs">{{
          formatValue(viewTarget.value)
        }}</code>
      </DescriptionsItem>
    </Descriptions>
  </Modal>

  <Modal
    v-model:open="compareOpen"
    :footer="null"
    :title="`对比版本：v${compareLeft?.version ?? '—'} ↔ v${compareRight?.version ?? '—'}`"
    :width="420"
  >
    <div class="grid grid-cols-2 gap-3 text-xs">
      <div class="rounded-md border p-3">
        <div class="mb-2 font-medium">v{{ compareLeft?.version ?? '—' }}</div>
        <div class="text-muted-foreground mb-1">
          {{ compareLeft?.change_summary || '—' }}
        </div>
        <code class="font-mono">{{ formatValue(compareLeft?.value) }}</code>
      </div>
      <div class="rounded-md border p-3">
        <div class="mb-2 font-medium">v{{ compareRight?.version ?? '—' }}</div>
        <div class="text-muted-foreground mb-1">
          {{ compareRight?.change_summary || '—' }}
        </div>
        <code class="font-mono">{{ formatValue(compareRight?.value) }}</code>
      </div>
    </div>
  </Modal>

  <Modal
    v-model:open="archiveOpen"
    :confirm-loading="archiveSubmitting"
    :ok-button-props="{ disabled: !archiveReason.trim() }"
    ok-text="确认归档"
    :title="`归档配置键：${item?.key ?? ''}`"
    :width="420"
    @ok="confirmArchive"
  >
    <p class="text-muted-foreground mb-3 text-sm">
      归档后不再出现在默认可编辑列表；历史版本保留。请填写归档原因，该原因将写入审计记录。
    </p>
    <Input.TextArea
      v-model:value="archiveReason"
      :rows="3"
      placeholder="请填写原因"
    />
  </Modal>
</template>
