<script lang="ts" setup>
import type { TableColumnsType, TablePaginationConfig } from 'ant-design-vue';

import type {
  ConfigDeclaredKey,
  ConfigEnv,
  ConfigItem,
  ConfigNamespace,
  ConfigRelease,
  ConfigReleaseStatus,
} from '#/api';

import { computed, onMounted, reactive, ref, watch } from 'vue';
import { useRoute, useRouter } from 'vue-router';

import { Page } from '@vben/common-ui';

import {
  Alert,
  Button,
  Descriptions,
  DescriptionsItem,
  Drawer,
  Empty,
  Form,
  FormItem,
  Input,
  message,
  Modal,
  Select,
  Space,
  Table,
  Tag,
} from 'ant-design-vue';

import {
  cancelConfigReleaseApi,
  CONFIG_ENV_OPTIONS,
  CONFIG_RELEASE_STATUS_OPTIONS,
  createConfigReleaseApi,
  getConfigReleaseApi,
  listConfigDeclaredKeysApi,
  listConfigItemsApi,
  listConfigNamespacesApi,
  listConfigReleasesApi,
  publishConfigReleaseApi,
  rollbackConfigReleaseApi,
} from '#/api';

defineOptions({ name: 'ConfigCenterReleases' });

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

const route = useRoute();
const router = useRouter();

const ENV_VALUES = new Set(CONFIG_ENV_OPTIONS.map((item) => item.value));
const STATUS_VALUES = new Set(
  CONFIG_RELEASE_STATUS_OPTIONS.map((item) => item.value),
);

function queryText(key: string): string {
  const raw = route.query[key];
  if (typeof raw === 'string') return raw;
  if (Array.isArray(raw) && typeof raw[0] === 'string') return raw[0];
  return '';
}

function initialEnv(): ConfigEnv {
  const fromQuery = queryText('env') as ConfigEnv;
  return ENV_VALUES.has(fromQuery) ? fromQuery : 'dev';
}

function initialStatus(): ConfigReleaseStatus | undefined {
  const fromQuery = queryText('status') as ConfigReleaseStatus;
  return STATUS_VALUES.has(fromQuery) ? fromQuery : undefined;
}

const loading = ref(false);
const loadError = ref('');
const rows = ref<ConfigRelease[]>([]);
const env = ref<ConfigEnv>(initialEnv());
const namespace = ref<string | undefined>(queryText('namespace') || undefined);
const namespaces = ref<ConfigNamespace[]>([]);
const status = ref<ConfigReleaseStatus | undefined>(initialStatus());
const keyword = ref(queryText('keyword'));
const filtersReady = ref(false);

const pagination = reactive({
  current: 1,
  pageSize: 20,
  showSizeChanger: true,
  showTotal: (total: number) => `共 ${total} 条`,
  total: 0,
});

const createOpen = ref(false);
const createSubmitting = ref(false);
const createRefreshing = ref(false);
const createForm = reactive({
  description: '',
  env: 'dev' as ConfigEnv,
  name: '',
  namespace: 'platform',
});
const selectableItems = ref<ConfigItem[]>([]);
const declared = ref<ConfigDeclaredKey[]>([]);
const selectedIds = ref<string[]>([]);

const detailOpen = ref(false);
const detailLoading = ref(false);
const detail = ref<ConfigRelease | null>(null);

const publishOpen = ref(false);
const publishTarget = ref<ConfigRelease | null>(null);
const publishSubmitting = ref(false);
const cancelOpen = ref(false);
const cancelTarget = ref<ConfigRelease | null>(null);
const cancelReason = ref('');
const cancelSubmitting = ref(false);

const rollbackOpen = ref(false);
/** 当前生效单（回滚入口）；API path id 指向历史目标快照。 */
const rollbackActive = ref<ConfigRelease | null>(null);
const rollbackSelectedId = ref<string>();
const rollbackOptions = ref<{ label: string; value: string }[]>([]);
const rollbackLoading = ref(false);
const rollbackReason = ref('');
const rollbackSubmitting = ref(false);
/** `${env}/${namespace}` → 是否存在可回滚历史快照。 */
const rollbackAvailability = ref<Record<string, boolean>>({});

/** 与设计稿列宽对齐；窄屏靠 Table scroll.x 横向滚动，避免挤叠溢出 */
const TABLE_SCROLL_X = 1072;

const columns: TableColumnsType<ConfigRelease> = [
  { dataIndex: 'release_no', title: '编号', width: 80 },
  { dataIndex: 'name', ellipsis: true, title: '名称', width: 302 },
  { dataIndex: 'namespace', title: '命名空间', width: 120 },
  { dataIndex: 'strategy', title: '策略', width: 80 },
  { dataIndex: 'status', title: '状态', width: 90 },
  { dataIndex: 'items', title: '条目', width: 64 },
  { dataIndex: 'updated_at', title: '更新时间', width: 150 },
  { key: 'actions', fixed: 'right', title: '操作', width: 176 },
];

const createColumns: TableColumnsType<ConfigItem> = [
  { dataIndex: 'key', title: '配置键' },
  { dataIndex: 'reload_mode', title: '生效方式', width: 100 },
  { dataIndex: 'current_version', title: '版本', width: 72 },
  { dataIndex: 'value_type', title: '类型', width: 80 },
];

const selectionImpact = computed(() => {
  let hot = 0;
  let restart = 0;
  for (const id of selectedIds.value) {
    const item = selectableItems.value.find((row) => row.id === id);
    if (!item) continue;
    const meta = declared.value.find((key) => key.key === item.key);
    if (meta?.reload_mode === 'hot' || meta?.hot_whitelist) hot += 1;
    else restart += 1;
  }
  return { hot, restart, total: selectedIds.value.length };
});

function shortTraceId() {
  return `tr-${Math.random().toString(16).slice(2, 8)}`;
}

function statusColor(value: string) {
  if (value === 'active') return 'success';
  if (value === 'draft') return 'default';
  if (value === 'rolled_back') return 'warning';
  return 'default';
}

function statusLabel(value: string) {
  return (
    CONFIG_RELEASE_STATUS_OPTIONS.find((item) => item.value === value)?.label ??
    value
  );
}

function strategyLabel(value: string) {
  return value === 'all' ? '全量' : value;
}

function typeLabel(value: string) {
  return TYPE_LABELS[value] ?? value;
}

function impactLabel(item: ConfigItem) {
  const meta = declared.value.find((key) => key.key === item.key);
  return meta?.reload_mode === 'hot' || meta?.hot_whitelist ? '热更' : '需重启';
}

function formatTime(value: string) {
  return value
    .replace('T', ' ')
    .replace(/\.\d+Z$/, '')
    .slice(0, 16);
}

function rollbackScopeKey(envValue: string, namespaceValue: string) {
  return `${envValue}/${namespaceValue}`;
}

function canShowRollback(record: ConfigRelease) {
  return (
    record.status === 'active' &&
    !!rollbackAvailability.value[rollbackScopeKey(record.env, record.namespace)]
  );
}

function isRollbackCandidate(row: ConfigRelease, activeId: string) {
  if (row.id === activeId) return false;
  if (!row.published_at) return false;
  return row.status === 'superseded' || row.status === 'rolled_back';
}

async function refreshRollbackAvailability() {
  try {
    const data = await listConfigReleasesApi({
      env: env.value,
      namespace: namespace.value,
      page: 1,
      pageSize: 100,
    });
    const next: Record<string, boolean> = {};
    for (const row of data.items) {
      if (!row.published_at) continue;
      if (row.status !== 'superseded' && row.status !== 'rolled_back') continue;
      next[rollbackScopeKey(row.env, row.namespace)] = true;
    }
    rollbackAvailability.value = next;
  } catch {
    rollbackAvailability.value = {};
  }
}

function syncFiltersToQuery() {
  const nextQuery: Record<string, string> = {
    env: env.value,
  };
  if (namespace.value) nextQuery.namespace = namespace.value;
  if (status.value) nextQuery.status = status.value;
  const trimmed = keyword.value.trim();
  if (trimmed) nextQuery.keyword = trimmed;

  const same =
    queryText('env') === nextQuery.env &&
    queryText('namespace') === (nextQuery.namespace ?? '') &&
    queryText('status') === (nextQuery.status ?? '') &&
    queryText('keyword') === (nextQuery.keyword ?? '');
  if (same) return;

  void router.replace({ path: route.path, query: nextQuery });
}

async function load() {
  loading.value = true;
  loadError.value = '';
  try {
    const data = await listConfigReleasesApi({
      env: env.value,
      keyword: keyword.value.trim() || undefined,
      namespace: namespace.value,
      page: pagination.current,
      pageSize: pagination.pageSize,
      status: status.value,
    });
    rows.value = data.items;
    pagination.total = data.total;
    void refreshRollbackAvailability();
  } catch {
    rows.value = [];
    pagination.total = 0;
    rollbackAvailability.value = {};
    loadError.value = `读取失败，请稍后重试。trace_id: ${shortTraceId()}`;
  } finally {
    loading.value = false;
  }
}

function search() {
  pagination.current = 1;
  syncFiltersToQuery();
  void load();
}

function resetFilters() {
  namespace.value = undefined;
  status.value = undefined;
  keyword.value = '';
  search();
}

function onTableChange(pager: TablePaginationConfig) {
  pagination.current = pager.current ?? 1;
  pagination.pageSize = pager.pageSize ?? 20;
  void load();
}

function onCreateSelectionChange(keys: (number | string)[]) {
  selectedIds.value = keys.map(String);
}

async function refreshCreateItems() {
  createRefreshing.value = true;
  try {
    const [itemData, keyData] = await Promise.all([
      listConfigItemsApi({
        all: true,
        env: createForm.env,
        include_value: true,
        namespace: createForm.namespace,
        status: 'active',
      }),
      listConfigDeclaredKeysApi(createForm.namespace),
    ]);
    selectableItems.value = itemData.items;
    declared.value = keyData.items;
    const valid = new Set(itemData.items.map((item) => item.id));
    selectedIds.value = selectedIds.value.filter((id) => valid.has(id));
  } finally {
    createRefreshing.value = false;
  }
}

async function openCreate() {
  createForm.env = env.value;
  createForm.namespace = namespace.value || 'platform';
  createForm.name = '';
  createForm.description = '';
  selectedIds.value = [];
  createOpen.value = true;
  await refreshCreateItems();
}

async function submitCreate() {
  if (!createForm.name.trim()) {
    message.warning('请填写发布名称');
    return;
  }
  if (selectedIds.value.length === 0) {
    message.warning('请至少勾选一个配置键');
    return;
  }
  createSubmitting.value = true;
  try {
    await createConfigReleaseApi({
      description: createForm.description,
      env: createForm.env,
      entries: selectedIds.value.flatMap((id) => {
        const item = selectableItems.value.find((row) => row.id === id);
        if (!item) return [];
        return [{ item_id: id, item_version: item.current_version }];
      }),
      name: createForm.name.trim(),
      namespace: createForm.namespace,
      strategy: 'all',
    });
    message.success('已创建发布单');
    createOpen.value = false;
    await load();
  } catch (error) {
    message.error(error instanceof Error ? error.message : '创建失败');
  } finally {
    createSubmitting.value = false;
  }
}

async function openDetail(record: ConfigRelease) {
  detailOpen.value = true;
  detailLoading.value = true;
  detail.value = null;
  try {
    detail.value = await getConfigReleaseApi(record.id);
  } catch {
    message.error('读取发布单详情失败');
    detailOpen.value = false;
  } finally {
    detailLoading.value = false;
  }
}

function openPublish(record: ConfigRelease) {
  publishTarget.value = record;
  publishOpen.value = true;
}

function openCancel(record: ConfigRelease) {
  cancelTarget.value = record;
  cancelReason.value = '';
  cancelOpen.value = true;
}

async function confirmCancel() {
  if (!cancelTarget.value) return;
  const reason = cancelReason.value.trim();
  if (!reason) {
    message.warning('请填写取消原因后再提交');
    return;
  }
  cancelSubmitting.value = true;
  try {
    await cancelConfigReleaseApi(cancelTarget.value.id, { reason });
    message.success('草稿发布单已取消');
    cancelOpen.value = false;
    detailOpen.value = false;
    await load();
  } catch (error) {
    message.error(error instanceof Error ? error.message : '取消发布单失败');
  } finally {
    cancelSubmitting.value = false;
  }
}

async function confirmPublish() {
  if (!publishTarget.value) return;
  publishSubmitting.value = true;
  try {
    await publishConfigReleaseApi(publishTarget.value.id);
    message.success('已发布，操作写入审计');
    publishOpen.value = false;
    detailOpen.value = false;
    await load();
  } catch (error) {
    message.error(error instanceof Error ? error.message : '发布失败');
  } finally {
    publishSubmitting.value = false;
  }
}

async function openRollback(record: ConfigRelease) {
  rollbackActive.value = record;
  rollbackReason.value = '';
  rollbackSelectedId.value = undefined;
  rollbackOptions.value = [];
  rollbackLoading.value = true;
  rollbackOpen.value = true;
  try {
    const data = await listConfigReleasesApi({
      env: record.env,
      namespace: record.namespace,
      page: 1,
      pageSize: 100,
    });
    const candidates = data.items
      .filter((row) => isRollbackCandidate(row, record.id))
      .toSorted((a, b) => {
        const ta = a.published_at ?? a.updated_at;
        const tb = b.published_at ?? b.updated_at;
        return tb.localeCompare(ta);
      });
    rollbackOptions.value = candidates.map((row) => ({
      label: `R-${row.release_no} · ${row.name} · ${formatTime(row.published_at ?? row.updated_at)}`,
      value: row.id,
    }));
    const preferred =
      candidates.find((row) => row.status === 'superseded') ?? candidates[0];
    rollbackSelectedId.value = preferred?.id;
    if (candidates.length === 0) {
      message.warning('没有可回滚的历史快照');
      rollbackOpen.value = false;
    }
  } catch (error) {
    message.error(error instanceof Error ? error.message : '加载回滚目标失败');
    rollbackOpen.value = false;
  } finally {
    rollbackLoading.value = false;
  }
}

async function confirmRollback() {
  if (!rollbackSelectedId.value) {
    message.warning('请选择回滚目标');
    return;
  }
  if (!rollbackReason.value.trim()) {
    message.warning('请填写原因后再提交');
    return;
  }
  rollbackSubmitting.value = true;
  try {
    // path id 是要恢复的历史快照，不是当前生效单
    await rollbackConfigReleaseApi(rollbackSelectedId.value, {
      reason: rollbackReason.value,
    });
    message.success('已回滚');
    rollbackOpen.value = false;
    detailOpen.value = false;
    await load();
  } catch (error) {
    message.error(error instanceof Error ? error.message : '回滚失败');
  } finally {
    rollbackSubmitting.value = false;
  }
}

watch([env, namespace], () => {
  if (!filtersReady.value) return;
  pagination.current = 1;
  syncFiltersToQuery();
  void load();
});

onMounted(async () => {
  try {
    const data = await listConfigNamespacesApi();
    namespaces.value = data.items;
  } catch {
    namespaces.value = [];
  }
  syncFiltersToQuery();
  filtersReady.value = true;
  await load();
});
</script>

<template>
  <Page>
    <div class="flex flex-col gap-3">
      <div class="flex items-start justify-between gap-3">
        <div class="min-w-0">
          <h1 class="text-lg font-medium leading-none">发布单</h1>
          <p class="text-muted-foreground mt-2 text-xs leading-relaxed">
            按环境与命名空间把配置项版本打成不可变快照，发布后切换生效指针；异常时回滚历史快照。
          </p>
        </div>
        <Button class="shrink-0" type="primary" @click="openCreate">
          新建发布单
        </Button>
      </div>

      <div class="bg-card rounded-lg border p-4">
        <div class="mb-3 flex flex-wrap items-center gap-3">
          <Select
            v-model:value="env"
            :options="CONFIG_ENV_OPTIONS"
            style="width: 180px"
          />
          <Select
            v-model:value="namespace"
            allow-clear
            :options="
              namespaces.map((item) => ({
                label: item.title,
                value: item.namespace,
              }))
            "
            placeholder="命名空间"
            style="width: 180px"
          />
          <Select
            v-model:value="status"
            allow-clear
            :options="CONFIG_RELEASE_STATUS_OPTIONS"
            placeholder="状态"
            style="width: 180px"
          />
          <Input
            v-model:value="keyword"
            allow-clear
            placeholder="名称"
            style="width: 180px"
            @press-enter="search"
          />
          <Button type="primary" @click="search">查询</Button>
          <Button @click="resetFilters">重置</Button>
        </div>

        <Alert
          v-if="loadError"
          class="mb-3"
          show-icon
          type="error"
          :message="loadError"
        >
          <template #action>
            <Button size="small" type="link" @click="load">重试</Button>
          </template>
        </Alert>

        <Table
          v-else
          :columns="columns"
          :data-source="rows"
          :loading="loading"
          :locale="{ emptyText: '暂无发布单' }"
          :pagination="pagination"
          :scroll="{ x: TABLE_SCROLL_X }"
          row-key="id"
          size="middle"
          @change="onTableChange"
        >
          <template #emptyText>
            <Empty description="暂无发布单">
              <template #description>
                <div>暂无发布单</div>
                <div class="text-muted-foreground mt-1 text-xs">
                  选择配置项版本后创建发布单
                </div>
              </template>
              <Button type="primary" @click="openCreate">新建发布单</Button>
            </Empty>
          </template>
          <template #bodyCell="{ column, record, text }">
            <template v-if="column.dataIndex === 'release_no'">
              R-{{ record.release_no }}
            </template>
            <template v-else-if="column.dataIndex === 'strategy'">
              {{ strategyLabel(String(text)) }}
            </template>
            <template v-else-if="column.dataIndex === 'status'">
              <Tag :bordered="false" :color="statusColor(String(text))">
                {{ statusLabel(String(text)) }}
              </Tag>
            </template>
            <template v-else-if="column.dataIndex === 'items'">
              {{ record.item_count ?? record.items?.length ?? 0 }}
            </template>
            <template v-else-if="column.dataIndex === 'updated_at'">
              {{ formatTime(String(text)) }}
            </template>
            <template v-else-if="column.key === 'actions'">
              <Space>
                <Button
                  type="link"
                  @click="openDetail(record as ConfigRelease)"
                >
                  详情
                </Button>
                <Button
                  v-if="record.status === 'draft'"
                  type="link"
                  @click="openPublish(record as ConfigRelease)"
                >
                  发布
                </Button>
                <Button
                  v-if="record.status === 'draft'"
                  danger
                  type="link"
                  @click="openCancel(record as ConfigRelease)"
                >
                  取消
                </Button>
                <Button
                  v-else-if="canShowRollback(record as ConfigRelease)"
                  type="link"
                  @click="openRollback(record as ConfigRelease)"
                >
                  回滚
                </Button>
              </Space>
            </template>
          </template>
        </Table>
      </div>
    </div>

    <Modal
      v-model:open="createOpen"
      :confirm-loading="createSubmitting"
      destroy-on-close
      :footer="null"
      title="新建发布单（全量）"
      :width="800"
    >
      <Form layout="vertical">
        <div class="grid grid-cols-2 gap-4">
          <div>
            <FormItem label="环境" required>
              <Select
                v-model:value="createForm.env"
                :options="CONFIG_ENV_OPTIONS"
              />
            </FormItem>
            <FormItem label="命名空间" required>
              <Select
                v-model:value="createForm.namespace"
                :options="
                  namespaces.map((item) => ({
                    label: item.title,
                    value: item.namespace,
                  }))
                "
              />
            </FormItem>
          </div>
          <div>
            <FormItem label="发布名称" required>
              <Input v-model:value="createForm.name" />
            </FormItem>
            <FormItem label="说明">
              <Input v-model:value="createForm.description" />
            </FormItem>
          </div>
        </div>

        <div class="mb-2 flex items-center justify-between">
          <div class="text-sm font-medium">选择配置键（须已有版本）</div>
          <Button :loading="createRefreshing" @click="refreshCreateItems">
            按表单环境刷新
          </Button>
        </div>
        <div class="text-muted-foreground mb-2 text-xs">
          已选 {{ selectionImpact.total }} 项：热更 {{ selectionImpact.hot }} /
          需重启
          {{ selectionImpact.restart }}
        </div>
        <Table
          :columns="createColumns"
          :data-source="selectableItems"
          :loading="createRefreshing"
          :pagination="false"
          :row-selection="{
            selectedRowKeys: selectedIds,
            onChange: onCreateSelectionChange,
          }"
          row-key="id"
          size="small"
        >
          <template #bodyCell="{ column, record, text }">
            <template v-if="column.dataIndex === 'key'">
              <code class="font-mono text-xs">{{ text }}</code>
            </template>
            <template v-else-if="column.dataIndex === 'reload_mode'">
              <Tag :bordered="false">
                {{ impactLabel(record as ConfigItem) }}
              </Tag>
            </template>
            <template v-else-if="column.dataIndex === 'value_type'">
              {{ typeLabel(String(text)) }}
            </template>
          </template>
        </Table>
      </Form>
      <div class="mt-4 flex justify-between">
        <Button @click="createOpen = false">取消</Button>
        <Button
          :loading="createSubmitting"
          type="primary"
          @click="submitCreate"
        >
          创建
        </Button>
      </div>
    </Modal>

    <Drawer
      v-model:open="detailOpen"
      destroy-on-close
      title="发布单详情"
      width="480"
    >
      <template v-if="detail">
        <Descriptions :column="1" size="small">
          <DescriptionsItem label="编号">
            R-{{ detail.release_no }}
          </DescriptionsItem>
          <DescriptionsItem label="名称">{{ detail.name }}</DescriptionsItem>
          <DescriptionsItem label="环境">{{ detail.env }}</DescriptionsItem>
          <DescriptionsItem label="命名空间">
            {{ detail.namespace }}
          </DescriptionsItem>
          <DescriptionsItem label="策略">
            {{ strategyLabel(detail.strategy) }}
          </DescriptionsItem>
          <DescriptionsItem label="状态">
            <Tag :bordered="false" :color="statusColor(detail.status)">
              {{ statusLabel(detail.status) }}
            </Tag>
          </DescriptionsItem>
          <DescriptionsItem label="说明">
            {{ detail.description || '—' }}
          </DescriptionsItem>
          <DescriptionsItem label="更新时间">
            {{ formatTime(detail.updated_at) }}
          </DescriptionsItem>
        </Descriptions>
        <div class="mb-2 mt-4 text-sm font-medium">快照条目</div>
        <div
          v-for="entry in detail.items ?? []"
          :key="entry.item_id"
          class="mb-2 rounded-md border px-3 py-2"
        >
          <code class="font-mono text-xs">{{ entry.config_key }}</code>
          <div class="text-muted-foreground text-xs">
            v{{ entry.item_version }}
          </div>
        </div>
      </template>
      <div v-else-if="detailLoading" class="text-muted-foreground text-sm">
        加载中…
      </div>
      <template #footer>
        <div class="flex justify-between">
          <Button @click="detailOpen = false">关闭</Button>
          <Space>
            <Button
              v-if="detail?.status === 'draft'"
              type="primary"
              @click="detail && openPublish(detail)"
            >
              发布
            </Button>
            <Button
              v-if="detail?.status === 'draft'"
              danger
              @click="detail && openCancel(detail)"
            >
              取消草稿
            </Button>
            <Button
              v-else-if="detail && canShowRollback(detail)"
              type="primary"
              @click="detail && openRollback(detail)"
            >
              回滚
            </Button>
          </Space>
        </div>
      </template>
    </Drawer>

    <Modal
      v-model:open="publishOpen"
      :confirm-loading="publishSubmitting"
      ok-text="发布"
      :title="`确认发布：R-${publishTarget?.release_no ?? ''}`"
      :width="420"
      @ok="confirmPublish"
    >
      <p>
        确认全量发布？发布后实例将在刷新周期内切换到该快照。无审批环节；操作写入审计。
      </p>
      <div class="bg-muted mt-3 rounded-md px-3 py-2 font-mono text-xs">
        {{ publishTarget?.name }} · 全量 ·
        {{ publishTarget?.items?.length ?? 0 }} 个键
      </div>
    </Modal>

    <Modal
      v-model:open="cancelOpen"
      :confirm-loading="cancelSubmitting"
      :ok-button-props="{ disabled: !cancelReason.trim() }"
      ok-text="取消草稿"
      :title="`取消发布单：R-${cancelTarget?.release_no ?? ''}`"
      :width="420"
      @ok="confirmCancel"
    >
      <p class="text-muted-foreground mb-3 text-sm">
        取消后草稿不可恢复；取消原因将写入审计记录。
      </p>
      <Form layout="vertical">
        <FormItem label="取消原因" required>
          <Input.TextArea
            v-model:value="cancelReason"
            :rows="3"
            :maxlength="512"
            placeholder="请填写取消原因"
          />
        </FormItem>
      </Form>
    </Modal>

    <Modal
      v-model:open="rollbackOpen"
      :confirm-loading="rollbackSubmitting || rollbackLoading"
      :ok-button-props="{
        disabled:
          rollbackLoading || !rollbackSelectedId || !rollbackReason.trim(),
      }"
      ok-text="确认回滚"
      :title="`回滚发布单：R-${rollbackActive?.release_no ?? ''}`"
      :width="420"
      @ok="confirmRollback"
    >
      <p class="text-muted-foreground mb-3 text-sm">
        选择要恢复的历史快照；确认后会生成新发布单并切换生效指针，当前生效单标记为已回滚。
      </p>
      <Form layout="vertical">
        <FormItem label="回滚目标" required>
          <Select
            v-model:value="rollbackSelectedId"
            :loading="rollbackLoading"
            :options="rollbackOptions"
            placeholder="选择历史快照"
            style="width: 100%"
          />
        </FormItem>
        <FormItem label="原因" required>
          <Input.TextArea
            v-model:value="rollbackReason"
            :rows="3"
            placeholder="请填写原因"
          />
        </FormItem>
      </Form>
    </Modal>
  </Page>
</template>
