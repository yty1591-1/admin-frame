<script lang="ts" setup>
import type { TableColumnsType, TablePaginationConfig } from 'ant-design-vue';

import type { FormField } from '../../iam/components/types';

import type { RobotDevice, RobotDeviceStatus } from '#/api';

import { computed, onMounted, reactive, ref } from 'vue';
import { useRouter } from 'vue-router';

import { useVbenForm } from '@vben/app-kernel/adapter/form';
import { Page } from '@vben/common-ui';
import { $t } from '@vben/locales';

import { Button, message, Modal, Tag, Tooltip } from 'ant-design-vue';

import {
  listRobotDevicesApi,
  listTenantsApi,
  normalizeFingerprint,
  registerRobotDeviceApi,
  setRobotDeviceStatusApi,
  shortenFingerprint,
  validateFingerprint,
} from '#/api';
import { AdminListTable } from '#/components/admin-list-table';
import { listQueryCardClass, withListQueryForm } from '#/utils/list-query-form';

import FormModal from '../../iam/components/form-modal.vue';

defineOptions({ name: 'RobotDeviceList' });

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
          placeholder: $t('page.robot.device.filter.keyword'),
        },
        fieldName: 'keyword',
        label: $t('page.robot.device.filter.keyword'),
      },
      {
        component: 'Input',
        componentProps: {
          allowClear: true,
          placeholder: $t('page.robot.device.filter.tenant'),
        },
        fieldName: 'tenant_id',
        label: $t('page.robot.device.filter.tenant'),
      },
      {
        component: 'Select',
        componentProps: {
          allowClear: true,
          options: [
            { label: $t('page.robot.status.active'), value: 'active' },
            { label: $t('page.robot.status.disabled'), value: 'disabled' },
          ],
          placeholder: $t('page.robot.device.filter.status'),
        },
        fieldName: 'status',
        label: $t('page.robot.device.filter.status'),
      },
    ],
  }),
);

const loading = ref(false);
const rows = ref<RobotDevice[]>([]);
const pagination = reactive({
  current: 1,
  pageSize: 20,
  showSizeChanger: true,
  showTotal: (total: number) => $t('page.robot.common.total', { total }),
  total: 0,
});

const columns: TableColumnsType = [
  {
    dataIndex: 'robot_id',
    key: 'robot_id',
    title: $t('page.robot.device.col.id'),
    width: 220,
  },
  {
    dataIndex: 'tenant_id',
    key: 'tenant_id',
    title: $t('page.robot.device.col.tenant'),
    width: 180,
  },
  {
    dataIndex: 'status',
    key: 'status',
    title: $t('page.robot.device.col.status'),
    width: 110,
  },
  {
    dataIndex: 'certificate_fingerprint',
    key: 'certificate_fingerprint',
    title: $t('page.robot.device.col.fingerprint'),
    width: 190,
  },
  {
    dataIndex: 'updated_at',
    key: 'updated_at',
    title: $t('page.robot.device.col.updatedAt'),
    width: 180,
  },
  { key: 'actions', title: $t('page.robot.common.actions'), width: 170 },
];

const statusMap: Record<RobotDeviceStatus, { color: string; label: string }> = {
  active: { color: 'success', label: $t('page.robot.status.active') },
  disabled: { color: 'default', label: $t('page.robot.status.disabled') },
};

/** 状态兜底：后端新增状态时仍能显示原文，而不是空白单元格。 */
function statusMeta(status: string) {
  return (
    statusMap[status as RobotDeviceStatus] ?? {
      color: 'default',
      label: status,
    }
  );
}

// 租户下拉是「有就用、没有就退回手输」：拉取需要 tenant:read，平台运维账号
// 不一定持有该权限，而登记设备本身只要求 robot:device:write。
const tenantOptions = ref<Array<{ label: string; value: string }>>([]);

const registerOpen = ref(false);
const registerSubmitting = ref(false);

const registerFields = computed<FormField[]>(() => [
  {
    component: 'input',
    label: $t('page.robot.device.form.robotId'),
    name: 'robot_id',
    placeholder: $t('page.robot.device.form.robotIdHint'),
    required: true,
    span: 2,
  },
  tenantOptions.value.length > 0
    ? {
        component: 'select' as const,
        label: $t('page.robot.device.form.tenant'),
        name: 'tenant_id',
        options: tenantOptions.value,
        placeholder: $t('page.robot.device.form.tenantHint'),
        required: true,
        span: 2,
      }
    : {
        component: 'input' as const,
        label: $t('page.robot.device.form.tenant'),
        name: 'tenant_id',
        placeholder: $t('page.robot.device.form.tenantManual'),
        required: true,
        span: 2,
      },
  {
    component: 'textarea',
    label: $t('page.robot.device.form.fingerprint'),
    name: 'certificate_fingerprint',
    placeholder: $t('page.robot.device.form.fingerprintHint'),
    required: true,
    rows: 2,
    span: 2,
  },
  {
    component: 'input',
    label: $t('page.robot.device.form.profile'),
    name: 'profile',
    placeholder: $t('page.robot.device.form.profileHint'),
    required: true,
    span: 2,
  },
]);

async function fetchList() {
  loading.value = true;
  try {
    const values = await queryFormApi.getValues();
    const result = await listRobotDevicesApi({
      keyword: values.keyword || undefined,
      page: pagination.current,
      pageSize: pagination.pageSize,
      status: values.status || undefined,
      tenant_id: values.tenant_id || undefined,
    });
    rows.value = result.items;
    pagination.total = result.total;
  } finally {
    loading.value = false;
  }
}

async function loadTenantOptions() {
  try {
    const result = await listTenantsApi({ pageSize: 50 });
    tenantOptions.value = result.items.map((tenant) => ({
      label: `${tenant.name}（${tenant.id}）`,
      value: tenant.id,
    }));
  } catch {
    // 无 tenant:read 时保持手输，不阻断设备登记。
    tenantOptions.value = [];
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

async function handleRegister(payload: Record<string, any>) {
  // 后端会 trim + ToLower，这里先归一化并把非法输入挡在请求之前，
  // 避免「提交成功但指纹被拒」这种需要看服务端错误才知道的往返。
  const fingerprint = normalizeFingerprint(
    payload.certificate_fingerprint ?? '',
  );
  const issue = validateFingerprint(fingerprint);
  if (issue) {
    message.error($t(`page.robot.device.fingerprintIssue.${issue}`));
    return;
  }
  registerSubmitting.value = true;
  try {
    await registerRobotDeviceApi({
      certificate_fingerprint: fingerprint,
      profile: String(payload.profile).trim(),
      robot_id: String(payload.robot_id).trim(),
      tenant_id: String(payload.tenant_id).trim(),
    });
    message.success($t('page.robot.device.registerSuccess'));
    registerOpen.value = false;
    await fetchList();
  } catch {
    // 错误已由全局请求拦截器提示
  } finally {
    registerSubmitting.value = false;
  }
}

function toggleStatus(record: RobotDevice) {
  const next: RobotDeviceStatus =
    record.status === 'active' ? 'disabled' : 'active';
  Modal.confirm({
    cancelText: $t('page.robot.common.cancel'),
    content:
      next === 'disabled'
        ? $t('page.robot.device.disableHint')
        : $t('page.robot.device.enableHint'),
    okText: $t('page.robot.common.confirm'),
    onOk: async () => {
      await setRobotDeviceStatusApi(record.robot_id, next);
      message.success(
        $t(
          next === 'disabled'
            ? 'page.robot.device.disableSuccess'
            : 'page.robot.device.enableSuccess',
          { id: record.robot_id },
        ),
      );
      await fetchList();
    },
    title: $t(
      next === 'disabled'
        ? 'page.robot.device.disableTitle'
        : 'page.robot.device.enableTitle',
      { id: record.robot_id },
    ),
  });
}

function openDetail(record: RobotDevice) {
  // 走前端路由而不是 location.assign：后者会整页重载、丢掉当前筛选条件。
  router.push(`/robot/device/${encodeURIComponent(record.robot_id)}`);
}

onMounted(async () => {
  await fetchList();
  await loadTenantOptions();
});
</script>

<template>
  <Page>
    <div :class="listQueryCardClass">
      <div class="mb-3 flex flex-wrap items-center justify-between gap-3">
        <QueryForm class="min-w-0 flex-1" />
        <Button
          v-access:code="'robot:device:write'"
          type="primary"
          @click="registerOpen = true"
        >
          {{ $t('page.robot.device.register') }}
        </Button>
      </div>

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
            <div class="font-medium">{{ record.robot_id }}</div>
            <div class="text-muted-foreground text-xs">
              {{ record.profile }}
            </div>
          </template>
          <template v-else-if="column.key === 'status'">
            <Tag :color="statusMeta(record.status).color">
              {{ statusMeta(record.status).label }}
            </Tag>
          </template>
          <template v-else-if="column.key === 'certificate_fingerprint'">
            <Tooltip :title="record.certificate_fingerprint">
              <span class="font-mono text-xs">
                {{ shortenFingerprint(record.certificate_fingerprint) }}
              </span>
            </Tooltip>
          </template>
          <template v-else-if="column.key === 'actions'">
            <Button
              size="small"
              type="link"
              @click="openDetail(record as RobotDevice)"
            >
              {{ $t('page.robot.common.detail') }}
            </Button>
            <Button
              v-access:code="'robot:device:write'"
              danger
              size="small"
              type="link"
              @click="toggleStatus(record as RobotDevice)"
            >
              {{
                record.status === 'active'
                  ? $t('page.robot.device.disable')
                  : $t('page.robot.device.enable')
              }}
            </Button>
          </template>
        </template>
      </AdminListTable>

      <p class="text-muted-foreground mt-3 text-xs">
        {{ $t('page.robot.device.listHint') }}
      </p>
    </div>

    <FormModal
      v-model:open="registerOpen"
      :fields="registerFields"
      :loading="registerSubmitting"
      :submit-text="$t('page.robot.device.register')"
      :title="$t('page.robot.device.register')"
      @submit="handleRegister"
    />
  </Page>
</template>
