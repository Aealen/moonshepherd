<script setup lang="ts">
import { computed, h, nextTick, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import {
  NDataTable, NTag, NInput, NSelect, NSpace, NEmpty, NButton, NSpin, useMessage, type DataTableColumns,
} from 'naive-ui'
import { api, fmtTime, type AppRow, type Node, type Page } from '../api'
import AppDetailDrawer from '../components/AppDetailDrawer.vue'
import DockerOps from '../components/DockerOps.vue'

const router = useRouter()
const message = useMessage()

// ---------- 详情抽屉 ----------
const detailRow = ref<AppRow | null>(null)
const showDetail = ref(false)

function openDetail(r: AppRow) {
  detailRow.value = r
  showDetail.value = true
}

// ---------- 数据：一次拉全量,左侧节点菜单 + 右侧完整列表,前端过滤 ----------
const allApps = ref<AppRow[]>([])
const loading = ref(false)
const nodeFilter = ref<string | null>(null)
const probeFilter = ref<string | null>(null)
const typeFilter = ref<string | null>(null)
const statusFilter = ref<string | null>(null)
const query = ref('')
const debouncedQuery = ref('')

const probeOptions = ref<{ label: string; value: string }[]>([])
const nodeById = ref<Record<string, Node>>({})
const nodeCaps = ref<Record<string, string[]>>({})

async function loadNodes() {
  try {
    const data = await api.get<Page<Node>>(`/nodes?page_size=100`)
    nodeById.value = Object.fromEntries((data.data ?? []).map((n) => [n.id, n]))
    nodeCaps.value = Object.fromEntries((data.data ?? []).map((n) => [n.id, n.capabilities ?? []]))
  } catch { /* 忽略 */ }
}

// 后端 page_size 上限 100,循环翻页拼全量(自托管规模,上限 20 页兜底)
async function fetchAllApps() {
  loading.value = true
  try {
    const acc: AppRow[] = []
    for (let p = 1; p <= 20; p++) {
      const data = await api.get<Page<AppRow>>(`/apps?page=${p}&page_size=100`)
      acc.push(...(data.data ?? []))
      if ((data.data?.length ?? 0) < 100 || acc.length >= (data.total ?? 0)) break
    }
    allApps.value = acc
    // 探测器下拉选项随数据动态生成
    const probes = new Map<string, string>()
    allApps.value.forEach((a) => probes.set(a.probe_name, a.probe_name))
    probeOptions.value = [...probes.entries()].map(([value, label]) => ({ label, value }))
  } catch (e: any) {
    message.error(e.message)
  } finally {
    loading.value = false
  }
}

// 搜索防抖:输入即过滤,无需回车
let qTimer: number | undefined
watch(query, (v) => {
  window.clearTimeout(qTimer)
  qTimer = window.setTimeout(() => { debouncedQuery.value = v }, 300)
})

// 端口摘要：兼容数组（sock 探测）与字符串（旧数据/CLI 降级）
function portSummary(r: AppRow): string {
  const parts: string[] = []
  const p = r.detail?.ports
  if (Array.isArray(p)) {
    for (const e of p) {
      if (e.public) parts.push(`${e.public}:${e.private}`)
    }
  } else if (typeof p === 'string' && p) {
    parts.push(p)
  }
  if (r.detail?.compose_project) parts.push(`compose:${r.detail.compose_project}`)
  return parts.join(' · ') || '—'
}

// ---------- 左侧节点菜单(在线优先,再按名称) ----------
interface NodeMenuEntry {
  nodeId: string; nodeName: string; hostName: string; online: boolean; count: number
}

const nodeMenu = computed<NodeMenuEntry[]>(() => {
  const byNode = new Map<string, number>()
  for (const r of allApps.value) {
    byNode.set(r.node_id, (byNode.get(r.node_id) ?? 0) + 1)
  }
  const out: NodeMenuEntry[] = []
  for (const [nodeId, count] of byNode) {
    const n = nodeById.value[nodeId]
    out.push({
      nodeId,
      nodeName: n?.name ?? allApps.value.find((r) => r.node_id === nodeId)?.node_name ?? nodeId,
      hostName: n?.hostname ?? '',
      online: n?.status === 'online',
      count,
    })
  }
  out.sort((a, b) => Number(b.online) - Number(a.online) || a.nodeName.localeCompare(b.nodeName))
  return out
})

// ---------- 右侧列表(原表格列全保留;单节点视图省去节点列) ----------
const statusMeta: Record<string, [string, string]> = {
  running: ['success', '运行中'], stopped: ['warning', '已停止'],
  installed: ['info', '已安装'], unknown: ['default', '未知'],
}

const columns = computed<DataTableColumns<AppRow>>(() => {
  const cols: DataTableColumns<AppRow> = []
  if (!nodeFilter.value) {
    cols.push({
      title: '节点', key: 'node_name', width: 150,
      render: (r) => h('span', { style: 'cursor:pointer; color:#7ab2ff', onClick: () => router.push(`/nodes/${r.node_id}`) }, r.node_name),
    })
  }
  cols.push(
    {
      title: '应用', key: 'app_name', minWidth: 160,
      render: (r) => h('div', [
        h('div', { style: 'font-weight:600' }, r.app_name),
        r.version ? h('div', { class: 'muted mono', style: 'font-size:11.5px' }, r.version) : null,
      ]),
    },
    { title: '类型', key: 'app_type', width: 100, render: (r) => h(NTag, { size: 'tiny', bordered: false }, { default: () => r.app_type }) },
    { title: '探测器', key: 'probe_name', width: 90, render: (r) => h('span', { class: 'muted mono', style: 'font-size:12px' }, r.probe_name) },
    {
      title: '状态', key: 'status', width: 90,
      render: (r) => {
        const [type, label] = statusMeta[r.status] ?? ['default', r.status]
        return h(NTag, { size: 'tiny', round: true, bordered: false, type: type as any }, { default: () => label })
      },
    },
    {
      title: '端口/备注', key: 'detail', minWidth: 180,
      render: (r) => h('span', { class: 'muted mono', style: 'font-size:12px' }, portSummary(r)),
    },
    { title: '探测时间', key: 'detected_at', width: 150, render: (r) => h('span', { class: 'muted' }, fmtTime(r.detected_at)) },
    {
      title: '', key: 'op', width: 150,
      render: (r) => h('div', { style: 'display:flex; gap:2px; align-items:center' }, [
        r.probe_name === 'docker' && r.app_name
          ? h(DockerOps, {
              nodeID: r.node_id, appName: r.app_name, status: r.status,
              hasDockerCap: (nodeCaps.value[r.node_id] ?? []).includes('docker'),
            })
          : null,
        h(NButton, { size: 'tiny', quaternary: true, type: 'primary', onClick: () => openDetail(r) }, { default: () => '详情' }),
      ]),
    },
  )
  return cols
})

// 过滤后的右侧列表数据;「全部节点」视图按菜单顺序(节点分组连贯)排
const filteredApps = computed<AppRow[]>(() => {
  const q = debouncedQuery.value.trim().toLowerCase()
  let rows = allApps.value
  if (nodeFilter.value) rows = rows.filter((r) => r.node_id === nodeFilter.value)
  if (probeFilter.value) rows = rows.filter((r) => r.probe_name === probeFilter.value)
  if (typeFilter.value) rows = rows.filter((r) => r.app_type === typeFilter.value)
  if (statusFilter.value) rows = rows.filter((r) => r.status === statusFilter.value)
  if (q) {
    rows = rows.filter((r) =>
      r.app_name.toLowerCase().includes(q)
      || (r.version ?? '').toLowerCase().includes(q)
      || r.node_name.toLowerCase().includes(q)
      || portSummary(r).toLowerCase().includes(q))
  }
  if (!nodeFilter.value) {
    // 与左侧菜单同序:在线节点优先 → 名称 → 运行中优先 → 应用名
    const rank = (s: string) => (s === 'running' ? 0 : s === 'stopped' ? 1 : 2)
    const order = new Map(nodeMenu.value.map((m, i) => [m.nodeId, i]))
    rows = [...rows].sort((a, b) =>
      (order.get(a.node_id) ?? 99) - (order.get(b.node_id) ?? 99)
      || rank(a.status) - rank(b.status)
      || a.app_name.localeCompare(b.app_name))
  }
  return rows
})

const stats = computed(() => ({
  appCount: filteredApps.value.length,
  running: filteredApps.value.filter((a) => a.status === 'running').length,
}))

function pickNode(id: string | null) {
  nodeFilter.value = id
}

// 选中的卡片若被滚出可视区(节点多时),切选自动滚回
const menuScrollEl = ref<HTMLElement | null>(null)
watch(nodeFilter, () => {
  nextTick(() => {
    menuScrollEl.value?.querySelector('.menu-item.active')?.scrollIntoView({ block: 'nearest' })
  })
})

onMounted(() => {
  loadNodes()
  fetchAllApps()
})
</script>

<template>
  <div class="page">
    <div class="page-title">应用中心</div>
    <div class="page-sub">跨节点 · 谁装了什么</div>

    <div class="apps-layout">
      <!-- 左:节点卡片菜单(全部节点固定,卡片区超高内部滚动) -->
      <aside class="node-menu">
        <div class="menu-item" :class="{ active: !nodeFilter }" @click="pickNode(null)">
          <span class="mi-name">全部节点</span>
          <span class="mi-count mono">{{ allApps.length }}</span>
        </div>
        <div class="menu-scroll" ref="menuScrollEl">
          <div v-for="m in nodeMenu" :key="m.nodeId" class="menu-item" :class="{ active: nodeFilter === m.nodeId }"
            :title="`${m.nodeName}${m.hostName && m.hostName !== m.nodeName ? ` (${m.hostName})` : ''}`"
            @click="pickNode(m.nodeId)">
            <span class="ndot" :class="m.online ? 'ok' : 'off'" />
            <div class="mi-main">
              <div class="mi-name">{{ m.nodeName }}</div>
              <div class="mi-host mono" v-if="m.hostName && m.hostName !== m.nodeName">{{ m.hostName }}</div>
            </div>
            <span class="mi-count mono">{{ m.count }}</span>
          </div>
        </div>
        <div class="menu-hint">点击节点筛选右侧应用</div>
      </aside>

      <!-- 右:完整应用列表(原表格列) -->
      <div class="apps-main">
        <div class="apps-toolbar">
          <n-space align="center" :size="8">
            <n-select v-model:value="probeFilter" size="small" style="width:110px" clearable placeholder="探测器"
              :options="probeOptions" />
            <n-select v-model:value="typeFilter" size="small" style="width:110px" clearable placeholder="类型"
              :options="[
                { label: 'docker', value: 'docker' }, { label: 'nginx', value: 'nginx' },
                { label: 'caddy', value: 'caddy' }, { label: 'systemd', value: 'systemd' },
              ]" />
            <n-select v-model:value="statusFilter" size="small" style="width:100px" clearable placeholder="状态"
              :options="[
                { label: '运行中', value: 'running' }, { label: '已停止', value: 'stopped' },
                { label: '已安装', value: 'installed' },
              ]" />
            <n-input v-model:value="query" size="small" style="width:200px" placeholder="搜索应用 / 版本 / 端口" clearable />
          </n-space>
          <div class="apps-stats mono" v-if="stats.appCount > 0">
            {{ stats.appCount }} 应用 · <span class="stats-ok">{{ stats.running }} 运行中</span>
          </div>
        </div>

        <n-spin :show="loading">
          <n-data-table v-if="!loading" :columns="columns" :data="filteredApps" :bordered="false" size="small"
            :row-key="(r: AppRow) => r.id" />
          <n-empty v-if="!loading && filteredApps.length === 0"
            description="暂无应用数据——等待节点探测上报，或到节点页触发「立即探测」" style="margin-top:40px" />
        </n-spin>
      </div>
    </div>

    <!-- 应用详情抽屉（共享组件） -->
    <AppDetailDrawer v-model:show="showDetail" :app="detailRow" />
  </div>
</template>

<style scoped>
.apps-layout {
  display: flex;
  gap: 14px;
  align-items: flex-start;
}

/* ---- 左:节点卡片菜单 ---- */
.node-menu {
  width: 216px;
  flex: none;
  display: flex;
  flex-direction: column;
  gap: 6px;
  position: sticky;
  top: 0;
  /* 视口高减页头/工具栏占位,节点增多不无限撑高页面 */
  max-height: calc(100vh - 200px);
}

/* 卡片区内部滚动:全部节点卡片与提示固定在外 */
.menu-scroll {
  overflow-y: auto;
  min-height: 0;
  display: flex;
  flex-direction: column;
  gap: 6px;
  padding: 1px; /* 防卡片 hover 边框/阴影被裁 */
  scrollbar-width: thin;
  scrollbar-color: var(--bg-4) transparent;
}

.menu-scroll::-webkit-scrollbar { width: 5px; }
.menu-scroll::-webkit-scrollbar-thumb { background: var(--bg-4); border-radius: 3px; }
.menu-scroll::-webkit-scrollbar-track { background: transparent; }

.menu-item {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 9px 12px;
  background: var(--bg-2);
  border: 1px solid var(--line);
  border-radius: 10px;
  cursor: pointer;
  transition: background 0.15s, border-color 0.15s;
}

.menu-item:hover { background: var(--bg-3); }

.menu-item.active {
  background: var(--bg-4);
  border-color: var(--line-strong);
}

.ndot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  flex: none;
}

.ndot.ok { background: var(--status-ok); animation: breathe 2.4s ease-in-out infinite; }
.ndot.off { background: var(--text-3); }

.mi-main {
  flex: 1;
  min-width: 0;
}

.mi-name {
  font-size: 13px;
  font-weight: 600;
  color: var(--text-1);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.mi-host {
  font-size: 11px;
  color: var(--text-3);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  margin-top: 1px;
}

.mi-count {
  font-size: 11.5px;
  color: var(--text-3);
  flex: none;
}

.menu-item.active .mi-count { color: var(--text-2); }

.menu-hint {
  font-size: 11px;
  color: var(--text-3);
  padding: 4px 12px;
}

/* ---- 右:列表区 ---- */
.apps-main {
  flex: 1;
  min-width: 0;
}

.apps-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 14px;
}

.apps-stats {
  font-size: 12px;
  color: var(--text-2);
  white-space: nowrap;
}

.stats-ok { color: var(--status-ok); }

@keyframes breathe {
  0%, 100% { opacity: 1; }
  50% { opacity: 0.45; }
}
</style>
