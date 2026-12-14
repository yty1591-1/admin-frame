<script lang="ts" setup>
import type {
  ConfigDeclaredKey,
  ConfigEnv,
  ConfigItem,
  ConfigItemStatus,
  ConfigNamespace,
  ConfigSecret,
} from '#/api';

import { computed, nextTick, onMounted, reactive, ref, watch } from 'vue';
import { useRoute, useRouter } from 'vue-router';

import { Page } from '@vben/common-ui';
import { ChevronDown } from '@vben/icons';

import {
  Alert,
  Button,
  Drawer,
  Empty,
  Form,
  FormItem,
  Input,
  InputNumber,
  message,
  Modal,
  Pagination,
  Select,
  Skeleton,
  Switch,
  Tag,
} from 'ant-design-vue';

import {
  CONFIG_ENV_OPTIONS,
  CONFIG_ITEM_STATUS_OPTIONS,
  createConfigItemApi,
  getConfigItemApi,
  listConfigDeclaredKeysApi,
  listConfigItemsApi,
  listConfigNamespacesApi,
  listConfigSecretsApi,
  updateConfigItemValueApi,
} from '#/api';
import { isConflict } from '#/api/errors';

import ArrayValueEditor from '../components/ArrayValueEditor.vue';
import FlagDrawer from '../components/FlagDrawer.vue';
import MapValueEditor from '../components/MapValueEditor.vue';
import ObjectValueEditor from '../components/ObjectValueEditor.vue';
import SecretDrawer from '../components/SecretDrawer.vue';
import VersionDrawer from '../components/VersionDrawer.vue';

defineOptions({ name: 'ConfigCenterItems' });

type TreeRow =
  | { group: string; item: ConfigItem; kind: 'item'; name: string }
  | { group: string; kind: 'secret'; name: string; secret: ConfigSecret };

const route = useRoute();
const router = useRouter();

const ENV_VALUES = new Set(CONFIG_ENV_OPTIONS.map((item) => item.value));
const STATUS_VALUES = new Set(CONFIG_ITEM_STATUS_OPTIONS.map((i) => i.value));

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

const STRUCTURED_TYPES = new Set(['array', 'map', 'object']);

function draftFromValue(value: unknown, valueType?: string): unknown {
  if (valueType === 'bool') {
    if (value === undefined || value === null) return false;
    return value === true || value === 'true';
  }
  if (
    valueType === 'array' ||
    valueType === 'map' ||
    valueType === 'object' ||
    valueType === 'json'
  ) {
    if (value === undefined || value === null) {
      if (valueType === 'array') return [];
      if (valueType === 'map' || valueType === 'object') return {};
      return null;
    }
    return value;
  }
  if (value === undefined || value === null) return '';
  if (typeof value === 'string') return value;
  if (typeof value === 'number') return String(value);
  return String(value);
}

function isBoolOn(value: unknown) {
  return value === true || value === 'true';
}

const STATUS_TAGS: Record<string, { color?: string; label: string }> = {
  active: { color: 'success', label: '生效' },
  archived: { label: '归档' },
  deprecated: { color: 'warning', label: '废弃' },
  draft: { label: '草稿' },
};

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

function initialStatus(): ConfigItemStatus | undefined {
  const fromQuery = queryText('status') as ConfigItemStatus;
  return STATUS_VALUES.has(fromQuery) ? fromQuery : undefined;
}

const env = ref<ConfigEnv>(initialEnv());
const namespace = ref(queryText('namespace') || 'platform');
const status = ref<ConfigItemStatus | undefined>(initialStatus());
const keyword = ref(queryText('keyword'));
const filtersReady = ref(false);
const loading = ref(false);
const loadError = ref('');
const namespaces = ref<ConfigNamespace[]>([]);
const items = ref<ConfigItem[]>([]);
const secrets = ref<ConfigSecret[]>([]);
const declared = ref<ConfigDeclaredKey[]>([]);
const drafts = reactive<Record<string, unknown>>({});

/** 标量表单控件只绑定字符串草稿，不把复合值压成 JSON 文本。 */
function draftAsText(id: string): string {
  const value = drafts[id];
  if (typeof value === 'string') return value;
  if (typeof value === 'number') return String(value);
  return '';
}

function setDraftText(id: string, value: null | number | string | undefined) {
  drafts[id] = value === null || value === undefined ? '' : String(value);
}

const savingId = ref<null | string>(null);
const collapsed = reactive<Record<string, boolean>>({});

const page = ref(1);
const pageSize = ref(20);

const createOpen = ref(false);
const createSubmitting = ref(false);
const createForm = reactive({
  change_summary: '首次登记',
  description: '',
  key: '',
  owner: 'ops',
  value: '',
});

const conflictOpen = ref(false);
const conflictMessage = ref('');

const jsonOpen = ref(false);
const jsonTarget = ref<ConfigItem | null>(null);
const jsonDraft = ref('');
const jsonError = ref('');

const structuredOpen = ref(false);
const structuredTarget = ref<ConfigItem | null>(null);
const structuredDraft = ref<unknown>(null);
const structuredError = ref('');
const structuredEditorRef = ref<null | { error?: string }>(null);

const secretOpen = ref(false);
const activeSecret = ref<ConfigSecret | null>(null);
const secretDrawerRef = ref<InstanceType<typeof SecretDrawer> | null>(null);

const flagOpen = ref(false);
const activeFlag = ref<ConfigItem | null>(null);

const versionOpen = ref(false);
const activeVersionItem = ref<ConfigItem | null>(null);

function metaOf(key: string): ConfigDeclaredKey | undefined {
  return declared.value.find((row) => row.key === key);
}

function splitKey(key: string) {
  const parts = key.split('.');
  if (parts.length < 2) return { group: 'other', name: key };
  return {
    group: parts.slice(0, -1).join('.'),
    name: parts[parts.length - 1] ?? key,
  };
}

const allRows = computed<TreeRow[]>(() => {
  const rows: TreeRow[] = items.value.map((item) => ({
    ...splitKey(item.key),
    item,
    kind: 'item',
  }));
  const kw = keyword.value.trim().toLowerCase();
  for (const secret of secrets.value) {
    if (status.value && secret.status !== status.value) continue;
    if (
      kw &&
      !secret.name.toLowerCase().includes(kw) &&
      !secret.description.toLowerCase().includes(kw)
    ) {
      continue;
    }
    rows.push({ ...splitKey(secret.name), kind: 'secret', secret });
  }
  rows.sort((a, b) => a.group.localeCompare(b.group));
  return rows;
});

const pagedGroups = computed(() => {
  const start = (page.value - 1) * pageSize.value;
  const slice = allRows.value.slice(start, start + pageSize.value);
  const map = new Map<string, TreeRow[]>();
  for (const row of slice) {
    const list = map.get(row.group) ?? [];
    list.push(row);
    map.set(row.group, list);
  }
  return [...map.entries()].map(([name, rows]) => ({ name, rows }));
});

const createKeyOptions = computed(() => {
  const existing = new Set(items.value.map((item) => item.key));
  return declared.value
    .filter((key) => !key.sensitive && !existing.has(key.key))
    .map((key) => ({ label: key.key, value: key.key }));
});

/** 开关草稿为开时，其 related_keys 视为当前必须配置的键 */
const requiredRelatedKeys = computed(() => {
  const required = new Map<string, string>();
  for (const item of items.value) {
    if (item.value_type !== 'bool') continue;
    if (!isBoolOn(drafts[item.id])) continue;
    for (const related of metaOf(item.key)?.related_keys ?? []) {
      required.set(related, item.key);
    }
  }
  return required;
});

function requiredBySource(item: ConfigItem): string | undefined {
  return requiredRelatedKeys.value.get(item.key);
}

function isDraftEmpty(item: ConfigItem): boolean {
  if (item.value_type === 'bool') return false;
  if (STRUCTURED_TYPES.has(item.value_type) || item.value_type === 'json') {
    return isEmptyValue(drafts[item.id] ?? item.value);
  }
  return draftAsText(item.id).trim().length === 0;
}

/** 被开关要求必填且当前草稿为空 */
function isRelatedEmpty(item: ConfigItem): boolean {
  return !!requiredBySource(item) && isDraftEmpty(item);
}

function relatedCallout(item: ConfigItem): string {
  if (item.value_type !== 'bool' || !isBoolOn(drafts[item.id])) return '';
  const keys = metaOf(item.key)?.related_keys ?? [];
  if (keys.length === 0) return '';
  return `开启后必须配置 ${keys.map((key) => splitKey(key).name).join('、')}。`;
}

function structuredActionLabel(type: string) {
  if (type === 'array') return '编辑列表';
  if (type === 'map') return '编辑映射';
  if (type === 'object') return '编辑对象';
  return '编辑';
}

function missingRelatedKeys(switchItem: ConfigItem): string[] {
  return (metaOf(switchItem.key)?.related_keys ?? []).filter((key) => {
    const target = items.value.find((row) => row.key === key);
    return !target || isDraftEmpty(target);
  });
}

function enumOptions(item: ConfigItem) {
  return (metaOf(item.key)?.enum ?? []).map((value) => ({
    label: value,
    value,
  }));
}

function secretAction(secret: ConfigSecret) {
  if (secret.algorithm === 'rsa-pem') return '轮换密钥对';
  if (secret.algorithm === 'fcm-sa-json') return '上传凭据';
  return '轮换';
}

function secretAlgoLabel(secret: ConfigSecret) {
  if (secret.algorithm === 'random-bytes') return '随机字节';
  return secret.algorithm;
}

function secretConfigured(secret: ConfigSecret) {
  return !!secret.active_version;
}

function statusTag(value: string) {
  return STATUS_TAGS[value] ?? { label: value };
}

function isRowActive(row: TreeRow) {
  if (row.kind === 'item') {
    return (
      (flagOpen.value && activeFlag.value?.id === row.item.id) ||
      (versionOpen.value && activeVersionItem.value?.id === row.item.id)
    );
  }
  return secretOpen.value && activeSecret.value?.id === row.secret.id;
}

const isEmpty = computed(
  () => !loading.value && !loadError.value && allRows.value.length === 0,
);

function shortTraceId() {
  return `tr-${Math.random().toString(16).slice(2, 8)}`;
}

async function loadNamespaces() {
  const data = await listConfigNamespacesApi();
  namespaces.value = data.items;
  if (!data.items.some((item) => item.namespace === namespace.value)) {
    namespace.value = data.items[0]?.namespace ?? 'platform';
  }
}

async function load() {
  loading.value = true;
  loadError.value = '';
  try {
    const [itemData, secretData, keyData] = await Promise.all([
      listConfigItemsApi({
        all: true,
        env: env.value,
        include_value: true,
        keyword: keyword.value.trim() || undefined,
        namespace: namespace.value,
        status: status.value,
      }),
      listConfigSecretsApi({
        all: true,
        env: env.value,
        namespace: namespace.value,
      }),
      listConfigDeclaredKeysApi(namespace.value),
    ]);
    items.value = itemData.items;
    secrets.value = secretData.items;
    declared.value = keyData.items;
    for (const item of itemData.items) {
      drafts[item.id] = draftFromValue(item.value, item.value_type);
    }
    const maxPage = Math.max(
      1,
      Math.ceil(allRows.value.length / pageSize.value),
    );
    if (page.value > maxPage) page.value = maxPage;
  } catch {
    items.value = [];
    secrets.value = [];
    loadError.value = `加载配置项失败，请稍后重试。${shortTraceId()}`;
  } finally {
    loading.value = false;
  }
}

function isEmptyValue(value: unknown) {
  if (value === undefined || value === null) return true;
  if (typeof value === 'string') return !value.trim();
  if (Array.isArray(value)) return value.length === 0;
  if (typeof value === 'object')
    return Object.keys(value as object).length === 0;
  return false;
}

async function saveItem(
  item: ConfigItem,
  value: unknown = drafts[item.id] ?? (item.value_type === 'bool' ? false : ''),
) {
  if (item.value_type === 'bool' && isBoolOn(value)) {
    const missing = missingRelatedKeys(item);
    if (missing.length > 0) {
      message.warning(`开启前请先配置：${missing.join('、')}`);
      return false;
    }
  }

  if (requiredBySource(item) && isEmptyValue(value)) {
    message.warning(`${item.key} 不能为空`);
    return false;
  }

  savingId.value = item.id;
  try {
    const updated = await updateConfigItemValueApi(item.id, {
      change_summary: '保存配置值',
      expected_version: item.version,
      value,
    });
    message.success('已保存');
    Object.assign(item, updated);
    drafts[item.id] = draftFromValue(updated.value, item.value_type);
    return true;
  } catch (error) {
    if (
      isConflict(error) ||
      (error instanceof Error &&
        (error as Error & { code?: string }).code === 'conflict')
    ) {
      conflictMessage.value = `${splitKey(item.key).name} 的版本已经变了，不能覆盖刚才的修改。`;
      conflictOpen.value = true;
      return false;
    }
    message.error(`保存失败，请稍后重试。${shortTraceId()}`);
    return false;
  } finally {
    savingId.value = null;
  }
}

function openFlag(item: ConfigItem) {
  activeFlag.value = item;
  flagOpen.value = true;
}

async function saveFlag(value: boolean) {
  if (!activeFlag.value) return;
  const ok = await saveItem(activeFlag.value, value);
  if (ok) drafts[activeFlag.value.id] = value;
}

function openJson(item: ConfigItem) {
  jsonTarget.value = item;
  const draft = drafts[item.id];
  jsonDraft.value =
    typeof draft === 'string' ? draft : JSON.stringify(draft ?? null);
  jsonError.value = '';
  jsonOpen.value = true;
}

async function submitJson() {
  if (!jsonTarget.value) return;
  let parsed: unknown;
  try {
    parsed = JSON.parse(jsonDraft.value || 'null');
  } catch {
    jsonError.value = 'JSON 格式不正确';
    return;
  }
  const ok = await saveItem(jsonTarget.value, parsed);
  if (ok) jsonOpen.value = false;
}

function cloneOrFallback(value: unknown, fallback: unknown): unknown {
  if (value === undefined || value === null) {
    return JSON.parse(JSON.stringify(fallback));
  }
  return JSON.parse(JSON.stringify(value));
}

function defaultStructuredValue(item: ConfigItem): unknown {
  const meta = metaOf(item.key);
  switch (item.value_type) {
    case 'array': {
      if (Array.isArray(item.value)) {
        return cloneOrFallback(item.value, []);
      }
      if (Array.isArray(meta?.default)) {
        return cloneOrFallback(meta.default, []);
      }
      return [];
    }
    case 'map':
    case 'object': {
      if (
        item.value &&
        typeof item.value === 'object' &&
        !Array.isArray(item.value)
      ) {
        return cloneOrFallback(item.value, {});
      }
      if (
        meta?.default &&
        typeof meta.default === 'object' &&
        !Array.isArray(meta.default)
      ) {
        return cloneOrFallback(meta.default, {});
      }
      return {};
    }
    default: {
      return item.value ?? null;
    }
  }
}

function openStructured(item: ConfigItem) {
  structuredTarget.value = item;
  structuredDraft.value = defaultStructuredValue(item);
  structuredError.value = '';
  structuredOpen.value = true;
}

function structuredTitle(item: ConfigItem | null) {
  if (!item) return '编辑配置值';
  let label = '对象';
  if (item.value_type === 'array') label = '列表';
  else if (item.value_type === 'map') label = '映射';
  return `编辑${label}：${splitKey(item.key).name}`;
}

async function submitStructured() {
  if (!structuredTarget.value) return;
  const editorError = structuredEditorRef.value?.error;
  if (editorError) {
    structuredError.value = editorError;
    return;
  }
  structuredError.value = '';
  const ok = await saveItem(structuredTarget.value, structuredDraft.value);
  if (ok) structuredOpen.value = false;
}

function openSecret(secret: ConfigSecret) {
  activeSecret.value = secret;
  secretOpen.value = true;
}

async function rotateSecret(secret: ConfigSecret) {
  activeSecret.value = secret;
  await nextTick();
  secretDrawerRef.value?.openRotate();
}

function openCreate() {
  createForm.key = createKeyOptions.value[0]?.value ?? '';
  createForm.value = '';
  createForm.description = '';
  createForm.owner = 'ops';
  createForm.change_summary = '首次登记';
  createOpen.value = true;
}

async function submitCreate() {
  if (!createForm.key) {
    message.warning('请选择配置键');
    return;
  }
  createSubmitting.value = true;
  try {
    await createConfigItemApi({
      change_summary: createForm.change_summary,
      description: createForm.description,
      env: env.value,
      key: createForm.key,
      namespace: namespace.value,
      owner: createForm.owner,
      value: createForm.value,
    });
    message.success('已创建配置键');
    createOpen.value = false;
    await load();
  } catch {
    message.error(`创建失败，请稍后重试。${shortTraceId()}`);
  } finally {
    createSubmitting.value = false;
  }
}

function openVersions(item: ConfigItem) {
  activeVersionItem.value = item;
  versionOpen.value = true;
}

async function openVersionsById(id: string) {
  const found = items.value.find((row) => row.id === id);
  if (found) {
    openVersions(found);
    return;
  }
  try {
    const item = await getConfigItemApi(id);
    openVersions(item);
  } catch {
    message.warning('未找到对应配置项');
  }
}

function syncFiltersToQuery() {
  const nextQuery: Record<string, string> = {
    env: env.value,
    namespace: namespace.value,
  };
  if (status.value) nextQuery.status = status.value;
  const trimmed = keyword.value.trim();
  if (trimmed) nextQuery.keyword = trimmed;

  const same =
    queryText('env') === nextQuery.env &&
    queryText('namespace') === nextQuery.namespace &&
    queryText('status') === (nextQuery.status ?? '') &&
    queryText('keyword') === (nextQuery.keyword ?? '');
  if (same) return;

  void router.replace({ path: route.path, query: nextQuery });
}

function search() {
  page.value = 1;
  syncFiltersToQuery();
  void load();
}

function resetFilters() {
  status.value = undefined;
  keyword.value = '';
  search();
}

function toggleGroup(name: string) {
  collapsed[name] = !collapsed[name];
}

watch([env, namespace], () => {
  if (!filtersReady.value) return;
  page.value = 1;
  syncFiltersToQuery();
  void load();
});

onMounted(async () => {
  try {
    await loadNamespaces();
    syncFiltersToQuery();
    filtersReady.value = true;
    await load();
    const versionItemId = queryText('versionItem');
    if (versionItemId) {
      await openVersionsById(versionItemId);
      const nextQuery = { ...route.query };
      delete nextQuery.versionItem;
      void router.replace({ path: route.path, query: nextQuery });
    }
  } catch {
    filtersReady.value = true;
    loadError.value = `加载配置项失败，请稍后重试。${shortTraceId()}`;
  }
});
</script>

<template>
  <Page>
    <div class="flex flex-col gap-3">
      <div class="bg-card flex flex-col gap-2 rounded-lg border px-4 py-3">
        <div class="flex items-center justify-between gap-3">
          <div class="flex flex-wrap items-center gap-1">
            <button
              v-for="ns in namespaces"
              :key="ns.namespace"
              class="h-8 rounded px-3 font-mono text-sm transition-colors"
              :class="
                namespace === ns.namespace
                  ? 'bg-muted border-primary text-foreground border-l-2'
                  : 'text-muted-foreground hover:text-foreground'
              "
              type="button"
              @click="namespace = ns.namespace"
            >
              {{ ns.namespace }}
            </button>
          </div>
          <Select
            v-model:value="env"
            :options="CONFIG_ENV_OPTIONS"
            style="width: 120px"
          />
        </div>
      </div>

      <div class="bg-card flex flex-col gap-3 rounded-lg border p-4">
        <div class="flex items-start justify-between gap-3">
          <div class="flex min-w-0 flex-1 flex-wrap items-center gap-3">
            <Select
              v-model:value="status"
              allow-clear
              :options="CONFIG_ITEM_STATUS_OPTIONS"
              placeholder="状态"
              style="width: 180px"
            />
            <Input
              v-model:value="keyword"
              allow-clear
              placeholder="配置键"
              style="width: 180px"
              @press-enter="search"
            />
            <Button type="primary" @click="search">查询</Button>
            <Button @click="resetFilters">重置</Button>
          </div>
          <Button class="shrink-0" type="primary" @click="openCreate">
            新建配置键
          </Button>
        </div>

        <Alert v-if="loadError" show-icon type="error" :message="loadError">
          <template #action>
            <Button size="small" type="link" @click="load">重试</Button>
          </template>
        </Alert>

        <Skeleton v-if="loading" :paragraph="{ rows: 6 }" active />

        <template v-else-if="!loadError">
          <Empty
            v-if="isEmpty"
            class="py-10"
            description="暂无配置项。有权限时可新建配置键。"
          >
            <Button type="primary" @click="openCreate">新建配置键</Button>
          </Empty>

          <div v-else class="overflow-x-auto">
            <div class="flex min-w-[920px] flex-col">
              <div
                class="text-muted-foreground flex h-9 items-center gap-2 px-3 text-xs"
              >
                <span class="w-[280px] shrink-0">配置键</span>
                <span class="w-14 shrink-0">类型</span>
                <span class="w-16 shrink-0">状态</span>
                <span class="min-w-0 flex-1">值</span>
                <span class="w-[176px] shrink-0 text-right">操作</span>
              </div>

              <template v-for="group in pagedGroups" :key="group.name">
                <button
                  class="bg-muted flex h-9 w-full items-center gap-2 px-3 text-left"
                  type="button"
                  @click="toggleGroup(group.name)"
                >
                  <ChevronDown
                    class="text-muted-foreground size-3.5 transition-transform"
                    :class="collapsed[group.name] ? '-rotate-90' : ''"
                  />
                  <span class="font-mono text-sm font-medium">
                    {{ group.name }}
                  </span>
                </button>

                <template v-if="!collapsed[group.name]">
                  <div
                    v-for="row in group.rows"
                    :key="
                      row.kind === 'item'
                        ? `i-${row.item.id}`
                        : `s-${row.secret.id}`
                    "
                    class="bg-card border-b"
                  >
                    <div class="flex items-center gap-2 px-3 py-2">
                      <span
                        class="h-4 w-[3px] shrink-0 rounded-sm"
                        :class="isRowActive(row) ? 'bg-primary' : ''"
                      ></span>

                      <template v-if="row.kind === 'item'">
                        <div
                          class="w-[268px] shrink-0"
                          :class="
                            row.item.value_type === 'bool'
                              ? 'cursor-pointer'
                              : ''
                          "
                          :title="row.item.key"
                          @click="
                            row.item.value_type === 'bool' && openFlag(row.item)
                          "
                        >
                          <div class="truncate font-mono text-sm">
                            {{ row.name }}
                          </div>
                          <div
                            class="truncate text-xs"
                            :class="
                              requiredBySource(row.item)
                                ? 'text-warning'
                                : 'text-muted-foreground'
                            "
                          >
                            {{ row.item.description }}
                            <template v-if="requiredBySource(row.item)">
                              · 必须配置
                            </template>
                          </div>
                        </div>
                        <span
                          class="text-muted-foreground w-14 shrink-0 text-xs"
                        >
                          {{
                            enumOptions(row.item).length
                              ? '枚举'
                              : TYPE_LABELS[row.item.value_type]
                          }}
                        </span>
                        <span class="w-16 shrink-0">
                          <Tag
                            :bordered="false"
                            :color="statusTag(row.item.status).color"
                          >
                            {{ statusTag(row.item.status).label }}
                          </Tag>
                        </span>
                        <div class="min-w-0 flex-1">
                          <Switch
                            v-if="row.item.value_type === 'bool'"
                            :checked="isBoolOn(drafts[row.item.id])"
                            @update:checked="
                              (checked) => {
                                drafts[row.item.id] = checked;
                              }
                            "
                          />
                          <Button
                            v-else-if="row.item.value_type === 'json'"
                            @click="openJson(row.item)"
                          >
                            编辑 JSON
                          </Button>
                          <Button
                            v-else-if="
                              STRUCTURED_TYPES.has(row.item.value_type)
                            "
                            @click="openStructured(row.item)"
                          >
                            {{ structuredActionLabel(row.item.value_type) }}
                          </Button>
                          <template v-else>
                            <Select
                              v-if="enumOptions(row.item).length"
                              :value="draftAsText(row.item.id)"
                              :options="enumOptions(row.item)"
                              :status="
                                isRelatedEmpty(row.item) ? 'error' : undefined
                              "
                              class="w-full"
                              @update:value="
                                (value) =>
                                  setDraftText(row.item.id, value as string)
                              "
                            />
                            <InputNumber
                              v-else-if="row.item.value_type === 'int'"
                              :status="
                                isRelatedEmpty(row.item) ? 'error' : undefined
                              "
                              :value="
                                draftAsText(row.item.id) === ''
                                  ? undefined
                                  : Number(draftAsText(row.item.id))
                              "
                              class="w-full"
                              @update:value="
                                (value) => setDraftText(row.item.id, value)
                              "
                            />
                            <Input
                              v-else
                              :value="draftAsText(row.item.id)"
                              :status="
                                isRelatedEmpty(row.item) ? 'error' : undefined
                              "
                              @update:value="
                                (value) => setDraftText(row.item.id, value)
                              "
                            />
                            <div
                              v-if="isRelatedEmpty(row.item)"
                              class="text-destructive mt-1 text-xs"
                            >
                              开启开关后必须填写{{ row.item.description }}
                            </div>
                          </template>
                        </div>
                        <div
                          class="flex w-[176px] shrink-0 items-center justify-end"
                        >
                          <Button
                            v-if="row.item.value_type === 'json'"
                            type="link"
                            @click="openJson(row.item)"
                          >
                            编辑 JSON
                          </Button>
                          <Button
                            v-else-if="
                              STRUCTURED_TYPES.has(row.item.value_type)
                            "
                            type="link"
                            @click="openStructured(row.item)"
                          >
                            {{ structuredActionLabel(row.item.value_type) }}
                          </Button>
                          <Button
                            v-else
                            :loading="savingId === row.item.id"
                            type="link"
                            @click="saveItem(row.item)"
                          >
                            {{ savingId === row.item.id ? '提交中' : '保存' }}
                          </Button>
                          <Button type="link" @click="openVersions(row.item)">
                            版本
                          </Button>
                        </div>
                      </template>

                      <template v-else>
                        <div
                          class="w-[268px] shrink-0 cursor-pointer"
                          :title="row.secret.name"
                          @click="openSecret(row.secret)"
                        >
                          <div class="truncate font-mono text-sm">
                            {{ row.name }}
                          </div>
                          <div class="text-muted-foreground truncate text-xs">
                            {{ row.secret.description }}
                          </div>
                        </div>
                        <span
                          class="text-muted-foreground w-14 shrink-0 text-xs"
                        >
                          密钥
                        </span>
                        <span class="w-16 shrink-0">
                          <Tag
                            :bordered="false"
                            :color="statusTag(row.secret.status).color"
                          >
                            {{ statusTag(row.secret.status).label }}
                          </Tag>
                        </span>
                        <div class="flex min-w-0 flex-1 items-center gap-2">
                          <Tag
                            :bordered="false"
                            :color="
                              secretConfigured(row.secret)
                                ? undefined
                                : 'warning'
                            "
                          >
                            {{
                              secretConfigured(row.secret) ? '已配置' : '未配置'
                            }}
                          </Tag>
                          <span class="text-muted-foreground font-mono text-xs">
                            {{ secretAlgoLabel(row.secret) }}
                          </span>
                        </div>
                        <div
                          class="flex w-[176px] shrink-0 items-center justify-end"
                        >
                          <Button type="link" @click="rotateSecret(row.secret)">
                            {{ secretAction(row.secret) }}
                          </Button>
                          <Button type="link" @click="openSecret(row.secret)">
                            更多
                          </Button>
                        </div>
                      </template>
                    </div>

                    <div
                      v-if="row.kind === 'item' && relatedCallout(row.item)"
                      class="px-3 pb-2"
                    >
                      <div
                        class="bg-warning/15 text-warning rounded-lg px-2.5 py-2 text-xs"
                      >
                        {{ relatedCallout(row.item) }}
                      </div>
                    </div>
                  </div>
                </template>
              </template>
            </div>
          </div>

          <div v-if="!isEmpty" class="flex justify-end">
            <Pagination
              v-model:current="page"
              v-model:page-size="pageSize"
              show-size-changer
              size="small"
              :show-total="(total: number) => `共 ${total} 条`"
              :total="allRows.length"
            />
          </div>
        </template>
      </div>
    </div>

    <Drawer
      v-model:open="createOpen"
      destroy-on-close
      title="新建配置键"
      width="480"
    >
      <p class="text-muted-foreground mb-3 text-sm">
        从代码声明键选择；敏感键不在此创建，走密钥深度抽屉。
      </p>
      <Form layout="vertical">
        <FormItem label="环境">
          <Select :value="env" disabled :options="CONFIG_ENV_OPTIONS" />
        </FormItem>
        <FormItem label="命名空间">
          <Input :value="namespace" disabled />
        </FormItem>
        <FormItem label="配置键" required>
          <Select
            v-model:value="createForm.key"
            :options="createKeyOptions"
            show-search
          />
        </FormItem>
        <FormItem label="初始值">
          <Input
            v-model:value="createForm.value"
            placeholder="可选初始值；敏感键勿填"
          />
        </FormItem>
        <FormItem label="说明">
          <Input v-model:value="createForm.description" />
        </FormItem>
        <FormItem label="负责人">
          <Input v-model:value="createForm.owner" />
        </FormItem>
        <FormItem label="变更摘要">
          <Input v-model:value="createForm.change_summary" />
        </FormItem>
      </Form>
      <template #footer>
        <div class="flex justify-between">
          <Button @click="createOpen = false">取消</Button>
          <Button
            :loading="createSubmitting"
            type="primary"
            @click="submitCreate"
          >
            创建
          </Button>
        </div>
      </template>
    </Drawer>

    <Modal
      v-model:open="jsonOpen"
      :confirm-loading="savingId === jsonTarget?.id"
      ok-text="保存"
      :title="`编辑 JSON：${jsonTarget ? splitKey(jsonTarget.key).name : ''}`"
      :width="420"
      @ok="submitJson"
    >
      <Input.TextArea
        v-model:value="jsonDraft"
        class="font-mono"
        :rows="8"
        :status="jsonError ? 'error' : undefined"
        @change="jsonError = ''"
      />
      <div v-if="jsonError" class="text-destructive mt-1 text-xs">
        {{ jsonError }}
      </div>
    </Modal>

    <Modal
      v-model:open="structuredOpen"
      :confirm-loading="savingId === structuredTarget?.id"
      ok-text="保存"
      :title="structuredTitle(structuredTarget)"
      :width="520"
      @ok="submitStructured"
    >
      <ArrayValueEditor
        v-if="structuredTarget?.value_type === 'array'"
        ref="structuredEditorRef"
        v-model="structuredDraft"
        :element-type="metaOf(structuredTarget.key)?.element_type"
        :unique-items="metaOf(structuredTarget.key)?.unique_items"
      />
      <MapValueEditor
        v-else-if="structuredTarget?.value_type === 'map'"
        ref="structuredEditorRef"
        v-model="structuredDraft"
        :map-value-type="metaOf(structuredTarget.key)?.map_value_type"
      />
      <ObjectValueEditor
        v-else-if="structuredTarget?.value_type === 'object'"
        ref="structuredEditorRef"
        v-model="structuredDraft"
        :fields="metaOf(structuredTarget.key)?.object_fields"
      />
      <div v-if="structuredError" class="text-destructive mt-2 text-xs">
        {{ structuredError }}
      </div>
    </Modal>

    <Modal
      v-model:open="conflictOpen"
      :footer="null"
      title="配置已被他人更新"
      :width="420"
    >
      <p>{{ conflictMessage }}</p>
      <div class="mt-4 flex justify-end gap-2">
        <Button @click="conflictOpen = false">取消</Button>
        <Button
          type="primary"
          @click="
            conflictOpen = false;
            load();
          "
        >
          查看变更
        </Button>
      </div>
    </Modal>

    <FlagDrawer
      v-model:open="flagOpen"
      :item="activeFlag"
      :meta="activeFlag ? metaOf(activeFlag.key) : undefined"
      :saving="savingId === activeFlag?.id"
      @save="saveFlag"
    />

    <SecretDrawer
      ref="secretDrawerRef"
      v-model:open="secretOpen"
      :secret="activeSecret"
      @refreshed="load"
    />

    <VersionDrawer
      v-model:open="versionOpen"
      :item="activeVersionItem"
      @archived="load"
    />
  </Page>
</template>
