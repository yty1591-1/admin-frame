<script lang="ts" setup>
import type {
  RobotControlActionCatalogItem,
  RobotControlAvailability,
  RobotControlSession,
  RobotTelemetrySample,
} from '#/api';

import {
  computed,
  onActivated,
  onBeforeUnmount,
  onDeactivated,
  ref,
  watch,
} from 'vue';
import { useRoute, useRouter } from 'vue-router';

import { Page } from '@vben/common-ui';
import { $t } from '@vben/locales';

import {
  Alert,
  Button,
  Descriptions,
  Input,
  message,
  Modal,
  Select,
  Tag,
  Tooltip,
} from 'ant-design-vue';

import {
  executeRobotControlActionApi,
  getRobotControlSessionApi,
  getRobotControlTelemetryApi,
  listRobotControlActionsApi,
  releaseRobotControlTelemetryApi,
} from '#/api';
import { listQueryCardClass } from '#/utils/list-query-form';

defineOptions({ name: 'RobotControl' });

const route = useRoute();
const router = useRouter();
const loading = ref(false);
const error = ref(false);
const telemetryError = ref(false);
const telemetryLoading = ref(false);
const actionSubmitting = ref(false);
const session = ref<RobotControlSession>();
const catalog = ref<RobotControlActionCatalogItem[]>([]);
const catalogLoading = ref(false);
const selectedTopics = ref<string[]>([]);
const samples = ref<RobotTelemetrySample[]>([]);
const topicsChosen = ref(false);
const pageActive = ref(true);
const selectedAction = ref<RobotControlActionCatalogItem>();
const unknownAction = ref<string>();
const actionReason = ref('');
const actionError = ref(false);
const outcomeUnknown = ref(false);
const canReadTelemetry = computed(
  () =>
    session.value?.availability === 'ready' &&
    session.value.granted_scopes.includes('state.subscribe'),
);
const sessionReady = computed(() => session.value?.availability === 'ready');
const topicOptions = computed(() =>
  canReadTelemetry.value
    ? (session.value?.read_topics ?? []).map((topic) => ({
        label: topic,
        value: topic,
      }))
    : [],
);
let pollTimer: ReturnType<typeof setInterval> | undefined;
let telemetryRequest = 0;

function createLeaseId() {
  const bytes = new Uint8Array(16);
  globalThis.crypto.getRandomValues(bytes);
  return Array.from(bytes, (byte) => byte.toString(16).padStart(2, '0')).join(
    '',
  );
}

const leaseId = createLeaseId();

const robotId = computed(() => {
  const raw = route.params.robot_id;
  return Array.isArray(raw) ? (raw[0] ?? '') : (raw ?? '');
});

const availabilityMeta: Record<
  RobotControlAvailability,
  { color: string; label: string }
> = {
  disabled: {
    color: 'default',
    label: $t('page.robot.control.availabilityState.disabled'),
  },
  keys_not_ready: {
    color: 'warning',
    label: $t('page.robot.control.availabilityState.keysNotReady'),
  },
  offline: {
    color: 'error',
    label: $t('page.robot.control.availabilityState.offline'),
  },
  ready: {
    color: 'success',
    label: $t('page.robot.control.availabilityState.ready'),
  },
  route_unavailable: {
    color: 'warning',
    label: $t('page.robot.control.availabilityState.routeUnavailable'),
  },
};

const status = computed(() =>
  session.value
    ? availabilityMeta[session.value.availability]
    : availabilityMeta.offline,
);

type ActionGroupKey =
  | 'body'
  | 'charge'
  | 'motion'
  | 'navigation'
  | 'other'
  | 'safety';

const groupOrder: ActionGroupKey[] = [
  'motion',
  'navigation',
  'charge',
  'body',
  'safety',
  'other',
];

function groupOf(action: string): ActionGroupKey {
  if (action.startsWith('motion.')) {
    return 'motion';
  }
  if (action.startsWith('nav.charge') || action.startsWith('nav.charge_')) {
    return 'charge';
  }
  if (
    action.startsWith('navigation.') ||
    action.startsWith('nav.') ||
    action.startsWith('localization.')
  ) {
    return 'navigation';
  }
  if (action.startsWith('body.')) {
    return 'body';
  }
  if (
    action.startsWith('safety.') ||
    action.startsWith('voice.') ||
    action.startsWith('hmi.')
  ) {
    return 'safety';
  }
  return 'other';
}

const leaseActions = computed(() =>
  catalog.value.filter((item) => item.action.startsWith('motion.lease_')),
);

const panelActions = computed(() =>
  catalog.value.filter((item) => !item.action.startsWith('motion.lease_')),
);

const panelGrouped = computed(() => {
  const map = new Map<ActionGroupKey, RobotControlActionCatalogItem[]>();
  for (const key of groupOrder) {
    map.set(key, []);
  }
  for (const item of panelActions.value) {
    const key = groupOf(item.action);
    map.get(key)?.push(item);
  }
  return groupOrder
    .map((key) => ({
      items: map.get(key) ?? [],
      key,
      title: $t(`page.robot.control.group.${key}`),
    }))
    .filter((g) => g.items.length > 0);
});

function actionLabel(action: string) {
  return action;
}

function unavailableLabel(reason: string | undefined) {
  if (!reason) {
    return '';
  }
  const key = `page.robot.control.unavailable.${reason}`;
  const translated = $t(key);
  return translated === key ? reason : translated;
}

async function fetchCatalog() {
  if (!robotId.value) {
    catalog.value = [];
    return;
  }
  catalogLoading.value = true;
  try {
    const result = await listRobotControlActionsApi(robotId.value);
    catalog.value = result.items ?? [];
  } catch {
    catalog.value = [];
  } finally {
    catalogLoading.value = false;
  }
}

async function refresh(silent = false) {
  if (!robotId.value) {
    session.value = undefined;
    error.value = true;
    return;
  }
  if (!silent) {
    loading.value = true;
  }
  error.value = false;
  try {
    session.value = await getRobotControlSessionApi(robotId.value);
    await fetchCatalog();
    if (session.value.availability !== 'ready') {
      if (selectedTopics.value.length > 0) {
        void releaseTopics(robotId.value, selectedTopics.value);
        selectedTopics.value = [];
      }
      topicsChosen.value = false;
      samples.value = [];
      startPolling();
      return;
    }
    if (!session.value.granted_scopes.includes('state.subscribe')) {
      if (selectedTopics.value.length > 0) {
        void releaseTopics(robotId.value, selectedTopics.value);
      }
      selectedTopics.value = [];
      topicsChosen.value = false;
      samples.value = [];
      startPolling();
      return;
    }
    const allowed = new Set(session.value.read_topics);
    const previous = selectedTopics.value;
    let next = previous.filter((topic) => allowed.has(topic));
    if (next.length === 0 && !topicsChosen.value) {
      const preferred = [
        '/battery_state',
        '/navigation/mission/status',
        '/alarm_docking/state',
        '/joint_states',
      ];
      next = preferred.filter((topic) => allowed.has(topic)).slice(0, 4);
      if (next.length === 0) {
        next = session.value.read_topics.slice(0, 4);
      }
    }
    const removed = previous.filter((topic) => !next.includes(topic));
    selectedTopics.value = next;
    topicsChosen.value = true;
    if (removed.length > 0) {
      void releaseTopics(robotId.value, removed);
    }
    if (next.length > 0) {
      await refreshTelemetry(silent);
    } else {
      samples.value = [];
    }
    startPolling();
  } catch {
    session.value = undefined;
    error.value = true;
    samples.value = [];
    stopPolling();
  } finally {
    if (!silent) {
      loading.value = false;
    }
  }
}

async function refreshTelemetry(silent = false) {
  const id = robotId.value;
  const topics = [...selectedTopics.value];
  if (!id || topics.length === 0 || session.value?.availability !== 'ready') {
    samples.value = [];
    return;
  }
  const requestID = ++telemetryRequest;
  if (!silent) {
    telemetryLoading.value = true;
  }
  telemetryError.value = false;
  try {
    const result = await getRobotControlTelemetryApi(id, topics, leaseId);
    if (requestID === telemetryRequest) {
      samples.value = result.samples;
    }
  } catch {
    if (requestID === telemetryRequest) {
      samples.value = [];
      telemetryError.value = true;
    }
  } finally {
    if (requestID === telemetryRequest && !silent) {
      telemetryLoading.value = false;
    }
  }
}

async function releaseTopics(id: string, topics: string[]) {
  try {
    await releaseRobotControlTelemetryApi(id, topics, leaseId);
  } catch {
    // The tunnel lease expires automatically if page teardown prevents release.
  }
}

function startPolling() {
  if (!pageActive.value) {
    return;
  }
  stopPolling();
  pollTimer = setInterval(() => void refresh(true), 5000);
}

function stopPolling() {
  if (pollTimer) {
    clearInterval(pollTimer);
    pollTimer = undefined;
  }
}

async function updateTopics(value: unknown) {
  let selected: string[] = [];
  if (Array.isArray(value)) {
    selected = value.filter((item): item is string => typeof item === 'string');
  } else if (typeof value === 'string') {
    selected = [value];
  }
  const next = selected.slice(0, 8);
  const old = selectedTopics.value;
  selectedTopics.value = next;
  const removed = old.filter((topic) => !next.includes(topic));
  if (removed.length > 0) {
    await releaseTopics(robotId.value, removed);
  }
  await refreshTelemetry();
  startPolling();
}

function openAction(item: RobotControlActionCatalogItem) {
  if (!item.available || outcomeUnknown.value) {
    return;
  }
  selectedAction.value = item;
  actionReason.value = '';
  actionError.value = false;
}

function closeAction() {
  if (actionSubmitting.value) {
    return;
  }
  selectedAction.value = undefined;
  actionReason.value = '';
  actionError.value = false;
}

function isOutcomeUnknown(err: unknown): boolean {
  return (
    (err as { response?: { data?: { code?: number } } })?.response?.data
      ?.code === 50_300
  );
}

async function submitAction() {
  if (!selectedAction.value || actionReason.value.trim().length < 3) {
    actionError.value = true;
    return;
  }
  const action = selectedAction.value;
  actionSubmitting.value = true;
  actionError.value = false;
  try {
    await executeRobotControlActionApi(robotId.value, {
      action: action.action,
      reason: actionReason.value.trim(),
    });
    message.success($t('page.robot.control.actions.success'));
    selectedAction.value = undefined;
    actionReason.value = '';
    actionError.value = false;
    if (pageActive.value) {
      await refresh();
    }
  } catch (error) {
    if (isOutcomeUnknown(error)) {
      outcomeUnknown.value = true;
      unknownAction.value = action.action;
      selectedAction.value = undefined;
      actionReason.value = '';
    }
  } finally {
    actionSubmitting.value = false;
  }
}

function acknowledgeUnknownOutcome() {
  outcomeUnknown.value = false;
  unknownAction.value = undefined;
}

watch(
  robotId,
  async (id, previous) => {
    if (previous && selectedTopics.value.length > 0) {
      await releaseTopics(previous, selectedTopics.value);
    }
    selectedTopics.value = [];
    topicsChosen.value = false;
    samples.value = [];
    catalog.value = [];
    stopPolling();
    if (pageActive.value) {
      await refresh();
    }
    if (!id && pollTimer) {
      clearInterval(pollTimer);
      pollTimer = undefined;
    }
  },
  { immediate: true },
);

onActivated(() => {
  if (pageActive.value) {
    return;
  }
  pageActive.value = true;
  void refresh(true);
});

onDeactivated(() => {
  pageActive.value = false;
  stopPolling();
  telemetryRequest += 1;
  if (robotId.value && selectedTopics.value.length > 0) {
    void releaseTopics(robotId.value, selectedTopics.value);
  }
});

onBeforeUnmount(() => {
  stopPolling();
  if (robotId.value && selectedTopics.value.length > 0) {
    void releaseTopics(robotId.value, selectedTopics.value);
  }
});
</script>

<template>
  <Page>
    <div :class="listQueryCardClass">
      <div class="mb-4 flex flex-wrap items-center justify-between gap-3">
        <div class="flex flex-wrap items-center gap-3">
          <Button size="small" @click="router.push('/robot/device')">
            {{ $t('page.robot.common.back') }}
          </Button>
          <span class="text-base font-medium">
            {{ $t('page.robot.control.title') }} · {{ robotId }}
          </span>
          <Tag v-if="session" :color="status.color">
            {{
              session.availability === 'ready'
                ? $t('page.robot.control.online')
                : status.label
            }}
          </Tag>
          <Tag v-if="session?.keys_ready">keys_ready</Tag>
          <Tag v-if="session?.routable">routable</Tag>
        </div>
        <Button :loading="loading || catalogLoading" @click="refresh()">
          {{ $t('page.robot.control.refresh') }}
        </Button>
      </div>

      <p class="text-muted-foreground mb-4 text-xs">
        {{ $t('page.robot.control.scopeHint') }}
      </p>

      <Alert
        v-if="error"
        class="mb-4"
        :message="$t('page.robot.control.loadFailed')"
        show-icon
        type="error"
      />

      <div
        v-if="session"
        class="grid gap-4 lg:grid-cols-[minmax(280px,360px)_1fr]"
      >
        <section class="rounded border p-3">
          <h2 class="mb-3 text-sm font-medium">
            {{ $t('page.robot.control.catalogTitle') }}
          </h2>
          <div
            v-for="group in panelGrouped"
            :key="group.key"
            class="mb-4 last:mb-0"
          >
            <div class="text-muted-foreground mb-2 text-xs">
              {{ group.title }}
            </div>
            <div class="flex flex-wrap gap-2">
              <Tooltip
                v-for="item in group.items"
                :key="item.action"
                :title="
                  item.available
                    ? item.action
                    : unavailableLabel(item.unavailable_reason)
                "
              >
                <Button
                  v-access:code="'robot:control:operate'"
                  :danger="item.danger_level === 'high'"
                  :disabled="!item.available || outcomeUnknown || !sessionReady"
                  size="small"
                  @click="openAction(item)"
                >
                  {{ actionLabel(item.action) }}
                </Button>
              </Tooltip>
            </div>
          </div>
          <Alert
            v-if="outcomeUnknown"
            class="mt-2"
            :message="
              $t('page.robot.control.actions.outcomeUnknown', {
                action: unknownAction ?? '',
              })
            "
            show-icon
            type="warning"
          >
            <template #description>
              <div class="flex flex-wrap items-center justify-between gap-3">
                <span>{{ $t('page.robot.control.actions.verifyFirst') }}</span>
                <Button size="small" @click="acknowledgeUnknownOutcome">
                  {{ $t('page.robot.control.actions.verified') }}
                </Button>
              </div>
            </template>
          </Alert>
        </section>

        <div class="space-y-4">
          <section class="rounded border p-3">
            <div class="mb-2 flex flex-wrap items-center justify-between gap-2">
              <h2 class="text-sm font-medium">
                {{ $t('page.robot.control.streamTitle') }}
              </h2>
              <div class="flex flex-wrap gap-2">
                <Tooltip
                  v-for="item in leaseActions"
                  :key="item.action"
                  :title="
                    item.available
                      ? item.action
                      : unavailableLabel(item.unavailable_reason)
                  "
                >
                  <Button
                    v-access:code="'robot:control:operate'"
                    :disabled="
                      !item.available || outcomeUnknown || !sessionReady
                    "
                    size="small"
                    @click="openAction(item)"
                  >
                    {{ actionLabel(item.action) }}
                  </Button>
                </Tooltip>
              </div>
            </div>
            <p class="text-muted-foreground text-xs">
              {{ $t('page.robot.control.streamPlaceholder') }}
            </p>
            <p class="text-muted-foreground mt-2 text-xs">
              {{ $t('page.robot.control.leaseHint') }}
            </p>
          </section>

          <section class="rounded border p-3">
            <div class="mb-3 flex flex-wrap items-center justify-between gap-3">
              <h2 class="text-sm font-medium">
                {{ $t('page.robot.control.telemetry') }}
              </h2>
              <Button :loading="telemetryLoading" @click="refreshTelemetry()">
                {{ $t('page.robot.control.refresh') }}
              </Button>
            </div>
            <Select
              class="w-full"
              :disabled="!canReadTelemetry || session.read_topics.length === 0"
              :allow-clear="false"
              :max-tag-count="4"
              mode="multiple"
              :options="topicOptions"
              :placeholder="$t('page.robot.control.topicsPlaceholder')"
              :value="selectedTopics"
              @change="updateTopics"
            />
            <Alert
              v-if="telemetryError"
              class="mt-4"
              :message="$t('page.robot.control.telemetryFailed')"
              show-icon
              type="error"
            />
            <div v-else-if="samples.length" class="mt-4 divide-y">
              <div
                v-for="sample in samples"
                :key="sample.topic"
                class="flex flex-wrap items-start justify-between gap-3 py-3"
              >
                <div class="min-w-0">
                  <div class="font-mono text-sm">{{ sample.topic }}</div>
                  <pre class="mt-2 whitespace-pre-wrap break-all text-xs">{{
                    JSON.stringify(sample.msg, null, 2)
                  }}</pre>
                </div>
                <Tag
                  :color="
                    sample.received_age_ms > 15_000 ? 'warning' : 'default'
                  "
                >
                  {{ sample.received_age_ms }} ms
                </Tag>
              </div>
            </div>
            <span v-else class="text-muted-foreground mt-4 block text-sm">
              {{ $t('page.robot.control.telemetryEmpty') }}
            </span>
          </section>

          <Descriptions :column="2" bordered size="small">
            <Descriptions.Item :label="$t('page.robot.control.tenant')">
              {{ session.tenant_id }}
            </Descriptions.Item>
            <Descriptions.Item :label="$t('page.robot.control.deviceStatus')">
              {{ session.device_status }}
            </Descriptions.Item>
            <Descriptions.Item :label="$t('page.robot.control.firmware')">
              {{
                session.firmware_known
                  ? session.firmware_version
                  : $t('page.robot.control.firmwareUnknown')
              }}
            </Descriptions.Item>
            <Descriptions.Item :label="$t('page.robot.control.keysetVersion')">
              {{
                session.keyset_version || $t('page.robot.control.notReported')
              }}
            </Descriptions.Item>
            <Descriptions.Item
              :label="$t('page.robot.control.grantedScopes')"
              :span="2"
            >
              <div
                v-if="session.granted_scopes.length"
                class="flex flex-wrap gap-2"
              >
                <Tag v-for="scope in session.granted_scopes" :key="scope">
                  {{ scope }}
                </Tag>
              </div>
              <span v-else class="text-muted-foreground text-xs">
                {{ $t('page.robot.control.emptyScopes') }}
              </span>
            </Descriptions.Item>
          </Descriptions>
        </div>
      </div>

      <Modal
        :open="Boolean(selectedAction)"
        :title="selectedAction ? actionLabel(selectedAction.action) : ''"
        :confirm-loading="actionSubmitting"
        :ok-button-props="{
          danger: selectedAction?.danger_level === 'high',
          disabled: actionReason.trim().length < 3 || outcomeUnknown,
        }"
        :ok-text="$t('page.robot.control.actions.confirm')"
        :cancel-text="$t('page.robot.common.cancel')"
        @cancel="closeAction"
        @ok="submitAction"
      >
        <p class="mb-3 text-sm">
          {{ $t('page.robot.control.actions.confirmHint') }}
        </p>
        <label class="mb-2 block text-sm font-medium">
          {{ $t('page.robot.control.actions.reasonLabel') }}
        </label>
        <Input.TextArea
          v-model:value="actionReason"
          :maxlength="255"
          :placeholder="$t('page.robot.control.actions.reasonPlaceholder')"
          :rows="3"
        />
        <Alert
          v-if="actionError"
          class="mt-3"
          :message="$t('page.robot.control.actions.reasonRequired')"
          show-icon
          type="error"
        />
      </Modal>
    </div>
  </Page>
</template>
