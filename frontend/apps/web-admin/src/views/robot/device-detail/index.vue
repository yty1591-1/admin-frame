<script lang="ts" setup>
import type { TableColumnsType } from 'ant-design-vue';

import type { FormField } from '../../iam/components/types';

import type {
  RobotDevice,
  RobotDeviceVersion,
  RobotKeySetStatus,
  RobotKeySetVersion,
} from '#/api';

import { computed, onMounted, ref } from 'vue';
import { useRoute, useRouter } from 'vue-router';

import { Page } from '@vben/common-ui';
import { $t } from '@vben/locales';

import {
  Button,
  Descriptions,
  message,
  Modal,
  TabPane,
  Tabs,
  Tag,
} from 'ant-design-vue';

import {
  getRobotDeviceApi,
  getRobotDeviceVersionApi,
  listRobotKeySetVersionsApi,
  revokeRobotKeySetApi,
  stageRobotKeySetApi,
  validateJwksText,
} from '#/api';
import { AdminListTable } from '#/components/admin-list-table';
import { listQueryCardClass } from '#/utils/list-query-form';

import FormModal from '../../iam/components/form-modal.vue';

defineOptions({ name: 'RobotDeviceDetail' });

const route = useRoute();
const router = useRouter();

const robotId = computed(() => {
  const raw = route.params.robot_id;
  return Array.isArray(raw) ? (raw[0] ?? '') : (raw ?? '');
});

const activeTab = ref('keys');
const device = ref<RobotDevice>();
const deviceLoading = ref(false);

const keyVersions = ref<RobotKeySetVersion[]>([]);
const keysLoading = ref(false);

const ledger = ref<RobotDeviceVersion>();
const ledgerLoading = ref(false);
/** 台账 404 是「设备还没登录上报」，与「设备不存在」是两件事，要分开呈现。 */
const ledgerMissing = ref(false);

const stageOpen = ref(false);
const stageSubmitting = ref(false);

const statusMap: Record<string, { color: string; label: string }> = {
  active: { color: 'success', label: $t('page.robot.status.active') },
  disabled: { color: 'default', label: $t('page.robot.status.disabled') },
};

const keyStatusMap: Record<
  RobotKeySetStatus,
  { color: string; label: string }
> = {
  active: { color: 'success', label: $t('page.robot.keys.status.active') },
  provisioning: {
    color: 'warning',
    label: $t('page.robot.keys.status.provisioning'),
  },
  retired: { color: 'default', label: $t('page.robot.keys.status.retired') },
  revoked: { color: 'error', label: $t('page.robot.keys.status.revoked') },
};

const dispatchMap: Record<string, string> = {
  failed: $t('page.robot.dispatch.failed'),
  offline: $t('page.robot.dispatch.offline'),
  sent: $t('page.robot.dispatch.sent'),
  unconfigured: $t('page.robot.dispatch.unconfigured'),
};

const keyColumns: TableColumnsType = [
  {
    dataIndex: 'version',
    key: 'version',
    title: $t('page.robot.keys.col.version'),
    width: 160,
  },
  {
    dataIndex: 'status',
    key: 'status',
    title: $t('page.robot.keys.col.status'),
    width: 160,
  },
  {
    dataIndex: 'created_at',
    key: 'created_at',
    title: $t('page.robot.keys.col.createdAt'),
    width: 200,
  },
];

const stageFields = computed<FormField[]>(() => [
  {
    component: 'input',
    label: $t('page.robot.keys.form.version'),
    name: 'version',
    placeholder: $t('page.robot.keys.form.versionHint'),
    required: true,
    span: 2,
  },
  {
    component: 'textarea',
    label: $t('page.robot.keys.form.jwks'),
    name: 'jwks',
    placeholder: $t('page.robot.keys.form.jwksHint'),
    required: true,
    rows: 8,
    span: 2,
  },
]);

function statusMeta(status: string) {
  return statusMap[status] ?? { color: 'default', label: status };
}

function keyStatusMeta(status: string) {
  return (
    keyStatusMap[status as RobotKeySetStatus] ?? {
      color: 'default',
      label: status,
    }
  );
}

function isNotFound(error: unknown): boolean {
  const data = (error as { response?: { data?: { code?: number } } })?.response
    ?.data;
  return data?.code === 40_400;
}

async function fetchDevice() {
  if (!robotId.value) {
    return;
  }
  deviceLoading.value = true;
  try {
    device.value = await getRobotDeviceApi(robotId.value);
  } catch {
    // 错误已由全局请求拦截器提示
  } finally {
    deviceLoading.value = false;
  }
}

async function fetchKeyVersions() {
  if (!robotId.value) {
    return;
  }
  keysLoading.value = true;
  try {
    const result = await listRobotKeySetVersionsApi(robotId.value);
    keyVersions.value = result.items;
  } catch {
    keyVersions.value = [];
  } finally {
    keysLoading.value = false;
  }
}

async function fetchLedger() {
  if (!robotId.value) {
    return;
  }
  ledgerLoading.value = true;
  ledgerMissing.value = false;
  try {
    ledger.value = await getRobotDeviceVersionApi(robotId.value);
  } catch (error) {
    ledger.value = undefined;
    ledgerMissing.value = isNotFound(error);
  } finally {
    ledgerLoading.value = false;
  }
}

async function handleStage(payload: Record<string, any>) {
  const issue = validateJwksText(String(payload.jwks ?? ''));
  if (issue) {
    message.error($t(`page.robot.keys.jwksIssue.${issue}`));
    return;
  }
  stageSubmitting.value = true;
  try {
    const staged = await stageRobotKeySetApi(robotId.value, {
      jwks: String(payload.jwks).trim(),
      version: String(payload.version).trim(),
    });
    // 首版预置即生效，轮换才等回执；两种结果给不同提示，
    // 统一说「等待回执」会让运维以为首版还要等，或以为轮换已生效。
    if (staged.status === 'active') {
      message.success(
        $t('page.robot.keys.stagedActive', { version: staged.version }),
      );
    } else {
      message.info(
        $t('page.robot.keys.stagedPending', { version: staged.version }),
      );
    }
    stageOpen.value = false;
    await fetchKeyVersions();
  } catch {
    // 错误已由全局请求拦截器提示
  } finally {
    stageSubmitting.value = false;
  }
}

function confirmRevoke() {
  Modal.confirm({
    cancelText: $t('page.robot.common.cancel'),
    content: $t('page.robot.keys.revokeHint'),
    okButtonProps: { danger: true },
    okText: $t('page.robot.keys.revoke'),
    onOk: async () => {
      const result = await revokeRobotKeySetApi(robotId.value);
      // 必须展示下发结果：只看「已吊销」会以为设备侧已经收到指令，
      // 而 offline / unconfigured 时指令其实没送到隧道。
      message.warning(
        $t('page.robot.keys.revokeDone', {
          dispatch:
            dispatchMap[result.tunnel_dispatch] ?? result.tunnel_dispatch,
        }),
      );
      await fetchKeyVersions();
    },
    title: $t('page.robot.keys.revokeTitle', { id: robotId.value }),
  });
}

function copyFingerprint() {
  const fingerprint = device.value?.certificate_fingerprint;
  if (!fingerprint) {
    return;
  }
  navigator.clipboard
    .writeText(fingerprint)
    .then(() => message.success($t('page.robot.common.copied')))
    .catch(() => message.error($t('page.robot.common.copyFailed')));
}

onMounted(async () => {
  await fetchDevice();
  await Promise.all([fetchKeyVersions(), fetchLedger()]);
});
</script>

<template>
  <Page>
    <div :class="listQueryCardClass">
      <div class="mb-3 flex flex-wrap items-center justify-between gap-3">
        <div class="flex items-center gap-3">
          <Button size="small" @click="router.push('/robot/device')">
            {{ $t('page.robot.common.back') }}
          </Button>
          <span class="text-base font-medium">
            {{ robotId || $t('page.robot.detail.missingId') }}
          </span>
          <Button
            v-if="robotId"
            v-access:code="'robot:control:read'"
            size="small"
            @click="
              router.push(`/robot/control/${encodeURIComponent(robotId)}`)
            "
          >
            {{ $t('page.robot.menu.control') }}
          </Button>
          <Tag v-if="device" :color="statusMeta(device.status).color">
            {{ statusMeta(device.status).label }}
          </Tag>
        </div>
      </div>

      <Descriptions
        v-if="device"
        :column="2"
        :loading="deviceLoading"
        bordered
        size="small"
      >
        <Descriptions.Item :label="$t('page.robot.device.col.tenant')">
          {{ device.tenant_id }}
        </Descriptions.Item>
        <Descriptions.Item :label="$t('page.robot.device.form.profile')">
          {{ device.profile }}
        </Descriptions.Item>
        <Descriptions.Item
          :label="$t('page.robot.device.col.fingerprint')"
          :span="2"
        >
          <span class="font-mono text-xs break-all">
            {{ device.certificate_fingerprint }}
          </span>
          <Button
            class="ml-2"
            size="small"
            type="link"
            @click="copyFingerprint"
          >
            {{ $t('page.robot.common.copy') }}
          </Button>
        </Descriptions.Item>
        <Descriptions.Item :label="$t('page.robot.detail.createdAt')">
          {{ device.created_at }}
        </Descriptions.Item>
        <Descriptions.Item :label="$t('page.robot.detail.updatedAt')">
          {{ device.updated_at }}
        </Descriptions.Item>
      </Descriptions>

      <Tabs v-model:active-key="activeTab" class="mt-4">
        <TabPane key="keys" :tab="$t('page.robot.detail.tabKeys')">
          <div class="mb-3 flex flex-wrap items-center gap-3">
            <Button
              v-access:code="'robot:keys:write'"
              type="primary"
              @click="stageOpen = true"
            >
              {{ $t('page.robot.keys.stage') }}
            </Button>
            <Button
              v-access:code="'robot:keys:write'"
              danger
              @click="confirmRevoke"
            >
              {{ $t('page.robot.keys.revoke') }}
            </Button>
          </div>

          <AdminListTable
            :columns="keyColumns"
            :data-source="keyVersions"
            :loading="keysLoading"
            :pagination="false"
            row-key="version"
          >
            <template #bodyCell="{ column, record }">
              <template v-if="column.key === 'status'">
                <Tag :color="keyStatusMeta(record.status).color">
                  {{ keyStatusMeta(record.status).label }}
                </Tag>
              </template>
            </template>
          </AdminListTable>

          <p class="text-muted-foreground mt-3 text-xs">
            {{ $t('page.robot.keys.noJwksHint') }}
          </p>
        </TabPane>

        <TabPane key="ledger" :tab="$t('page.robot.detail.tabLedger')">
          <Descriptions
            v-if="ledger"
            :column="2"
            :loading="ledgerLoading"
            bordered
            size="small"
          >
            <Descriptions.Item :label="$t('page.robot.ledger.firmware')">
              {{ ledger.firmware_version || $t('page.robot.ledger.unknown') }}
              <Tag v-if="!ledger.firmware_known" class="ml-1">
                {{ $t('page.robot.ledger.unparsable') }}
              </Tag>
            </Descriptions.Item>
            <Descriptions.Item :label="$t('page.robot.ledger.profile')">
              {{ ledger.ros_profile || $t('page.robot.ledger.unknown') }}
            </Descriptions.Item>
            <Descriptions.Item :label="$t('page.robot.ledger.distro')">
              {{ ledger.ros_distro || $t('page.robot.ledger.unknown') }}
            </Descriptions.Item>
            <Descriptions.Item :label="$t('page.robot.ledger.observedAt')">
              {{ ledger.observed_at }}
            </Descriptions.Item>
            <Descriptions.Item
              :label="$t('page.robot.ledger.issues')"
              :span="2"
            >
              <template v-if="ledger.issues.length === 0">
                {{ $t('page.robot.ledger.noIssues') }}
              </template>
              <template v-else>
                <Tag
                  v-for="issue in ledger.issues"
                  :key="issue"
                  color="warning"
                >
                  {{ issue }}
                </Tag>
              </template>
            </Descriptions.Item>
          </Descriptions>

          <p v-else-if="!ledgerLoading" class="text-muted-foreground text-sm">
            {{
              ledgerMissing
                ? $t('page.robot.ledger.notReported')
                : $t('page.robot.ledger.loadFailed')
            }}
          </p>

          <p class="text-muted-foreground mt-3 text-xs">
            {{ $t('page.robot.ledger.observedHint') }}
          </p>
        </TabPane>
      </Tabs>
    </div>

    <FormModal
      v-model:open="stageOpen"
      :fields="stageFields"
      :loading="stageSubmitting"
      :submit-text="$t('page.robot.keys.stage')"
      :title="$t('page.robot.keys.stage')"
      :width="720"
      @submit="handleStage"
    />
  </Page>
</template>
