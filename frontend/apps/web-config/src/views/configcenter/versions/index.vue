<script lang="ts" setup>
import type { TableColumnsType, TablePaginationConfig } from 'ant-design-vue';

import type {
  ConfigEnv,
  ConfigItem,
  ConfigItemVersion,
  ConfigNamespace,
} from '#/api';

import { computed, onMounted, reactive, ref, watch } from 'vue';
import { useRoute, useRouter } from 'vue-router';

import { Page } from '@vben/common-ui';

import {
  Alert,
  Button,
  Input,
  message,
  Modal,
  Select,
  Space,
  Table,
  Tag,
} from 'ant-design-vue';

import {
  archiveConfigItemApi,
  CONFIG_ENV_OPTIONS,
  getConfigItemApi,
  listConfigItemsApi,
  listConfigItemVersionsApi,
  listConfigNamespacesApi,
} from '#/api';

import {
  buildVersionsFilterQuery,
  isVersionsFilterQuerySame,
  pickItemId,
  resolveInitialEnv,
  resolveInitialNamespace,
  resolveNamespaceOrFallback,
} from './filter-query';

defineOptions({ name: 'ConfigCenterVersions' });

const route = useRoute();
const router = useRouter();

const ENV_VALUES = new Set(CONFIG_ENV_OPTIONS.map((item) => item.value));
const namespacesLoading = ref(false);

const env = ref<ConfigEnv>(resolveInitialEnv(route.query, ENV_VALUES));
const namespace = ref(resolveInitialNamespace(route.query));
const namespaces = ref<ConfigNamespace[]>([]);
const itemId = ref<string | undefined>();
const itemOptions = ref<{ label: string; value: string }[]>([]);
const currentItem = ref<ConfigItem | null>(null);
const loading = ref(false);
const rows = ref<ConfigItemVersion[]>([]);
const archiveOpen = ref(false);
const archiveReason = ref('');
const archiveSubmitting = ref(false);
const filtersReady = ref(false);
const loadError = ref('');

const pagination = reactive({
  current: 1,
  pageSize: 20,
  showSizeChanger: true,
  showTotal: (total: number) => `共 ${total} 条`,
  total: 0,
});

const columns: TableColumnsType<ConfigItemVersion> = [
  { dataIndex: 'version', title: '版本', width: 80 },
  {
    dataIndex: 'value',
    title: '数值',
    width: 160,
    customRender: ({ text }) => text ?? '—',
  },
  { dataIndex: 'change_summary', ellipsis: true, title: '说明' },
  { dataIndex: 'created_by', title: '操作人', width: 120 },
  { dataIndex: 'created_at', title: '时间', width: 180 },
];

const title = computed(() =>
  currentItem.value ? currentItem.value.key : '配置版本',
);

function shortTraceId() {
  return `tr-${Math.random().toString(16).slice(2, 8)}`;
}

function syncFiltersToQuery() {
  const filters = {
    env: env.value,
    itemId: itemId.value,
    namespace: namespace.value,
  };
  if (isVersionsFilterQuerySame(route.query, filters)) return;
  void router.replace({
    path: route.path,
    query: buildVersionsFilterQuery(route.query, filters),
  });
}

async function loadItems() {
  const data = await listConfigItemsApi({
    all: true,
    env: env.value,
    namespace: namespace.value,
  });
  itemOptions.value = data.items.map((item) => ({
    label: item.key,
    value: item.id,
  }));
  const queryId = typeof route.query.id === 'string' ? route.query.id : '';
  itemId.value = pickItemId(
    queryId,
    data.items.map((item) => item.id),
    itemId.value,
  );
}

async function loadVersions() {
  if (!itemId.value) {
    rows.value = [];
    currentItem.value = null;
    return;
  }
  loading.value = true;
  loadError.value = '';
  try {
    currentItem.value = await getConfigItemApi(itemId.value);
    const data = await listConfigItemVersionsApi(itemId.value, {
      page: pagination.current,
      pageSize: pagination.pageSize,
    });
    rows.value = data.items;
    pagination.total = data.total;
  } catch {
    rows.value = [];
    pagination.total = 0;
    loadError.value = `加载配置版本失败，请稍后重试。trace_id: ${shortTraceId()}`;
  } finally {
    loading.value = false;
  }
}

async function onRetry() {
  loadError.value = '';
  try {
    namespacesLoading.value = true;
    const data = await listConfigNamespacesApi();
    namespaces.value = data.items;
    namespace.value = resolveNamespaceOrFallback(namespace.value, data.items);
    await loadItems();
    await loadVersions();
  } catch {
    loadError.value = `加载配置项失败，请稍后重试。trace_id: ${shortTraceId()}`;
  } finally {
    namespacesLoading.value = false;
  }
}

function onTableChange(pager: TablePaginationConfig) {
  pagination.current = pager.current ?? 1;
  pagination.pageSize = pager.pageSize ?? 20;
  void loadVersions();
}

async function confirmArchive() {
  if (!currentItem.value) return;
  if (!archiveReason.value.trim()) {
    message.warning('请填写原因后再提交');
    return;
  }
  archiveSubmitting.value = true;
  try {
    await archiveConfigItemApi(currentItem.value.id, archiveReason.value);
    message.success('已归档');
    archiveOpen.value = false;
    archiveReason.value = '';
    await loadItems();
    await loadVersions();
  } catch (error) {
    message.error(error instanceof Error ? error.message : '归档失败');
  } finally {
    archiveSubmitting.value = false;
  }
}

watch([env, namespace], async () => {
  if (!filtersReady.value) return;
  itemId.value = undefined;
  pagination.current = 1;
  syncFiltersToQuery();
  try {
    await loadItems();
    await loadVersions();
  } catch {
    itemOptions.value = [];
    rows.value = [];
    currentItem.value = null;
    loadError.value = `加载配置项失败，请稍后重试。trace_id: ${shortTraceId()}`;
  }
});

watch(itemId, () => {
  pagination.current = 1;
  syncFiltersToQuery();
  void loadVersions();
});

onMounted(async () => {
  namespacesLoading.value = true;
  try {
    const data = await listConfigNamespacesApi();
    namespaces.value = data.items;
    namespace.value = resolveNamespaceOrFallback(namespace.value, data.items);
    await loadItems();
    await loadVersions();
  } catch {
    loadError.value = `加载配置项失败，请稍后重试。trace_id: ${shortTraceId()}`;
  } finally {
    namespacesLoading.value = false;
    filtersReady.value = true;
    syncFiltersToQuery();
  }
});
</script>

<template>
  <Page
    description="查看配置项历史版本；归档需填写原因（审计）。"
    :title="title"
  >
    <div class="bg-card mb-4 rounded-lg border p-4">
      <Space wrap>
        <Select
          v-model:value="env"
          :options="CONFIG_ENV_OPTIONS"
          class="w-[140px]"
        />
        <Select
          v-model:value="namespace"
          :options="
            namespaces.map((item) => ({
              label: item.title,
              value: item.namespace,
            }))
          "
          class="w-[180px]"
          :loading="namespacesLoading"
        />
        <Select
          v-model:value="itemId"
          :options="itemOptions"
          class="w-[280px]"
          placeholder="配置键"
          show-search
        />
        <Button
          :disabled="!currentItem || currentItem.status === 'archived'"
          danger
          @click="archiveOpen = true"
        >
          归档
        </Button>
      </Space>
      <div v-if="currentItem" class="text-muted-foreground mt-3 text-sm">
        <Space>
          <Tag color="success">{{ currentItem.status }}</Tag>
          <span>环境 {{ currentItem.env }}</span>
          <span>命名空间 {{ currentItem.namespace }}</span>
          <span>当前版本 {{ currentItem.current_version }}</span>
        </Space>
      </div>
    </div>

    <div class="bg-card rounded-lg border p-4">
      <Alert
        v-if="loadError"
        class="mb-3"
        show-icon
        type="error"
        :message="loadError"
      >
        <template #action>
          <Button size="small" type="link" @click="onRetry">重试</Button>
        </template>
      </Alert>
      <Table
        :columns="columns"
        :data-source="rows"
        :loading="loading"
        :pagination="pagination"
        row-key="id"
        size="middle"
        @change="onTableChange"
      >
        <template #bodyCell="{ column, text }">
          <template v-if="column.dataIndex === 'value'">
            <code class="font-mono text-xs">{{ text ?? '—' }}</code>
          </template>
          <template v-else-if="column.dataIndex === 'created_at'">
            {{
              String(text)
                .replace('T', ' ')
                .replace(/\.\d+Z$/, '')
                .slice(0, 16)
            }}
          </template>
        </template>
      </Table>
    </div>

    <Modal
      v-model:open="archiveOpen"
      :confirm-loading="archiveSubmitting"
      :ok-button-props="{ disabled: !archiveReason.trim() }"
      ok-text="确认归档"
      title="归档配置键"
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
  </Page>
</template>
