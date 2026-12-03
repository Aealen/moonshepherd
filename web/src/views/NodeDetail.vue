<script setup lang="ts">
import { computed, h, onActivated, onMounted, onUnmounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  NCard, NTabs, NTabPane, NTag, NSpace, NButton, NDataTable, NDescriptions, NDescriptionsItem,
  NProgress, NEmpty, NModal, NInput, NInputNumber, NSelect, NSwitch, useMessage, type DataTableColumns,
} from 'naive-ui'
import { api, fmtAgo, fmtTime, type AlertThresholdKey, type NodeAlertOverrides, type AppRow, type Command, type ConfigTarget, type Metric, type Node } from '../api'
import { onEvent } from '../api/ws'
import { useTerminalStore } from '../stores/terminals'
import AppDetailDrawer from '../components/AppDetailDrawer.vue'
import CommandDetailDrawer from '../components/CommandDetailDrawer.vue'
import DockerOps from '../components/DockerOps.vue'
import NodeTerminal from '../components/NodeTerminal.vue'
import FileManager from '../components/FileManager.vue'

const route = useRoute()
const router = useRouter()
const message = useMessage()
const nodeId = route.params.id as string
const termStore = useTerminalStore()

// KeepAlive include 按组件名匹配(App.vue):名字必须显式声明,终端会话随实例保活
defineOptions({ name: 'NodeDetail' })

// 侧边栏「活跃会话」跳转意图:命中则直落终端 tab(挂载与保活激活两个入口都要消费)
function consumePendingTab() {
  if (termStore.takePendingTab(nodeId)) tab.value = 'terminal'
}

const node = ref<Node | null>(null)
const metric = ref<Metric | null>(null)
const apps = ref<AppRow[]>([])
const commands = ref<Command[]>([])
const configs = ref<ConfigTarget[]>([])
const tab = ref('overview')
const alertOverrides = ref<NodeAlertOverrides | null>(null)
const alertOverridesLoading = ref(false)
const alertOverridesSaving = ref(false)
const alertThresholds: { key: AlertThresholdKey; label: string }[] = [
  { key: 'cpu_threshold_pct', label: 'CPU' },
  { key: 'mem_threshold_pct', label: '内存' },
  { key: 'disk_threshold_pct', label: '磁盘' },
]

async function loadAlertOverrides() {
  alertOverridesLoading.value = true
  try {
    alertOverrides.value = await api.get<NodeAlertOverrides>(`/nodes/${nodeId}/alert-overrides`)
  } catch (e: any) { message.error(e.message) }
  finally { alertOverridesLoading.value = false }
}

function setAlertOverride(key: AlertThresholdKey, enabled: boolean) {
  if (!alertOverrides.value) return
  alertOverrides.value.overrides[key] = enabled
    ? alertOverrides.value.global[key]
    : null
}

function effectiveAlertThreshold(key: AlertThresholdKey): number {
  if (!alertOverrides.value) return 0
  return alertOverrides.value.overrides[key] ?? alertOverrides.value.global[key]
}

async function saveAlertOverrides() {
  if (!alertOverrides.value) return
  alertOverridesSaving.value = true
  const overrides = alertOverrides.value.overrides
  try {
    await api.put(`/nodes/${nodeId}/alert-overrides`, {
      enabled: overrides.enabled,
      cpu_threshold_pct: overrides.cpu_threshold_pct,
      mem_threshold_pct: overrides.mem_threshold_pct,
      disk_threshold_pct: overrides.disk_threshold_pct,
    })
    message.success('节点告警阈值已保存')
    await loadAlertOverrides()
  } catch (e: any) { message.error(e.message) }
  finally { alertOverridesSaving.value = false }
}

async function loadNode() {
  try {
    const data = await api.get<{ node: Node; latest_metric: Metric | null }>(`/nodes/${nodeId}`)
    node.value = data.node
    metric.value = data.latest_metric ? { ...data.latest_metric, disks: data.latest_metric.disks ?? [] } : null
  } catch (e: any) { message.error(e.message) }
}

async function loadApps() {
  const data = await api.get<{ data: AppRow[] }>(`/nodes/${nodeId}/apps`)
  apps.value = data.data ?? []
}

async function loadCommands() {
  const data = await api.get<{ data: Command[] }>(`/commands?node_id=${nodeId}&page_size=20`)
  commands.value = data.data ?? []
}

async function loadConfigs() {
  const data = await api.get<{ data: ConfigTarget[] }>(`/nodes/${nodeId}/configs`)
  configs.value = data.data ?? []
}

async function probeNow() {
  try {
    await api.post(`/nodes/${nodeId}/probe`, {})
    message.success('已触发即时探测，稍后刷新查看')
    setTimeout(loadApps, 2000)
  } catch (e: any) { message.error(e.message) }
}

// 实时：心跳快照直达概览卡片
let off: (() => void) | null = null
onMounted(() => {
  consumePendingTab()
  loadNode(); loadApps(); loadCommands(); loadConfigs(); loadAlertOverrides()
  off = onEvent((ev) => {
    if (ev.node_id !== nodeId) return
    if (ev.topic === 'node.snapshot' && tab.value === 'overview') {
        const p = ev.payload
        const disks = Array.isArray(p.disks) ? [...p.disks] : []
        const rootDisk = disks.find((disk: { path?: string }) => disk.path === '/') ?? p.disk
        if (p.disk && !disks.some((disk: { path?: string }) => disk.path === '/')) disks.push(p.disk)
        metric.value = {
          node_id: nodeId,
          cpu: p.cpu_percent ?? 0,
          mem_used: p.mem?.used_mb ?? 0, mem_total: p.mem?.total_mb ?? 0,
          disk_used: rootDisk?.used_gb ?? 0, disk_total: rootDisk?.total_gb ?? 0,
          disks,
          net_rx: p.net?.rx_kb_s ?? 0, net_tx: p.net?.tx_kb_s ?? 0,
          load1: p.load1 ?? 0,
        }
    } else if (ev.topic === 'report.updated') {
      loadApps()
    } else if (ev.topic === 'command.status') {
      loadCommands()
    }
  })
})
onUnmounted(() => off?.())

// KeepAlive 激活回来:拉一次节点状态(在线/离线可能已变化);心跳/应用/指令
// 靠事件订阅增量刷新——保活期间订阅一直在线,数据本就是新的。
// 侧边栏会话跳转意图也在此消费(实例已缓存,仅切 tab 不重建)
onActivated(() => {
  consumePendingTab()
  loadNode()
  loadAlertOverrides()
})

const memPct = computed(() =>
  metric.value && metric.value.mem_total ? Math.round((metric.value.mem_used / metric.value.mem_total) * 100) : null)
function diskPercentage(used: number, total: number): number | null {
  return total > 0 ? Math.round((used / total) * 100) : null
}

const diskMetrics = computed(() => {
  if (metric.value?.disks.length) return metric.value.disks
  if (metric.value && metric.value.disk_total > 0) {
    return [{ path: '/', used_gb: metric.value.disk_used, total_gb: metric.value.disk_total, used_bytes: 0, total_bytes: 0 }]
  }
  return []
})
// 首条心跳未到时(全 0)不渲染进度条,避免 NaN%
const hasLiveMetric = computed(() =>
  !!metric.value && (metric.value.mem_total > 0 || metric.value.disk_total > 0 || metric.value.cpu > 0))

const appColumns: DataTableColumns<AppRow> = [
  { title: '应用', key: 'app_name', minWidth: 150, render: (r) => h('span', { style: 'font-weight:600' }, r.app_name) },
  { title: '类型', key: 'app_type', width: 90, render: (r) => h(NTag, { size: 'tiny', bordered: false }, { default: () => r.app_type }) },
  { title: '版本', key: 'version', width: 150, render: (r) => h('span', { class: 'mono muted' }, r.version || '—') },
  {
    title: '状态', key: 'status', width: 90,
    render: (r) => {
      const map: Record<string, [string, string]> = {
        running: ['success', '运行中'], stopped: ['warning', '已停止'],
        installed: ['info', '已安装'], unknown: ['default', '未知'],
      }
      const [type, label] = map[r.status] ?? ['default', r.status]
      return h(NTag, { size: 'tiny', round: true, bordered: false, type: type as any }, { default: () => label })
    },
  },
  {
    title: '详情', key: 'detail', minWidth: 220,
    render: (r) => h('span', { class: 'muted mono', style: 'font-size:12px' }, detailSummary(r)),
  },
  { title: '探测时间', key: 'detected_at', width: 150, render: (r) => fmtTime(r.detected_at) },
  {
    title: '', key: 'op', width: 150,
    render: (r) => h('div', { style: 'display:flex; gap:2px; align-items:center' }, [
      r.probe_name === 'docker' && r.app_name
        ? h(DockerOps, {
            nodeID: nodeId, appName: r.app_name, status: r.status,
            hasDockerCap: node.value?.capabilities?.includes('docker') ?? false,
          })
        : null,
      h(NButton, { size: 'tiny', quaternary: true, type: 'primary', onClick: () => openAppDetail(r) }, { default: () => '详情' }),
    ]),
  },
]

function detailSummary(r: AppRow): string {
  const d = r.detail ?? {}
  const parts: string[] = []
  if (Array.isArray(d.ports)) {
    for (const p of d.ports) {
      if (p.public) parts.push(`${p.public}:${p.private}`)
    }
  } else if (d.ports) {
    parts.push(String(d.ports))
  }
  if (d.compose_project) parts.push(`compose:${d.compose_project}`)
  if (d.description) parts.push(String(d.description))
  if (d.reason) parts.push(String(d.reason))
  return parts.join(' · ') || '—'
}

const cmdColumns: DataTableColumns<Command> = [
  { title: '指令', key: 'type', width: 110, render: (r) => h('span', { class: 'mono' }, r.type) },
  {
    title: '状态', key: 'status', width: 90,
    render: (r) => {
      const map: Record<string, string> = {
        success: 'success', failed: 'error', lost: 'warning',
        running: 'info', pending: 'default', sent: 'info', expired: 'default',
      }
      return h(NTag, { size: 'tiny', round: true, bordered: false, type: (map[r.status] ?? 'default') as any }, { default: () => r.status })
    },
  },
  {
    title: '内容', key: 'payload', minWidth: 200,
    render: (r) => h('span', { class: 'mono muted', style: 'font-size:12px' },
      r.type === 'exec' ? (r.payload?.cmd ?? '') : r.type === 'config.apply' ? (r.payload?.target_path ?? '') : ''),
  },
  { title: '发起人', key: 'created_by', width: 80 },
  { title: '时间', key: 'created_at', width: 150, render: (r) => fmtTime(r.created_at) },
  {
    title: '', key: 'op', width: 70,
    render: (r) => h(NButton, { size: 'tiny', quaternary: true, type: 'primary', onClick: () => openCmdDetail(r) }, { default: () => '详情' }),
  },
]

// ---------- 共享抽屉 ----------
const appDetailRow = ref<AppRow | null>(null)
const showAppDetail = ref(false)
function openAppDetail(r: AppRow) {
  appDetailRow.value = r
  showAppDetail.value = true
}

const cmdDetailId = ref<string | null>(null)
const showCmdDetail = ref(false)
function openCmdDetail(c: Command) {
  cmdDetailId.value = c.command_id
  showCmdDetail.value = true
}

const cfgColumns: DataTableColumns<ConfigTarget> = [
  { title: '应用', key: 'app_type', width: 90, render: (r) => h(NTag, { size: 'tiny', bordered: false }, { default: () => r.app_type }) },
  { title: '目标路径', key: 'target_path', minWidth: 260, render: (r) => h('span', { class: 'mono' }, r.target_path) },
  { title: '最近下发', key: 'last_apply_status', width: 110, render: (r) => r.last_apply_status || '—' },
  { title: '', key: 'op', width: 110, render: (r) => h(NButton, { size: 'tiny', type: 'primary', quaternary: true, onClick: () => openConfig(r) }, { default: () => '版本管理 →' }) },
]

function openConfig(t: ConfigTarget) {
  router.push(`/nodes/${nodeId}/configs/${t.id}`)
}

// ---------- 备注(节点显示名;注册时默认取 hostname,改名即备注) ----------

const showRename = ref(false)
const renameValue = ref('')

function openRename() {
  renameValue.value = node.value?.name ?? ''
  showRename.value = true
}

async function saveRename() {
  const name = renameValue.value.trim()
  if (!name) {
    message.error('备注不能为空')
    return
  }
  try {
    await api.patch(`/nodes/${nodeId}`, { name })
    message.success('备注已更新')
    showRename.value = false
    loadNode()
  } catch (e: any) { message.error(e.message) }
}

// ---------- 新建配置目标 ----------

const showCreateCfg = ref(false)
const createAppType = ref<string | null>('nginx')
const createPath = ref('')
const createContent = ref('')

async function createConfig() {
  if (!createPath.value.startsWith('/')) {
    message.error('目标路径必须为绝对路径')
    return
  }
  try {
    const resp = await api.post<{ target_id: number; version_id: number }>(`/nodes/${nodeId}/configs`, {
      app_type: createAppType.value, target_path: createPath.value, content: createContent.value,
    })
    message.success(`配置目标已创建（首版草稿 v${resp.version_id}）`)
    showCreateCfg.value = false
    createPath.value = ''
    createContent.value = ''
    loadConfigs()
    router.push(`/nodes/${nodeId}/configs/${resp.target_id}`)
  } catch (e: any) { message.error(e.message) }
}

// ---------- 配置发现(nginx -T/caddy import/Docker 挂载;docs/01 §6) ----------

interface ConfCandidate { path: string; source: string; main?: boolean }

// 已纳管路径集合(候选列表过滤用)
const managedPaths = computed(() => new Set(configs.value.map((c) => c.target_path)))

// 从应用探测结果提取候选:nginx/caddy 应用 + docker 容器(app_name 区分来源)
const confCandidates = computed<ConfCandidate[]>(() => {
  const out: ConfCandidate[] = []
  for (const a of apps.value) {
    if (a.app_type !== 'nginx' && a.app_type !== 'caddy' && a.probe_name !== 'docker') continue
    const cands = a.detail?.config_candidates
    if (!Array.isArray(cands)) continue
    for (const c of cands) {
      if (c?.path && !out.some((x) => x.path === c.path)) {
        out.push({ path: String(c.path), source: String(c.source ?? ''), main: !!c.main })
      }
    }
  }
  return out
})

// 一键纳管:prefill 应用类型与路径,打开既有创建弹窗(内容留空,首版从线上抓取由 Agent 侧 read-sync 完成,此处手填)
function adoptCandidate(c: ConfCandidate) {
  const src = c.source.toLowerCase()
  createAppType.value = src.includes('caddy') ? 'caddy' : 'nginx'
  createPath.value = c.path
  createContent.value = ''
  showCreateCfg.value = true
}
</script>

<template>
  <div class="page">
    <div class="page-title">
      <n-tag v-if="node" :type="node.status === 'online' ? 'success' : 'warning'" round size="small" :bordered="false">
        {{ node.status === 'online' ? '在线' : '离线' }}
      </n-tag>
      {{ node?.name ?? nodeId }}
      <n-button size="tiny" quaternary @click="openRename" title="编辑备注(节点显示名)">
        <span style="font-size:13px">✎</span>
      </n-button>
      <span class="muted" style="font-size:12.5px; font-weight:400">
        {{ node?.hostname }} · {{ node?.os_name }} {{ node?.os_version }} ({{ node?.os_arch }})
      </span>
      <span class="muted" style="font-size:13px; font-weight:400">
        最后心跳 {{ fmtAgo(node?.last_seen) }}
      </span>
      <n-button size="small" style="margin-left:auto" @click="probeNow">⟳ 立即探测</n-button>
    </div>

    <n-tabs v-model:value="tab" type="line" animated>
      <!-- 概览 -->
      <n-tab-pane name="overview" tab="概览">
        <n-card v-if="node" :bordered="false" style="margin-bottom:16px">
          <n-descriptions :column="3" size="small" label-placement="left">
            <n-descriptions-item label="主机名">{{ node.hostname }}</n-descriptions-item>
            <n-descriptions-item label="系统">{{ node.os_name }} {{ node.os_version }}</n-descriptions-item>
            <n-descriptions-item label="架构">{{ node.os_arch }}</n-descriptions-item>
            <n-descriptions-item label="Agent 版本"><span class="mono">{{ node.agent_version }}</span></n-descriptions-item>
            <n-descriptions-item label="协议版本"><span class="mono">{{ node.proto_version }}</span></n-descriptions-item>
            <n-descriptions-item label="纳管时间">{{ fmtTime(node.created_at) }}</n-descriptions-item>
            <n-descriptions-item label="探测能力">
              <n-space :size="4">
                <n-tag v-for="c in node.capabilities" :key="c" size="tiny" :bordered="false">{{ c }}</n-tag>
              </n-space>
            </n-descriptions-item>
          </n-descriptions>
        </n-card>

        <n-space :size="16" v-if="metric && hasLiveMetric">
          <n-card title="CPU" size="small" style="width:260px">
            <n-progress type="line" :percentage="Math.round(metric.cpu)" indicator-placement="inside"
              :status="metric.cpu > 85 ? 'error' : metric.cpu > 60 ? 'warning' : 'success'" />
          </n-card>
          <n-card title="内存" size="small" style="width:260px">
            <n-progress v-if="memPct !== null" type="line" :percentage="memPct" indicator-placement="inside"
              :status="memPct > 90 ? 'error' : memPct > 75 ? 'warning' : 'success'" />
            <div class="muted" style="margin-top:6px; font-size:12px">
              {{ metric.mem_used }} / {{ metric.mem_total }} MB
            </div>
          </n-card>
          <n-card v-for="disk in diskMetrics" :key="disk.path" :title="`磁盘 ${disk.path}`" size="small" style="width:260px">
            <n-progress v-if="diskPercentage(disk.used_gb, disk.total_gb) !== null" type="line"
              :percentage="diskPercentage(disk.used_gb, disk.total_gb) ?? 0" indicator-placement="inside"
              :status="(diskPercentage(disk.used_gb, disk.total_gb) ?? 0) > 90 ? 'error' : (diskPercentage(disk.used_gb, disk.total_gb) ?? 0) > 75 ? 'warning' : 'success'" />
            <div class="muted" style="margin-top:6px; font-size:12px">
              {{ disk.used_gb }} / {{ disk.total_gb }} GB
            </div>
          </n-card>
          <n-card title="负载" size="small" style="width:180px">
            <div style="font-size:26px; font-weight:700">{{ metric.load1.toFixed(2) }}</div>
            <div class="muted" style="font-size:12px">load1（历史曲线 P1 提供）</div>
          </n-card>
        </n-space>
        <n-empty v-else description="暂无心跳快照(节点刚接入时需等约 30 秒第一条心跳)" style="margin:30px 0" />
      </n-tab-pane>

      <!-- 应用 -->
      <n-tab-pane name="apps" tab="应用">
        <n-data-table :columns="appColumns" :data="apps" :bordered="false" size="small" />
        <n-empty v-if="apps.length === 0" description="该节点暂无应用清单（等待探测上报或点击「立即探测」）" style="margin:30px 0" />
      </n-tab-pane>

      <!-- 指令 -->
      <n-tab-pane name="commands" tab="指令">
        <n-data-table :columns="cmdColumns" :data="commands" :bordered="false" size="small" />
        <div class="muted" style="margin-top:10px; font-size:12px">最近 20 条；点击「详情」查看输出与阶段结果，全部历史见「指令中心」</div>
      </n-tab-pane>

      <!-- 终端(Web 终端,docs/04 §8);display-directive=show:切走仅隐藏不卸载,
      会话与 KeepAlive 同策略跨 tab 存活 -->
      <n-tab-pane name="terminal" tab="终端" display-directive="show">
        <NodeTerminal v-if="node" :nodeID="nodeId" :nodeName="node.name" :online="node.status === 'online'"
          :hasPty="node.capabilities?.includes('pty') ?? false" />
      </n-tab-pane>

      <!-- 文件(docs/04 §11) -->
      <n-tab-pane name="files" tab="文件">
        <FileManager v-if="node" :nodeID="nodeId" :online="node.status === 'online'" />
      </n-tab-pane>

      <!-- 告警 -->
      <n-tab-pane name="alerts" tab="告警">
        <n-card size="small" :loading="alertOverridesLoading" style="max-width:760px">
          <div class="muted" style="font-size:12px; margin-bottom:14px">
            节点可单独调整阈值；未自定义的指标继承系统全局阈值。关闭本节点告警后该节点停止发信。
          </div>
          <div v-if="alertOverrides" style="display:flex; flex-direction:column; gap:4px">
            <div style="display:flex; align-items:center; gap:10px; padding:10px 0; border-bottom:1px solid #333340">
              <span style="font-weight:600">本节点告警</span>
              <n-switch :value="alertOverrides.effective_enabled"
                :disabled="!alertOverrides.global_enabled"
                @update:value="alertOverrides.overrides.enabled = $event" />
              <span class="muted" style="font-size:12px">
                {{ alertOverrides.global_enabled ? (alertOverrides.effective_enabled ? '已启用' : '已停用') : '全局告警未启用' }}
              </span>
            </div>
            <div v-for="item in alertThresholds" :key="item.key"
              style="display:grid; grid-template-columns:minmax(80px, 1fr) auto minmax(180px, 1fr) minmax(140px, 1fr); gap:12px; align-items:center; padding:10px 0; border-bottom:1px solid #333340">
              <span style="font-weight:600">{{ item.label }}</span>
              <n-switch :value="alertOverrides.overrides[item.key] !== null"
                @update:value="setAlertOverride(item.key, $event)" />
              <div style="display:flex; align-items:center; gap:8px">
                <n-input-number v-if="alertOverrides.overrides[item.key] !== null"
                  v-model:value="alertOverrides.overrides[item.key]" :min="1" :max="100" />
                <span v-else class="muted">继承全局 {{ alertOverrides.global[item.key] }}%</span>
              </div>
              <span class="muted" style="font-size:12px">有效阈值：{{ effectiveAlertThreshold(item.key) }}%</span>
            </div>
          </div>
          <n-empty v-else-if="!alertOverridesLoading" description="暂时无法读取该节点的告警阈值" style="margin:20px 0" />
          <n-space justify="end" style="margin-top:14px">
            <n-button size="small" :disabled="!alertOverrides" :loading="alertOverridesLoading" @click="loadAlertOverrides">刷新</n-button>
            <n-button size="small" type="primary" :disabled="!alertOverrides" :loading="alertOverridesSaving" @click="saveAlertOverrides">保存阈值</n-button>
          </n-space>
        </n-card>
      </n-tab-pane>

      <!-- 配置 -->
      <n-tab-pane name="configs" tab="配置">
        <n-space style="margin-bottom:12px">
          <n-button size="small" type="primary" @click="showCreateCfg = true">＋ 新建配置目标</n-button>
        </n-space>

        <!-- 发现的配置(nginx -T/caddy import/Docker 挂载;一键纳管 docs/01 §6) -->
        <div v-if="confCandidates.length > 0" style="margin-bottom:16px">
          <div class="muted" style="font-size:12px; margin-bottom:6px">
            发现的配置文件（探测自动识别;纳管后即可在线编辑/校验/下发,路径可手改兜底）
          </div>
          <div v-for="c in confCandidates" :key="c.path"
            style="display:flex; align-items:center; gap:10px; padding:5px 10px; border:1px solid #333340; border-radius:6px; margin-bottom:4px">
            <n-tag size="tiny" :bordered="false" :type="c.main ? 'success' : 'default'">{{ c.main ? '主配置' : '候选' }}</n-tag>
            <span class="mono" style="font-size:12.5px; flex:1">{{ c.path }}</span>
            <span class="muted" style="font-size:11.5px">{{ c.source }}</span>
            <n-button v-if="!managedPaths.has(c.path)" size="tiny" quaternary type="primary" @click="adoptCandidate(c)">纳管</n-button>
            <span v-else class="muted" style="font-size:11.5px">已纳管</span>
          </div>
        </div>

        <n-data-table :columns="cfgColumns" :data="configs" :bordered="false" size="small" />
        <n-empty v-if="configs.length === 0" description="暂无配置目标——点击「新建配置目标」开始管理该节点的应用配置" style="margin:30px 0" />

        <n-modal v-model:show="showCreateCfg" preset="dialog" title="新建配置目标" positive-text="创建" negative-text="取消" @positive-click="createConfig">
          <div style="margin-top:10px; display:flex; flex-direction:column; gap:12px">
            <div>
              <div class="muted" style="font-size:12px; margin-bottom:4px">应用类型（须已注册校验命令）</div>
              <n-select v-model:value="createAppType" :options="[{ label: 'nginx', value: 'nginx' }, { label: 'caddy', value: 'caddy' }]" />
            </div>
            <div>
              <div class="muted" style="font-size:12px; margin-bottom:4px">目标路径（绝对路径，如 /etc/nginx/conf.d/blog.conf）</div>
              <n-input v-model:value="createPath" class="mono" placeholder="/etc/nginx/conf.d/xxx.conf" />
            </div>
            <div>
              <div class="muted" style="font-size:12px; margin-bottom:4px">初始内容（保存为首版草稿，编辑/下发随时可做）</div>
              <n-input v-model:value="createContent" type="textarea" :rows="8" class="mono" placeholder="# 初始配置内容" />
            </div>
          </div>
        </n-modal>
      </n-tab-pane>
    </n-tabs>

    <!-- 共享详情抽屉 -->
    <AppDetailDrawer v-model:show="showAppDetail" :app="appDetailRow" />
    <CommandDetailDrawer v-model:show="showCmdDetail" :command-id="cmdDetailId" />

    <!-- 备注编辑(节点显示名) -->
    <n-modal v-model:show="showRename" preset="dialog" title="编辑备注(节点显示名)"
      positive-text="保存" negative-text="取消" @positive-click="saveRename">
      <div style="margin-top:8px">
        <n-input v-model:value="renameValue" placeholder="如:阿里云-杭州/web-01" :maxlength="64" />
        <div class="muted" style="font-size:12px; margin-top:6px">
          仅改面板显示名,不影响认证与 Agent;主机名保持在下方信息行展示
        </div>
      </div>
    </n-modal>
  </div>
</template>
