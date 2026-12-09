<script lang="ts" setup>
import type { TableColumnsType } from 'ant-design-vue';

import type { FormField } from '../../iam/components/types';

import type {
  RobotDevice,
  RobotDeviceVersion,
  RobotInstallLink,
  RobotInstallStatus,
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
  Input,
  message,
  Modal,
  TabPane,
  Tabs,
  Tag,
} from 'ant-design-vue';

import {
  createRobotInstallLinkApi,
  deriveLifecycle,
  extractModelCode,
  getRobotDeviceApi,
  getRobotDeviceVersionApi,
  getRobotInstallStatusApi,
  listRobotKeySetVersionsApi,
  listRobotModelsApi,
  revokeRobotKeySetApi,
  shortenFingerprint,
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

const activeTab = ref('install');
const device = ref<RobotDevice>();
const deviceLoading = ref(false);
const modelName = ref('');

const keyVersions = ref<RobotKeySetVersion[]>([]);
const keysLoading = ref(false);

const ledger = ref<RobotDeviceVersion>();
const ledgerLoading = ref(false);
/** 台账 404 是「设备还没登录上报」，与「设备不存在」是两件事，要分开呈现。 */
const ledgerMissing = ref(false);

const stageOpen = ref(false);
const stageSubmitting = ref(false);

const installStatus = ref<RobotInstallStatus>();
const installLoading = ref(false);
const issueSubmitting = ref(false);
const issuedLink = ref<RobotInstallLink>();
const issueModalOpen = ref(false);

const statusMap: Record<string, { color: string; label: string }> = {
  active: { color: 'success', label: $t('page.robot.status.active') },
  disabled: { color: 'warning', label: $t('page.robot.status.disabled') },
};

const lifecycleMap = {
  disabled: {
    color: 'default',
    label: $t('page.robot.lifecycle.disabled'),
  },
  online: { color: 'success', label: $t('page.robot.lifecycle.online') },
  pending_install: {
    color: 'warning',
    label: $t('page.robot.lifecycle.pending_install'),
  },
} as const;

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

const modelCode = computed(() =>
  device.value ? extractModelCode(device.value.robot_id) : '',
);

const lifecycleMeta = computed(() => {
  if (!device.value) {
    return lifecycleMap.pending_install;
  }
  return lifecycleMap[
    deriveLifecycle(device.value.status, device.value.certificate_fingerprint)
  ];
});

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
    const code = extractModelCode(device.value.robot_id);
    if (code) {
      try {
        const models = await listRobotModelsApi();
        modelName.value =
          models.items.find((m) => m.model_code === code)?.name ?? '';
      } catch {
        modelName.value = '';
      }
    } else {
      modelName.value = '';
    }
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

async function fetchInstallStatus() {
  if (!robotId.value) {
    return;
  }
  installLoading.value = true;
  try {
    installStatus.value = await getRobotInstallStatusApi(robotId.value);
  } catch {
    installStatus.value = undefined;
  } finally {
    installLoading.value = false;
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

async function issueInstallLink() {
  if (!robotId.value) {
    return;
  }
  issueSubmitting.value = true;
  try {
    issuedLink.value = await createRobotInstallLinkApi(robotId.value);
    issueModalOpen.value = true;
    message.success($t('page.robot.install.issueSuccess'));
    await fetchInstallStatus();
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
  await fetchDevice();
  await Promise.all([fetchKeyVersions(), fetchLedger(), fetchInstallStatus()]);
});
</script>

<template>
  <Page>
    <div :class="listQueryCardClass">
      <div class="mb-3 flex flex-wrap items-center justify-between gap-3">
        <div class="flex flex-wrap items-center gap-3">
          <Button size="small" @click="router.push('/robot/device')">
            {{ $t('page.robot.common.back') }}
          </Button>
          <span class="text-base font-medium">
            {{ robotId || $t('page.robot.detail.missingId') }}
          </span>
          <Tag v-if="device" :color="lifecycleMeta.color">
            {{ lifecycleMeta.label }}
          </Tag>
          <Tag v-if="device" :color="statusMeta(device.status).color">
            {{ statusMeta(device.status).label }}
          </Tag>
        </div>
        <div class="flex flex-wrap items-center gap-2">
          <Button
            v-access:code="'robot:device:write'"
            :loading="issueSubmitting"
            @click="issueInstallLink"
          >
            {{ $t('page.robot.install.issue') }}
          </Button>
          <Button
            v-if="robotId"
            v-access:code="'robot:control:read'"
            type="primary"
            @click="
              router.push(`/robot/control/${encodeURIComponent(robotId)}`)
            "
          >
            {{ $t('page.robot.detail.openControl') }}
          </Button>
        </div>
      </div>

      <Descriptions
        v-if="device"
        :column="2"
        :loading="deviceLoading"
        bordered
        size="small"
      >
        <Descriptions.Item :label="$t('page.robot.detail.model')">
          {{ modelCode || device.profile || '—' }}
          <span v-if="modelName" class="text-muted-foreground ml-1 text-xs">
            {{ modelName }}
          </span>
        </Descriptions.Item>
        <Descriptions.Item :label="$t('page.robot.device.col.tenant')">
          <template v-if="device.tenant_id">
            {{ device.tenant_id }}
          </template>
          <span v-else class="text-muted-foreground text-xs">
            {{ $t('page.robot.device.tenantUnassigned') }}
          </span>
        </Descriptions.Item>
        <Descriptions.Item
          :label="$t('page.robot.device.col.fingerprint')"
          :span="2"
        >
          <template v-if="device.certificate_fingerprint">
            <Tag color="success">
              {{ $t('page.robot.detail.fingerprintBound') }}
            </Tag>
            <span class="ml-2 font-mono text-xs">
              {{ shortenFingerprint(device.certificate_fingerprint) }}
            </span>
            <Button
              class="ml-2"
              size="small"
              type="link"
              @click="copyFingerprint"
            >
              {{ $t('page.robot.common.copy') }}
            </Button>
          </template>
          <span v-else class="text-muted-foreground text-xs">
            {{ $t('page.robot.detail.fingerprintUnbound') }}
          </span>
        </Descriptions.Item>
        <Descriptions.Item :label="$t('page.robot.detail.createdAt')">
          {{ device.created_at }}
        </Descriptions.Item>
        <Descriptions.Item :label="$t('page.robot.detail.updatedAt')">
          {{ device.updated_at }}
        </Descriptions.Item>
      </Descriptions>

      <Tabs v-model:active-key="activeTab" class="mt-4">
        <TabPane key="install" :tab="$t('page.robot.detail.tabInstall')">
          <p class="text-muted-foreground mb-3 text-xs">
            {{ $t('page.robot.install.identityHint') }}
          </p>
          <div class="mb-3 flex flex-wrap items-center gap-3">
            <Tag
              :color="installStatus?.certificate_bound ? 'success' : 'default'"
            >
              {{
                installStatus?.certificate_bound
                  ? $t('page.robot.install.bound')
                  : $t('page.robot.install.unbound')
              }}
            </Tag>
            <Button
              v-access:code="'robot:device:write'"
              :loading="issueSubmitting"
              type="primary"
              @click="issueInstallLink"
            >
              {{ $t('page.robot.install.reissue') }}
            </Button>
            <Button :loading="installLoading" @click="fetchInstallStatus">
              {{ $t('page.robot.install.refreshStatus') }}
            </Button>
          </div>

          <Descriptions
            :column="2"
            :loading="installLoading"
            bordered
            size="small"
          >
            <Descriptions.Item :label="$t('page.robot.install.hasLink')">
              <template v-if="installStatus?.has_link">
                <Tag
                  :color="
                    installStatus.link_redeemed ? 'default' : 'processing'
                  "
                >
                  {{
                    installStatus.link_redeemed
                      ? $t('page.robot.install.linkRedeemed')
                      : $t('page.robot.install.linkOpen')
                  }}
                </Tag>
                <span
                  v-if="installStatus.link_expires_at"
                  class="text-muted-foreground ml-2 text-xs"
                >
                  {{ $t('page.robot.install.expiresAt') }}:
                  {{ installStatus.link_expires_at }}
                </span>
              </template>
              <span v-else class="text-muted-foreground text-xs">
                {{ $t('page.robot.install.noLink') }}
              </span>
            </Descriptions.Item>
            <Descriptions.Item :label="$t('page.robot.install.stage')">
              {{ installStatus?.stage || '—' }}
            </Descriptions.Item>
            <Descriptions.Item :label="$t('page.robot.install.status')">
              {{ installStatus?.status || '—' }}
            </Descriptions.Item>
            <Descriptions.Item :label="$t('page.robot.install.reportedAt')">
              {{ installStatus?.reported_at || '—' }}
            </Descriptions.Item>
            <Descriptions.Item
              :label="$t('page.robot.install.detail')"
              :span="2"
            >
              {{
                installStatus?.has_progress
                  ? installStatus.detail || '—'
                  : $t('page.robot.install.noProgress')
              }}
            </Descriptions.Item>
          </Descriptions>

          <p class="text-muted-foreground mt-3 text-xs">
            {{ $t('page.robot.install.hint') }}
          </p>
          <p class="text-muted-foreground mt-1 text-xs">
            {{ $t('page.robot.install.stageLegend') }}
          </p>
        </TabPane>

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
