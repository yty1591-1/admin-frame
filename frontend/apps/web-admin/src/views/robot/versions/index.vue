<script lang="ts" setup>
import type { TableColumnsType, TablePaginationConfig } from 'ant-design-vue';

import type {
  RobotDeviceVersion,
  RobotDeviceVersionBucket,
  RobotDeviceVersionSummaryData,
} from '#/api';

import { computed, onMounted, reactive, ref } from 'vue';
import { useRouter } from 'vue-router';

import { useVbenForm } from '@vben/app-kernel/adapter/form';
import { Page } from '@vben/common-ui';
import { $t } from '@vben/locales';

import { Button, Tag } from 'ant-design-vue';

import {
  getRobotDeviceVersionSummaryApi,
  listRobotDeviceVersionsApi,
} from '#/api';
import { AdminListTable } from '#/components/admin-list-table';
import { listQueryCardClass, withListQueryForm } from '#/utils/list-query-form';

defineOptions({ name: 'RobotVersionLedger' });

const router = useRouter();

const [QueryForm, queryFormApi] = useVbenForm(
  withListQueryForm({
    handleReset: async () => {
      await queryFormApi.reset();
      handleSearch();
    },
    handleSubmit: async () => {
      handleSearch();
    },
    schema: [
      {
        component: 'Input',
        componentProps: {
          allowClear: true,
          placeholder: $t('page.robot.ledger.filter.profile'),
        },
        fieldName: 'ros_profile',
        label: $t('page.robot.ledger.filter.profile'),
      },
      {
        component: 'Input',
        componentProps: {
          allowClear: true,
          placeholder: $t('page.robot.ledger.filter.firmware'),
        },
        fieldName: 'firmware_version',
        label: $t('page.robot.ledger.filter.firmware'),
      },
    ],
  }),
);

const loading = ref(false);
const rows = ref<RobotDeviceVersion[]>([]);
const pagination = reactive({
  current: 1,
  pageSize: 20,
  showSizeChanger: true,
  showTotal: (total: number) => $t('page.robot.common.total', { total }),
  total: 0,
});

const summary = ref<RobotDeviceVersionSummaryData>({ items: [], total: 0 });
const summaryLoading = ref(false);

const columns: TableColumnsType = [
  {
    dataIndex: 'robot_id',
    key: 'robot_id',
    title: $t('page.robot.device.col.id'),
    width: 200,
  },
  {
    dataIndex: 'firmware_version',
    key: 'firmware_version',
    title: $t('page.robot.ledger.firmware'),
    width: 180,
  },
  {
    dataIndex: 'ros_profile',
    key: 'ros_profile',
    title: $t('page.robot.ledger.profile'),
    width: 140,
  },
  {
    dataIndex: 'ros_distro',
    key: 'ros_distro',
    title: $t('page.robot.ledger.distro'),
    width: 140,
  },
  { key: 'issues', title: $t('page.robot.ledger.issues'), width: 160 },
  {
    dataIndex: 'observed_at',
    key: 'observed_at',
    title: $t('page.robot.ledger.observedAt'),
    width: 190,
  },
];

const summaryColumns: TableColumnsType = [
  {
    dataIndex: 'ros_profile',
    key: 'ros_profile',
    title: $t('page.robot.ledger.profile'),
    width: 160,
  },
  {
    dataIndex: 'firmware_version',
    key: 'firmware_version',
    title: $t('page.robot.ledger.firmware'),
    width: 180,
  },
  {
    dataIndex: 'count',
    key: 'count',
    title: $t('page.robot.ledger.deviceCount'),
    width: 110,
  },
  { key: 'share', title: $t('page.robot.ledger.share'), width: 220 },
];

const unknownFirmwareCount = computed(() =>
  summary.value.items
    .filter((b) => !b.firmware_known)
    .reduce((sum, b) => sum + b.count, 0),
);

const primaryBucket = computed(() => {
  const known = summary.value.items.filter((b) => b.firmware_known);
  if (known.length === 0) {
    return undefined;
  }
  return known.toSorted((a, b) => b.count - a.count)[0];
});

const primaryLabel = computed(() => {
  const bucket = primaryBucket.value;
  if (!bucket) {
    return '—';
  }
  return `${bucket.ros_profile} · ${bucket.firmware_version || $t('page.robot.ledger.unknown')}`;
});

/**
 * 分布排序：未知版本（firmware_known=false）置顶，其余按设备数降序。
 */
const sortedBuckets = computed<RobotDeviceVersionBucket[]>(() =>
  summary.value.items.toSorted((left, right) => {
    if (left.firmware_known !== right.firmware_known) {
      return left.firmware_known ? 1 : -1;
    }
    if (left.count !== right.count) {
      return right.count - left.count;
    }
    return left.firmware_version.localeCompare(right.firmware_version);
  }),
);

function bucketKey(bucket: RobotDeviceVersionBucket): string {
  return `${bucket.ros_profile}::${bucket.firmware_version}`;
}

function shareOf(bucket: RobotDeviceVersionBucket): number {
  if (summary.value.total <= 0) {
    return 0;
  }
  return Math.round((bucket.count / summary.value.total) * 100);
}

async function fetchList() {
  loading.value = true;
  try {
    const values = await queryFormApi.getValues();
    const result = await listRobotDeviceVersionsApi({
      firmware_version: values.firmware_version || undefined,
      page: pagination.current,
      pageSize: pagination.pageSize,
      ros_profile: values.ros_profile || undefined,
    });
    rows.value = result.items;
    pagination.total = result.total;
  } finally {
    loading.value = false;
  }
}

async function fetchSummary() {
  summaryLoading.value = true;
  try {
    summary.value = await getRobotDeviceVersionSummaryApi();
  } finally {
    summaryLoading.value = false;
  }
}

function handleSearch() {
  pagination.current = 1;
  fetchList();
}

function handleTableChange(page: TablePaginationConfig) {
  pagination.current = page.current ?? 1;
  pagination.pageSize = page.pageSize ?? 20;
  fetchList();
}

function openDetail(robotId: string) {
  router.push(`/robot/device/${encodeURIComponent(robotId)}`);
}

onMounted(async () => {
  await Promise.all([fetchList(), fetchSummary()]);
});
</script>

<template>
  <Page>
    <div class="mb-4 grid gap-3 md:grid-cols-3">
      <div :class="listQueryCardClass" class="!mb-0">
        <div class="text-muted-foreground text-xs">
          {{ $t('page.robot.ledger.cardTotal') }}
        </div>
        <div class="mt-1 text-2xl font-semibold">
          {{ summaryLoading ? '…' : summary.total }}
        </div>
      </div>
      <div :class="listQueryCardClass" class="!mb-0">
        <div class="text-muted-foreground text-xs">
          {{ $t('page.robot.ledger.cardUnknown') }}
        </div>
        <div class="mt-1 text-2xl font-semibold">
          {{ summaryLoading ? '…' : unknownFirmwareCount }}
        </div>
      </div>
      <div :class="listQueryCardClass" class="!mb-0">
        <div class="text-muted-foreground text-xs">
          {{ $t('page.robot.ledger.cardPrimary') }}
        </div>
        <div class="mt-1 text-lg font-semibold">
          {{ summaryLoading ? '…' : primaryLabel }}
        </div>
      </div>
    </div>

    <div :class="listQueryCardClass">
      <div class="mb-3 flex items-center justify-between">
        <span class="text-sm font-medium">
          {{ $t('page.robot.ledger.summaryTitle') }}
        </span>
        <span class="text-muted-foreground text-xs">
          {{ $t('page.robot.common.total', { total: summary.total }) }}
        </span>
      </div>

      <AdminListTable
        :columns="summaryColumns"
        :data-source="sortedBuckets"
        :loading="summaryLoading"
        :pagination="false"
        :row-key="bucketKey"
        size="small"
      >
        <template #bodyCell="{ column, record }">
          <template v-if="column.key === 'firmware_version'">
            <span>{{
              record.firmware_version || $t('page.robot.ledger.unknown')
            }}</span>
            <Tag v-if="!record.firmware_known" class="ml-1" color="warning">
              {{ $t('page.robot.ledger.unknown') }}
            </Tag>
          </template>
          <template v-else-if="column.key === 'share'">
            <div class="flex items-center gap-2">
              <div class="bg-muted h-2 w-32 overflow-hidden rounded">
                <div
                  class="h-full"
                  :class="
                    record.firmware_known ? 'bg-primary' : 'bg-orange-400'
                  "
                  :style="{ width: `${shareOf(record)}%` }"
                ></div>
              </div>
              <span class="text-xs"> {{ shareOf(record) }}% </span>
            </div>
          </template>
        </template>
      </AdminListTable>
    </div>

    <div class="mt-4" :class="[listQueryCardClass]">
      <div class="mb-3 flex flex-wrap items-center justify-between gap-3">
        <QueryForm class="min-w-0 flex-1" />
      </div>

      <p class="text-muted-foreground mb-3 text-xs">
        {{ $t('page.robot.ledger.clickDetail') }}
      </p>

      <AdminListTable
        :columns="columns"
        :data-source="rows"
        :loading="loading"
        :pagination="pagination"
        row-key="robot_id"
        @change="handleTableChange"
      >
        <template #bodyCell="{ column, record }">
          <template v-if="column.key === 'robot_id'">
            <Button
              class="px-0"
              type="link"
              @click="openDetail(record.robot_id)"
            >
              {{ record.robot_id }}
            </Button>
          </template>
          <template v-else-if="column.key === 'firmware_version'">
            <span>{{
              record.firmware_version || $t('page.robot.ledger.unknown')
            }}</span>
            <Tag v-if="!record.firmware_known" class="ml-1">
              {{ $t('page.robot.ledger.unparsable') }}
            </Tag>
          </template>
          <template v-else-if="column.key === 'issues'">
            <Tag v-if="record.issues.length === 0">
              {{ $t('page.robot.ledger.noIssues') }}
            </Tag>
            <Tag v-else color="warning">
              {{
                $t('page.robot.ledger.issueCount', {
                  count: record.issues.length,
                })
              }}
            </Tag>
          </template>
        </template>
      </AdminListTable>
    </div>

    <div
      class="bg-primary/5 text-muted-foreground mt-4 rounded border border-dashed px-4 py-3 text-xs"
    >
      {{ $t('page.robot.ledger.usageHint') }}
    </div>
  </Page>
</template>
