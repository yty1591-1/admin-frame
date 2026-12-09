<script lang="ts" setup>
import type { TableColumnsType, TablePaginationConfig } from 'ant-design-vue';

import type { FormField } from '../../iam/components/types';

import type {
  RobotDevice,
  RobotDeviceModel,
  RobotDeviceStatus,
  RobotInstallLink,
  RobotLifecycle,
  RobotTunnelDispatch,
} from '#/api';

import { computed, onMounted, reactive, ref } from 'vue';
import { useRouter } from 'vue-router';

import { useVbenForm } from '@vben/app-kernel/adapter/form';
import { Page } from '@vben/common-ui';
import { $t } from '@vben/locales';

import { Button, Empty, Input, message, Modal, Tag } from 'ant-design-vue';

import {
  createRobotInstallLinkApi,
  deriveLifecycle,
  extractModelCode,
  listRobotDevicesApi,
  listRobotModelsApi,
  listTenantsApi,
  registerRobotDeviceApi,
  setRobotDeviceStatusApi,
} from '#/api';
import { AdminListTable } from '#/components/admin-list-table';
import { listQueryCardClass, withListQueryForm } from '#/utils/list-query-form';

import FormModal from '../../iam/components/form-modal.vue';

defineOptions({ name: 'RobotDeviceList' });

const router = useRouter();

const models = ref<RobotDeviceModel[]>([]);
const modelOptions = computed(() =>
  models.value
    .filter((m) => m.status === 'active')
    .map((m) => ({
      label: `${m.model_code} · ${m.name}`,
      value: m.model_code,
    })),
);
const modelNameByCode = computed(() => {
  const map = new Map<string, string>();
  for (const m of models.value) {
    map.set(m.model_code, m.name);
  }
  return map;
});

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
          options: [] as Array<{ label: string; value: string }>,
          placeholder: $t('page.robot.device.filter.model'),
        },
        fieldName: 'model_code',
        label: $t('page.robot.device.filter.model'),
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
    width: 200,
  },
  {
    key: 'model',
    title: $t('page.robot.device.col.model'),
    width: 140,
  },
  {
    dataIndex: 'tenant_id',
    key: 'tenant_id',
    title: $t('page.robot.device.col.tenant'),
    width: 180,
  },
  {
    key: 'lifecycle',
    title: $t('page.robot.device.col.lifecycle'),
    width: 120,
  },
  {
    dataIndex: 'status',
    key: 'status',
    title: $t('page.robot.device.col.status'),
    width: 110,
  },
  {
    key: 'observedAt',
    title: $t('page.robot.device.col.observedAt'),
    width: 180,
  },
  { key: 'actions', title: $t('page.robot.common.actions'), width: 220 },
];

const statusMap: Record<RobotDeviceStatus, { color: string; label: string }> = {
  active: { color: 'success', label: $t('page.robot.status.active') },
  disabled: { color: 'warning', label: $t('page.robot.status.disabled') },
};

const lifecycleMap: Record<RobotLifecycle, { color: string; label: string }> = {
  disabled: {
    color: 'default',
    label: $t('page.robot.lifecycle.disabled'),
  },
  online: { color: 'success', label: $t('page.robot.lifecycle.online') },
  pending_install: {
    color: 'warning',
    label: $t('page.robot.lifecycle.pending_install'),
  },
};

function statusMeta(status: string) {
  return (
    statusMap[status as RobotDeviceStatus] ?? {
      color: 'default',
      label: status,
    }
  );
}

function lifecycleOf(record: RobotDevice) {
  return lifecycleMap[
    deriveLifecycle(record.status, record.certificate_fingerprint)
  ];
}

function modelOf(record: RobotDevice) {
  const code = extractModelCode(record.robot_id);
  if (!code) {
    return { code: record.profile || '—', name: '' };
  }
  return { code, name: modelNameByCode.value.get(code) ?? '' };
}

const tenantOptions = ref<Array<{ label: string; value: string }>>([]);

const registerOpen = ref(false);
const registerSubmitting = ref(false);

const issuedLink = ref<RobotInstallLink>();
const issueModalOpen = ref(false);
const issueSubmitting = ref(false);

const registerFields = computed<FormField[]>(() => [
  {
    component: 'select',
    label: $t('page.robot.device.form.modelCode'),
    name: 'model_code',
    options: modelOptions.value,
    placeholder: $t('page.robot.device.form.modelCodeHint'),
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
        required: false,
        showSearch: true,
        span: 2,
      }
    : {
        component: 'input' as const,
        label: $t('page.robot.device.form.tenant'),
        name: 'tenant_id',
        placeholder: $t('page.robot.device.form.tenantManual'),
        required: false,
        span: 2,
      },
]);

const showEmpty = computed(
  () => !loading.value && rows.value.length === 0 && pagination.total === 0,
);

async function fetchList() {
  loading.value = true;
  try {
    const values = await queryFormApi.getValues();
    const result = await listRobotDevicesApi({
      keyword: values.keyword || undefined,
      model_code: values.model_code || undefined,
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

async function loadModels() {
  try {
    const result = await listRobotModelsApi();
    models.value = result.items ?? [];
  } catch {
    models.value = [];
  }
  queryFormApi.updateSchema([
    {
      componentProps: {
        allowClear: true,
        options: modelOptions.value,
        placeholder: $t('page.robot.device.filter.model'),
      },
      fieldName: 'model_code',
    },
  ]);
}

async function loadTenantOptions() {
  try {
    const result = await listTenantsApi({ pageSize: 50 });
    tenantOptions.value = result.items.map((tenant) => ({
      label: `${tenant.name}（${tenant.id}）`,
      value: tenant.id,
    }));
  } catch {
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
  registerSubmitting.value = true;
  try {
    const created = await registerRobotDeviceApi({
      model_code: String(payload.model_code ?? '')
        .trim()
        .toUpperCase(),
      tenant_id: String(payload.tenant_id ?? '').trim() || undefined,
    });
    message.success(
      $t('page.robot.device.registerSuccess', { id: created.robot_id }),
    );
    registerOpen.value = false;
    await fetchList();
  } catch {
    // 全局拦截器已提示
  } finally {
    registerSubmitting.value = false;
  }
}

function disconnectLabel(value: RobotTunnelDispatch | undefined) {
  if (!value) {
    return '';
  }
  const key = `page.robot.disconnect.${value}` as const;
  return $t(key);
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
    okText:
      next === 'disabled'
        ? $t('page.robot.device.disable')
        : $t('page.robot.common.confirm'),
    okType: next === 'disabled' ? 'danger' : 'primary',
    onOk: async () => {
      const result = await setRobotDeviceStatusApi(record.robot_id, next);
      message.success(
        $t(
          next === 'disabled'
            ? 'page.robot.device.disableSuccess'
            : 'page.robot.device.enableSuccess',
          { id: record.robot_id },
        ),
      );
      if (next === 'disabled' && result.tunnel_disconnect) {
        message.info(
          $t('page.robot.device.disableDisconnect', {
            result: disconnectLabel(result.tunnel_disconnect),
          }),
        );
      }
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
  router.push(`/robot/device/${encodeURIComponent(record.robot_id)}`);
}

async function issueInstallLink(record: RobotDevice) {
  issueSubmitting.value = true;
  try {
    issuedLink.value = await createRobotInstallLinkApi(record.robot_id);
    issueModalOpen.value = true;
    message.success($t('page.robot.install.issueSuccess'));
  } catch {
    // 全局拦截器已提示
  } finally {
    issueSubmitting.value = false;
  }
}

function copyText(value: string | undefined) {
  if (!value) {
    return;
  }
  navigator.clipboard
    .writeText(value)
    .then(() => message.success($t('page.robot.common.copied')))
    .catch(() => message.error($t('page.robot.common.copyFailed')));
}

function copyInstallUrl() {
  copyText(issuedLink.value?.install_url);
}

function copyStage0Command() {
  copyText(issuedLink.value?.stage0_command);
}

onMounted(async () => {
  await Promise.all([loadModels(), loadTenantOptions()]);
  await fetchList();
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

      <div
        v-if="showEmpty"
        class="flex flex-col items-center justify-center gap-3 py-16"
      >
        <Empty :description="$t('page.robot.device.emptyTitle')" />
        <p class="text-muted-foreground max-w-lg text-center text-sm">
          {{ $t('page.robot.device.emptyHint') }}
        </p>
        <Button
          v-access:code="'robot:device:write'"
          type="primary"
          @click="registerOpen = true"
        >
          {{ $t('page.robot.device.register') }}
        </Button>
      </div>

      <AdminListTable
        v-else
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
              {{ $t('page.robot.device.snPermanent') }}
            </div>
          </template>
          <template v-else-if="column.key === 'model'">
            <div class="font-medium">
              {{ modelOf(record as RobotDevice).code }}
            </div>
            <div
              v-if="modelOf(record as RobotDevice).name"
              class="text-muted-foreground text-xs"
            >
              {{ modelOf(record as RobotDevice).name }}
            </div>
          </template>
          <template v-else-if="column.key === 'tenant_id'">
            <template v-if="record.tenant_id">
              <div>{{ record.tenant_id }}</div>
            </template>
            <template v-else>
              <div>—</div>
              <div class="text-muted-foreground text-xs">
                {{ $t('page.robot.device.tenantUnassigned') }}
              </div>
            </template>
          </template>
          <template v-else-if="column.key === 'lifecycle'">
            <Tag :color="lifecycleOf(record as RobotDevice).color">
              {{ lifecycleOf(record as RobotDevice).label }}
            </Tag>
          </template>
          <template v-else-if="column.key === 'status'">
            <Tag :color="statusMeta(record.status).color">
              {{ statusMeta(record.status).label }}
            </Tag>
          </template>
          <template v-else-if="column.key === 'observedAt'">
            <template v-if="record.certificate_fingerprint">
              <div>{{ record.updated_at }}</div>
              <div class="text-muted-foreground text-xs">
                {{ $t('page.robot.device.col.updatedNotOnline') }}
              </div>
            </template>
            <span v-else class="text-muted-foreground">—</span>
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
              v-if="
                deriveLifecycle(
                  record.status,
                  record.certificate_fingerprint,
                ) === 'pending_install'
              "
              v-access:code="'robot:device:write'"
              :loading="issueSubmitting"
              size="small"
              type="link"
              @click="issueInstallLink(record as RobotDevice)"
            >
              {{ $t('page.robot.device.installLink') }}
            </Button>
            <Button
              v-access:code="'robot:device:write'"
              :danger="record.status === 'active'"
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

      <p v-if="!showEmpty" class="text-muted-foreground mt-3 text-xs">
        {{ $t('page.robot.device.listHint') }}
      </p>
    </div>

    <FormModal
      v-model:open="registerOpen"
      :fields="registerFields"
      :loading="registerSubmitting"
      :submit-text="$t('page.robot.device.registerSubmit')"
      :title="$t('page.robot.device.register')"
      @submit="handleRegister"
    />

    <Modal
      v-model:open="issueModalOpen"
      :footer="null"
      :title="$t('page.robot.install.issueTitle')"
      :width="720"
      destroy-on-close
    >
      <p class="text-muted-foreground mb-2 text-xs">
        {{ $t('page.robot.install.issueSuccess') }}
      </p>
      <p class="mb-3 text-xs text-amber-700 dark:text-amber-400">
        {{ $t('page.robot.install.onceWarning') }}
      </p>

      <template
        v-if="issuedLink?.stage0_available && issuedLink.stage0_command"
      >
        <p class="mb-1 text-sm font-medium">
          {{ $t('page.robot.install.stage0Label') }}
        </p>
        <p class="text-muted-foreground mb-2 text-xs">
          {{ $t('page.robot.install.stage0Hint') }}
        </p>
        <Input.TextArea
          :rows="8"
          :value="issuedLink.stage0_command"
          class="font-mono text-xs"
          readonly
        />
        <div class="mt-2 mb-4 flex justify-end">
          <Button type="primary" @click="copyStage0Command">
            {{ $t('page.robot.install.copyCommand') }}
          </Button>
        </div>
      </template>
      <p v-else class="text-muted-foreground mb-4 text-xs">
        {{ $t('page.robot.install.stage0Unavailable') }}
      </p>

      <p class="mb-1 text-sm font-medium">
        {{ $t('page.robot.install.urlLabel') }}
      </p>
      <p class="text-muted-foreground mb-2 text-xs">
        {{ $t('page.robot.install.urlHint') }}
      </p>
      <Input.TextArea
        :rows="3"
        :value="issuedLink?.install_url"
        class="font-mono text-xs"
        readonly
      />
      <div class="mt-3 flex justify-end gap-2">
        <Button @click="copyInstallUrl">
          {{ $t('page.robot.install.copyUrl') }}
        </Button>
        <Button type="primary" @click="issueModalOpen = false">
          {{ $t('page.robot.common.confirm') }}
        </Button>
      </div>
    </Modal>
  </Page>
</template>
