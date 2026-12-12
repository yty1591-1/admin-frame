<script lang="ts" setup>
import type { TableColumnsType, TablePaginationConfig } from 'ant-design-vue';
import type { Dayjs } from 'dayjs';

import type { ConfigAuditRecord } from '#/api';

import { onMounted, reactive, ref, watch } from 'vue';
import { useRoute, useRouter } from 'vue-router';

import { Page } from '@vben/common-ui';

import {
  Alert,
  Button,
  DatePicker,
  Empty,
  Input,
  message,
  Select,
  Table,
  Tag,
} from 'ant-design-vue';
import dayjs from 'dayjs';

import { listConfigAuditsApi } from '#/api';

defineOptions({ name: 'ConfigCenterAudit' });

const TABLE_SCROLL_X = 960;
const { RangePicker } = DatePicker;

const route = useRoute();
const router = useRouter();

function queryText(key: string): string {
  const raw = route.query[key];
  if (typeof raw === 'string') return raw;
  if (Array.isArray(raw) && typeof raw[0] === 'string') return raw[0];
  return '';
}

function defaultRange(): [Dayjs, Dayjs] {
  return [dayjs().subtract(7, 'day'), dayjs()];
}

function rangeFromQuery(): [Dayjs, Dayjs] {
  const fromRaw = queryText('from');
  const toRaw = queryText('to');
  if (fromRaw && toRaw) {
    const from = dayjs(fromRaw);
    const to = dayjs(toRaw);
    if (from.isValid() && to.isValid()) {
      return [from, to];
    }
  }
  return defaultRange();
}

const filtersReady = ref(false);
const loading = ref(false);
const loadError = ref('');
const action = ref<string | undefined>(queryText('action') || undefined);
const actor = ref(queryText('actor'));
const resource = ref(queryText('resource'));
const range = ref<[Dayjs, Dayjs]>(rangeFromQuery());
const rows = ref<ConfigAuditRecord[]>([]);
const actionOptions = ref<{ label: string; value: string }[]>([]);

const pagination = reactive({
  current: 1,
  pageSize: 20,
  pageSizeOptions: ['20', '50', '100'],
  showSizeChanger: true,
  showTotal: (total: number) => `共 ${total} 条`,
  total: 0,
});

const columns: TableColumnsType<ConfigAuditRecord> = [
  { dataIndex: 'occurred_at', title: '时间', width: 160 },
  { dataIndex: 'action', title: '动作', width: 180 },
  { dataIndex: 'target', ellipsis: true, title: '资源' },
  { dataIndex: 'actor', title: '操作者', width: 140 },
  { dataIndex: 'result', title: '结果', width: 80 },
  { dataIndex: 'trace_id', title: 'trace_id', width: 140 },
];

function formatTime(value: string) {
  const parsed = dayjs(value);
  return parsed.isValid() ? parsed.format('YYYY-MM-DD HH:mm') : value;
}

function shortTraceId(value: string) {
  if (!value) return '—';
  return value.length > 12 ? value.slice(0, 12) : value;
}

function shortErrorTrace() {
  return `tr-${Math.random().toString(16).slice(2, 8)}`;
}

function syncFiltersToQuery() {
  const [start, end] = range.value;
  const nextQuery: Record<string, string> = {};
  if (start?.isValid()) nextQuery.from = start.toISOString();
  if (end?.isValid()) nextQuery.to = end.toISOString();
  if (action.value) nextQuery.action = action.value;
  const actorTrim = actor.value.trim();
  if (actorTrim) nextQuery.actor = actorTrim;
  const resourceTrim = resource.value.trim();
  if (resourceTrim) nextQuery.resource = resourceTrim;

  const same =
    queryText('from') === (nextQuery.from ?? '') &&
    queryText('to') === (nextQuery.to ?? '') &&
    queryText('action') === (nextQuery.action ?? '') &&
    queryText('actor') === (nextQuery.actor ?? '') &&
    queryText('resource') === (nextQuery.resource ?? '');
  if (same) return;

  void router.replace({ path: route.path, query: nextQuery });
}

async function load() {
  const [start, end] = range.value;
  if (!start?.isValid() || !end?.isValid()) {
    message.warning('请选择时间范围');
    return;
  }
  loading.value = true;
  loadError.value = '';
  try {
    const data = await listConfigAuditsApi({
      action: action.value,
      actor: actor.value.trim() || undefined,
      from: start.toISOString(),
      page: pagination.current,
      pageSize: pagination.pageSize,
      resource: resource.value.trim() || undefined,
      to: end.toISOString(),
    });
    rows.value = data.items;
    pagination.total = data.total;
    if (data.actions?.length) {
      actionOptions.value = data.actions.map((item) => ({
        label: item,
        value: item,
      }));
    }
  } catch {
    rows.value = [];
    pagination.total = 0;
    loadError.value = `加载审计失败，请稍后重试。${shortErrorTrace()}`;
  } finally {
    loading.value = false;
  }
}

function onTableChange(pager: TablePaginationConfig) {
  pagination.current = pager.current ?? 1;
  pagination.pageSize = pager.pageSize ?? 20;
  void load();
}

function search() {
  pagination.current = 1;
  syncFiltersToQuery();
  void load();
}

function resetFilters() {
  action.value = undefined;
  actor.value = '';
  resource.value = '';
  range.value = defaultRange();
  search();
}

watch([action, range], () => {
  if (!filtersReady.value) return;
  pagination.current = 1;
  syncFiltersToQuery();
  void load();
});

onMounted(async () => {
  syncFiltersToQuery();
  filtersReady.value = true;
  await load();
});
</script>

<template>
  <Page>
    <div class="flex flex-col gap-3">
      <div class="bg-card rounded-lg border p-4">
        <div class="mb-3 flex flex-wrap items-center gap-3">
          <RangePicker
            v-model:value="range"
            :allow-clear="false"
            format="YYYY-MM-DD HH:mm"
            show-time
          />
          <Select
            v-model:value="action"
            allow-clear
            :options="actionOptions"
            placeholder="动作"
            style="width: 200px"
          />
          <Input
            v-model:value="actor"
            allow-clear
            placeholder="操作者（展示名）"
            style="width: 180px"
            @press-enter="search"
          />
          <Input
            v-model:value="resource"
            allow-clear
            placeholder="资源"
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
          :locale="{ emptyText: '暂无审计记录' }"
          :pagination="pagination"
          :scroll="{ x: TABLE_SCROLL_X }"
          row-key="id"
          size="middle"
          @change="onTableChange"
        >
          <template #emptyText>
            <Empty description="暂无审计记录">
              <template #description>
                <div>暂无审计记录</div>
                <div class="text-muted-foreground mt-1 text-xs">
                  调整筛选条件后再查询
                </div>
              </template>
            </Empty>
          </template>
          <template #bodyCell="{ column, text, record }">
            <template v-if="column.dataIndex === 'occurred_at'">
              {{ formatTime(String(text)) }}
            </template>
            <template v-else-if="column.dataIndex === 'action'">
              <code class="font-mono text-xs">{{ text }}</code>
            </template>
            <template v-else-if="column.dataIndex === 'target'">
              <span class="font-mono text-xs" :title="String(text)">
                {{ text }}
              </span>
            </template>
            <template v-else-if="column.dataIndex === 'actor'">
              <span
                :title="
                  record.actor_name
                    ? `id: ${record.actor_id ?? '—'}`
                    : undefined
                "
              >
                {{ text || '—' }}
              </span>
            </template>
            <template v-else-if="column.dataIndex === 'result'">
              <Tag
                :bordered="false"
                :color="text === 'success' ? 'success' : 'error'"
              >
                {{ text === 'success' ? '成功' : '失败' }}
              </Tag>
            </template>
            <template v-else-if="column.dataIndex === 'trace_id'">
              <code class="font-mono text-xs">{{
                shortTraceId(String(text))
              }}</code>
            </template>
          </template>
        </Table>
      </div>
    </div>
  </Page>
</template>
