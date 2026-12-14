<script lang="ts" setup>
import type { ConfigOverviewStats } from '#/api';

import { onMounted, ref } from 'vue';
import { useRouter } from 'vue-router';

import { Page } from '@vben/common-ui';

import { Card, Col, Row, Spin, Statistic } from 'ant-design-vue';

import { getConfigOverviewApi } from '#/api';

defineOptions({ name: 'ConfigCenterOverview' });

const router = useRouter();
const loading = ref(false);
const stats = ref<ConfigOverviewStats | null>(null);

async function load() {
  loading.value = true;
  try {
    stats.value = await getConfigOverviewApi();
  } finally {
    loading.value = false;
  }
}

onMounted(() => {
  void load();
});
</script>

<template>
  <Page description="配置项、密钥、发布单与审计的只读汇总。" title="配置中心">
    <Spin :spinning="loading">
      <Row :gutter="16">
        <Col :md="6" :sm="12" :xs="24">
          <Card
            class="cursor-pointer"
            @click="router.push('/configcenter/items')"
          >
            <Statistic
              :value="stats?.item_total ?? 0"
              title="配置总数"
              :value-style="{ color: 'hsl(var(--primary))' }"
            />
            <div class="text-muted-foreground mt-2 text-xs">
              含各命名空间生效项
            </div>
          </Card>
        </Col>
        <Col :md="6" :sm="12" :xs="24">
          <Card>
            <Statistic :value="stats?.namespaces ?? 0" title="命名空间" />
            <div class="text-muted-foreground mt-2 text-xs">
              platform / identity / notification / filestore
            </div>
          </Card>
        </Col>
        <Col :md="6" :sm="12" :xs="24">
          <Card
            class="cursor-pointer"
            @click="router.push('/configcenter/items')"
          >
            <Statistic :value="stats?.active_secrets ?? 0" title="生效密钥" />
            <div class="text-muted-foreground mt-2 text-xs">不展示明文</div>
          </Card>
        </Col>
        <Col :md="6" :sm="12" :xs="24">
          <Card
            class="cursor-pointer"
            @click="router.push('/configcenter/releases')"
          >
            <Statistic
              :value="stats?.pending_releases ?? 0"
              title="待发布"
              :value-style="{ color: 'hsl(var(--warning))' }"
            />
            <div class="text-muted-foreground mt-2 text-xs">草稿发布单</div>
          </Card>
        </Col>
      </Row>
    </Spin>
  </Page>
</template>
