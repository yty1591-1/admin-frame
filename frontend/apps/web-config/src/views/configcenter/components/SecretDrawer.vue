<script lang="ts" setup>
import type {
  ConfigSecret,
  ConfigSecretAccess,
  ConfigSecretGrant,
  ConfigSecretVersion,
} from '#/api';

import { computed, ref, watch } from 'vue';

import {
  Button,
  Descriptions,
  DescriptionsItem,
  Drawer,
  Form,
  FormItem,
  Input,
  message,
  Modal,
  Space,
  Table,
  TabPane,
  Tabs,
  Tag,
} from 'ant-design-vue';

import {
  createConfigSecretGrantApi,
  listConfigSecretAccessesApi,
  listConfigSecretGrantsApi,
  listConfigSecretVersionsApi,
  revokeConfigSecretGrantApi,
  rotateConfigSecretApi,
} from '#/api';

const props = defineProps<{
  secret: ConfigSecret | null;
}>();

const emit = defineEmits<{
  refreshed: [];
}>();

const open = defineModel<boolean>('open', { default: false });

const tab = ref('overview');
const loading = ref(false);
const versions = ref<ConfigSecretVersion[]>([]);
const grants = ref<ConfigSecretGrant[]>([]);
const accesses = ref<ConfigSecretAccess[]>([]);

const rotateOpen = ref(false);
const rotateReason = ref('');
const rotateSubmitting = ref(false);

const grantOpen = ref(false);
const grantIdentity = ref('');
const grantReason = ref('');
const grantSubmitting = ref(false);

const revokeOpen = ref(false);
const revokeGrantId = ref('');
const revokeIdentity = ref('');
const revokeReason = ref('');
const revokeSubmitting = ref(false);

const rotateFileName = ref('');
const rotateFile = ref<File | null>(null);

const title = computed(() =>
  props.secret ? `密钥 · ${shortName(props.secret.name)}` : '密钥',
);

const rotateCopy = computed(() => {
  const name = props.secret ? shortName(props.secret.name) : '';
  const algorithm = props.secret?.algorithm ?? '';
  if (algorithm === 'rsa-pem') {
    return {
      hint: '算法 rsa-pem。将生成新的密钥对，私钥不回显。',
      ok: '生成并轮换',
      title: `轮换密钥对：${name}`,
    };
  }
  if (algorithm === 'fcm-sa-json') {
    return {
      hint: '算法 fcm-sa-json。只接受文件，不在页面里打开内容。',
      ok: '确认上传',
      title: `上传凭据：${name}`,
    };
  }
  return {
    hint: '算法为随机字节。可自动生成时直接生成；否则只输入一次，提交后不再显示。',
    ok: '确认轮换',
    title: `轮换密钥：${name}`,
  };
});

const isFileRotate = computed(
  () => props.secret?.algorithm === 'fcm-sa-json',
);

const rotateDisabled = computed(
  () =>
    !rotateReason.value.trim() || (isFileRotate.value && !rotateFileName.value),
);

function shortName(name: string) {
  const parts = name.split('.');
  return parts[parts.length - 1] || name;
}

function onRotateFile(event: Event) {
  const file = (event.target as HTMLInputElement).files?.[0] ?? null;
  rotateFile.value = file;
  rotateFileName.value = file?.name ?? '';
}

async function loadDetail() {
  if (!props.secret) return;
  loading.value = true;
  try {
    const [v, g, a] = await Promise.all([
      listConfigSecretVersionsApi(props.secret.id),
      listConfigSecretGrantsApi(props.secret.id),
      listConfigSecretAccessesApi(props.secret.id),
    ]);
    versions.value = v;
    grants.value = g;
    accesses.value = a;
  } finally {
    loading.value = false;
  }
}

watch(
  () => [open.value, props.secret?.id] as const,
  ([isOpen]) => {
    if (isOpen && props.secret) {
      tab.value = 'overview';
      void loadDetail();
    }
  },
);

function openRotate() {
  rotateReason.value = '';
  rotateFileName.value = '';
  rotateFile.value = null;
  rotateOpen.value = true;
}

defineExpose({ openRotate });

async function confirmRotate() {
  if (!props.secret) return;
  if (!rotateReason.value.trim()) {
    message.warning('请填写原因后再提交');
    return;
  }
  if (isFileRotate.value && !rotateFile.value) {
    message.warning('请选择凭据文件');
    return;
  }
  rotateSubmitting.value = true;
  try {
    await rotateConfigSecretApi(props.secret.id, {
      file: rotateFile.value ?? undefined,
      reason: rotateReason.value,
      source: isFileRotate.value ? undefined : 'generate',
    });
    message.success('已轮换（明文不回显）');
    rotateOpen.value = false;
    await loadDetail();
    emit('refreshed');
  } catch (error) {
    message.error(error instanceof Error ? error.message : '轮换失败');
  } finally {
    rotateSubmitting.value = false;
  }
}

function openGrant() {
  grantIdentity.value = '';
  grantReason.value = '';
  grantOpen.value = true;
}

async function confirmGrant() {
  if (!props.secret) return;
  if (!grantIdentity.value.trim() || !grantReason.value.trim()) {
    message.warning('请填写服务身份与原因');
    return;
  }
  grantSubmitting.value = true;
  try {
    await createConfigSecretGrantApi(props.secret.id, {
      reason: grantReason.value,
      service_identity: grantIdentity.value,
    });
    message.success('已新增授权');
    grantOpen.value = false;
    await loadDetail();
  } catch (error) {
    message.error(error instanceof Error ? error.message : '授权失败');
  } finally {
    grantSubmitting.value = false;
  }
}

function openRevoke(grant: ConfigSecretGrant) {
  revokeGrantId.value = grant.id;
  revokeIdentity.value = grant.service_identity;
  revokeReason.value = '';
  revokeOpen.value = true;
}

async function confirmRevoke() {
  if (!props.secret || !revokeGrantId.value) return;
  if (!revokeReason.value.trim()) {
    message.warning('请填写原因后再提交');
    return;
  }
  revokeSubmitting.value = true;
  try {
    await revokeConfigSecretGrantApi(props.secret.id, revokeGrantId.value, {
      reason: revokeReason.value,
    });
    message.success('已吊销');
    revokeOpen.value = false;
    await loadDetail();
  } catch (error) {
    message.error(error instanceof Error ? error.message : '吊销失败');
  } finally {
    revokeSubmitting.value = false;
  }
}
</script>

<template>
  <Drawer
    v-model:open="open"
    :title="title"
    destroy-on-close
    width="480"
  >
    <template v-if="secret">
      <Tabs v-model:active-key="tab">
        <TabPane key="overview" tab="概览">
          <Space class="mb-3">
            <Tag>已配置</Tag>
            <Tag color="success">生效</Tag>
            <span class="text-muted-foreground text-sm">
              算法 {{ secret.algorithm }}
            </span>
          </Space>
          <Descriptions :column="1" size="small">
            <DescriptionsItem label="指纹">
              <code class="font-mono text-xs">{{ secret.fingerprint }}</code>
            </DescriptionsItem>
            <DescriptionsItem label="当前版本">
              {{ secret.active_version ?? '—' }}
            </DescriptionsItem>
            <DescriptionsItem label="负责人">
              {{ secret.owner }}
            </DescriptionsItem>
            <DescriptionsItem label="最近轮换">
              {{
                secret.updated_at
                  .replace('T', ' ')
                  .replace(/\.\d+Z$/, '')
                  .slice(0, 16)
              }}
            </DescriptionsItem>
          </Descriptions>
          <p class="text-muted-foreground mt-3 text-sm">
            不展示明文。轮换后仅一次性回显或自动生成。
          </p>
          <Space class="mt-4">
            <Button type="primary" @click="openRotate">
              {{
                secret.algorithm === 'rsa-pem'
                  ? '轮换密钥对'
                  : secret.algorithm === 'fcm-sa-json'
                    ? '上传凭据'
                    : '轮换'
              }}
            </Button>
          </Space>
        </TabPane>
        <TabPane key="versions" tab="版本">
          <Table
            :data-source="versions"
            :loading="loading"
            :pagination="false"
            row-key="version"
            size="small"
            :columns="[
              { dataIndex: 'version', title: '版本', width: 70 },
              { dataIndex: 'fingerprint', title: '指纹' },
              { dataIndex: 'status', title: '状态', width: 90 },
            ]"
          >
            <template #bodyCell="{ column, text }">
              <template v-if="column.dataIndex === 'fingerprint'">
                <code class="font-mono text-xs">{{
                  String(text).slice(0, 8)
                }}</code>
              </template>
            </template>
          </Table>
        </TabPane>
        <TabPane key="grants" tab="授权">
          <div class="mb-3 flex justify-end">
            <Button type="primary" @click="openGrant">新增授权</Button>
          </div>
          <div
            v-for="grant in grants"
            :key="grant.id"
            class="mb-2 rounded-md border px-3 py-2"
          >
            <div class="flex items-center justify-between">
              <code class="font-mono text-sm">{{
                grant.service_identity
              }}</code>
              <Button type="link" @click="openRevoke(grant)">吊销</Button>
            </div>
            <div class="text-muted-foreground text-xs">
              权限 {{ grant.permission }} · 创建
              {{ grant.created_at.slice(0, 10) }}
            </div>
          </div>
        </TabPane>
        <TabPane key="accesses" tab="访问">
          <Table
            :data-source="accesses"
            :loading="loading"
            :pagination="false"
            row-key="trace_id"
            size="small"
            :columns="[
              { dataIndex: 'occurred_at', title: '时间', width: 120 },
              { dataIndex: 'service_identity', title: '身份' },
              { dataIndex: 'secret_version', title: '版本', width: 70 },
              { dataIndex: 'trace_id', title: 'trace', width: 90 },
            ]"
          >
            <template #bodyCell="{ column, text, record }">
              <template v-if="column.dataIndex === 'occurred_at'">
                {{
                  String(text)
                    .replace('T', ' ')
                    .replace(/\.\d+Z$/, '')
                    .slice(5, 16)
                }}
              </template>
              <template v-else-if="column.dataIndex === 'service_identity'">
                {{ record.service_identity }} · v{{ record.secret_version }}
              </template>
              <template v-else-if="column.dataIndex === 'trace_id'">
                <code class="font-mono text-xs">{{
                  String(text).slice(0, 8)
                }}</code>
              </template>
            </template>
          </Table>
        </TabPane>
      </Tabs>
    </template>
    <template #footer>
      <div class="flex justify-end">
        <Button type="primary" @click="open = false">关闭</Button>
      </div>
    </template>
  </Drawer>

  <Modal
    v-model:open="rotateOpen"
    :confirm-loading="rotateSubmitting"
    :ok-button-props="{ disabled: rotateDisabled }"
    :ok-text="rotateCopy.ok"
    :title="rotateCopy.title"
    :width="420"
    @ok="confirmRotate"
  >
    <p class="text-muted-foreground mb-3 text-sm">
      {{ rotateCopy.hint }}
    </p>
    <div
      v-if="secret?.algorithm === 'random-bytes'"
      class="bg-muted mb-3 rounded-md px-3 py-2 font-mono text-sm"
    >
      ••••••••
    </div>
    <label
      v-if="isFileRotate"
      class="border-border hover:border-primary mb-3 flex h-16 cursor-pointer items-center justify-center rounded-md border border-dashed text-sm"
    >
      <input
        accept="application/json,.json"
        class="hidden"
        type="file"
        @change="onRotateFile"
      />
      <span :class="rotateFileName ? '' : 'text-muted-foreground'">
        {{ rotateFileName || '选择 JSON 文件' }}
      </span>
    </label>
    <Form layout="vertical">
      <FormItem label="原因" required>
        <Input.TextArea
          v-model:value="rotateReason"
          :rows="3"
          placeholder="请填写原因"
        />
      </FormItem>
    </Form>
  </Modal>

  <Modal
    v-model:open="grantOpen"
    :confirm-loading="grantSubmitting"
    :ok-button-props="{
      disabled: !grantIdentity.trim() || !grantReason.trim(),
    }"
    ok-text="确认授权"
    :title="`新增授权：${secret ? shortName(secret.name) : ''}`"
    :width="420"
    @ok="confirmGrant"
  >
    <Form layout="vertical">
      <FormItem label="服务身份" required>
        <Input
          v-model:value="grantIdentity"
          placeholder="服务身份，如 notification-worker"
        />
      </FormItem>
      <FormItem label="原因" required>
        <Input.TextArea
          v-model:value="grantReason"
          :rows="3"
          placeholder="请填写原因"
        />
      </FormItem>
    </Form>
  </Modal>

  <Modal
    v-model:open="revokeOpen"
    :confirm-loading="revokeSubmitting"
    :ok-button-props="{ disabled: !revokeReason.trim() }"
    ok-text="确认吊销"
    title="吊销授权"
    :width="420"
    @ok="confirmRevoke"
  >
    <p class="text-muted-foreground mb-3 text-sm">
      吊销后该服务身份将无法再解析此密钥；已发出的短租约到期后失效。
    </p>
    <div class="bg-muted mb-3 rounded-md px-3 py-2 font-mono text-xs">
      {{ revokeIdentity || '—' }}
    </div>
    <Form layout="vertical">
      <FormItem label="原因" required>
        <Input.TextArea
          v-model:value="revokeReason"
          :rows="3"
          placeholder="请填写原因"
        />
      </FormItem>
    </Form>
  </Modal>
</template>
