<script setup lang="ts">
import { computed, h, onActivated, onMounted, onUnmounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  NCard, NTabs, NTabPane, NTag, NSpace, NButton, NDataTable, NDescriptions, NDescriptionsItem,
  NEmpty, NModal, NInput, NInputNumber, NSelect, NSwitch, NRadioGroup, NRadioButton, NSpin,
  useMessage, type DataTableColumns,
} from 'naive-ui'
import { api, fmtAgo, fmtTime, type AlertThresholdKey, type NodeAlertOverrides, type AppRow, type Command, type ConfigTarget, type Metric, type Node } from '../api'
import { onEvent } from '../api/ws'
import { useTerminalStore } from '../stores/terminals'
import AppDetailDrawer from '../components/AppDetailDrawer.vue'
import CommandDetailDrawer from '../components/CommandDetailDrawer.vue'
import DockerOps from '../components/DockerOps.vue'
import MetricSparkline from '../components/MetricSparkline.vue'
import MetricDetailChart from '../components/MetricDetailChart.vue'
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
    if (data.latest_metric?.uptime_s && data.latest_metric.uptime_s > 0) {
      uptimeS.value = data.latest_metric.uptime_s
    }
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

// 心跳快照里的运行秒数(老 Agent 缺省 → null 显示 —)
const uptimeS = ref<number | null>(null)

// —— 网卡展示:信息卡只显示选中网卡的 IP;全部网卡沉到手风琴,点行选中(偏好存 localStorage) ——
const showIfaces = ref(false)
const selIfaceName = ref('')
const IFACE_KEY = `herd.iface.${nodeId}`

const selectedIface = computed(() => {
  const list = node.value?.net_ifaces ?? []
  return list.find((f) => f.name === selIfaceName.value) ?? list[0] ?? null
})

// 主展示地址:优先 IPv4(不含 ':' 的 CIDR),无则第一个
function primaryAddr(f: { addrs: string[] } | null): string {
  if (!f?.addrs?.length) return '—'
  return f.addrs.find((a) => !a.includes(':')) ?? f.addrs[0]
}

function selectIface(name: string) {
  selIfaceName.value = name
  try { localStorage.setItem(IFACE_KEY, name) } catch { /* 隐私模式等场景静默 */ }
}

// 恢复上次的选中(网卡不存在时 computed 自动回退第一块)
try {
  const saved = localStorage.getItem(IFACE_KEY)
  if (saved) selIfaceName.value = saved
} catch { /* localStorage 不可用时忽略 */ }

// 运行时间人性化:5 天 1 小时 26 分钟
function fmtUptime(s: number | null): string {
  if (s === null || s <= 0) return '—'
  const d = Math.floor(s / 86400)
  const h = Math.floor((s % 86400) / 3600)
  const m = Math.floor((s % 3600) / 60)
  const parts: string[] = []
  if (d) parts.push(`${d} 天`)
  if (h) parts.push(`${h} 小时`)
  parts.push(`${m} 分钟`)
  return parts.join(' ')
}

// 实时：心跳快照直达概览卡片
let off: (() => void) | null = null
onMounted(() => {
  consumePendingTab()
  loadNode(); loadApps(); loadCommands(); loadConfigs(); loadAlertOverrides()
  loadHistory(); loadCustomDefs(); loadRoute(); loadLayout()
  histTimer = setInterval(loadHistory, 60000) // 趋势曲线 60s 兜底刷新,实时当前值走 WSS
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
        if (typeof p.uptime_s === 'number' && p.uptime_s > 0) uptimeS.value = p.uptime_s
    } else if (ev.topic === 'report.updated') {
      loadApps()
    } else if (ev.topic === 'command.status') {
      loadCommands()
    } else if (ev.topic === 'route.updated') {
      // 探测完成事件(route.probe 指令终态):结束 loading 并拉取最新结果
      if (ev.payload?.done) finishProbe(); else loadRoute()
    }
  })
})
onUnmounted(() => {
  off?.()
  if (histTimer) clearInterval(histTimer)
  clearTimeout(probeTimer)
})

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

// —— 资源趋势(历史折线,概览卡) ——
type HistPoint = { ts: number; v: number }
type MetricHistoryData = {
  window: string
  bucket: number
  cpu: HistPoint[]
  mem: HistPoint[]
  load1: HistPoint[]
  net: { ts: number; rx: number; tx: number }[]
  disks: { path: string; points: HistPoint[] }[]
  custom: { key: string; name: string; unit?: string; points: HistPoint[] }[]
}
// —— 启发式建议(规则版):按本节点最新指标生成命令 chips,点击跳工作台预填(不自动执行) ——
const suggestChips = computed(() => {
  if (!metric.value || !hasLiveMetric.value) return [] as { label: string; cmd: string }[]
  const chips: { label: string; cmd: string }[] = []
  const m = metric.value
  const diskOver = m.disks?.length
    ? m.disks.some((d) => (d.total_gb ?? 0) > 0 && d.used_gb / d.total_gb > 0.85)
    : (m.disk_total > 0 && m.disk_used / m.disk_total > 0.85)
  if (diskOver) {
    chips.push({ label: '磁盘吃紧 → 看挂载点', cmd: 'df -h' }, { label: '找大文件', cmd: 'du -sh /* 2>/dev/null | sort -rh | head -10' })
  }
  if (m.cpu > 85) {
    chips.push({ label: 'CPU 高 → 按占用排进程', cmd: 'ps aux --sort=-%cpu | head -15' })
  }
  if (m.mem_total > 0 && m.mem_used / m.mem_total > 0.85) {
    chips.push({ label: '内存吃紧 → 用量', cmd: 'free -m' }, { label: '按内存排进程', cmd: 'ps aux --sort=-%mem | head -10' })
  }
  if (m.load1 > Math.max(2, (node.value?.cpu_cores ?? 2) * 1.5)) {
    chips.push({ label: '负载高 → 排队情况', cmd: 'uptime' })
  }
  return chips.slice(0, 4)
})

function gotoWorkbench(cmd: string) {
  router.push({ path: '/commands', query: { node: nodeId, cmd } })
}

const WINDOW_OPTS = [
  { v: '1h', label: '1小时' },
  { v: '6h', label: '6小时' },
  { v: '24h', label: '24小时' },
  { v: '7d', label: '7天' },
]
const histWindow = ref('1h')
const history = ref<MetricHistoryData | null>(null)
let histTimer: ReturnType<typeof setInterval> | undefined

async function loadHistory() {
  try {
    history.value = await api.get<MetricHistoryData>(`/nodes/${nodeId}/metrics/history?window=${histWindow.value}`)
  } catch { /* 趋势非关键路径,静默(实时当前值仍由 WSS 心跳驱动) */ }
}

// 各挂载点磁盘的历史序列;无该 path 的历史时返回 null(卡内显示占位)
function diskPoints(path: string): HistPoint[] | null {
  return history.value?.disks.find((d) => d.path === path)?.points ?? null
}

// 当前值大字按旧进度条阈值变色(CPU 85/60,内存与磁盘 90/75)
function nowColor(pct: number | null, err: number, warn: number): string {
  if (pct === null) return 'var(--text-1)'
  return pct > err ? 'var(--rose)' : pct > warn ? 'var(--gold)' : 'var(--text-1)'
}

// —— 自定义指标(节点级命令探测;命令/脚本双模式,command 含换行即脚本,sh -c 天然支持多行) ——
type CustomMetricDefUI = { key: string; name: string; command: string; unit: string; enabled: boolean; mode?: 'cmd' | 'script' }
const customDefs = ref<CustomMetricDefUI[]>([])
const showCustomEditor = ref(false)
const editorRows = ref<CustomMetricDefUI[]>([])
const savingDefs = ref(false)
const CUSTOM_MAX = 16

// 编辑器行附加字段 → 保存 payload(剥离 mode)
function toPayloadRows(rows: CustomMetricDefUI[]) {
  return rows.filter((r) => r.key.trim() && r.name.trim() && r.command.trim())
    .map(({ key, name, command, unit, enabled }) => ({ key, name, command, unit, enabled }))
}

async function loadCustomDefs() {
  try {
    const d = await api.get<{ data: CustomMetricDefUI[] }>(`/nodes/${nodeId}/custom-metrics`)
    customDefs.value = d.data ?? []
  } catch { /* 非关键路径静默 */ }
}

function openCustomEditor() {
  editorRows.value = customDefs.value.map((d) => ({
    ...d, mode: d.command.includes('\n') ? 'script' : 'cmd',
  }))
  if (editorRows.value.length === 0) {
    editorRows.value.push({ key: '', name: '', command: '', unit: '', enabled: true, mode: 'cmd' })
  }
  showCustomEditor.value = true
}

function addEditorRow() {
  editorRows.value.push({ key: '', name: '', command: '', unit: '', enabled: true, mode: 'cmd' })
}

// 模式切换:命令→脚本原样带入;脚本→命令把多行折叠为 && 串联
function switchRowMode(row: CustomMetricDefUI, mode: 'cmd' | 'script') {
  if (mode === 'cmd' && row.command.includes('\n')) {
    row.command = row.command.split('\n').map((s) => s.trim()).filter(Boolean).join(' && ')
  }
  row.mode = mode
}

// 脚本编辑弹窗
const scriptEditIdx = ref(-1)
const scriptDraft = ref('')
function openScriptEditor(idx: number) {
  scriptEditIdx.value = idx
  scriptDraft.value = editorRows.value[idx].command || '#!/bin/sh\n'
}
function saveScriptEditor() {
  if (scriptEditIdx.value >= 0 && scriptEditIdx.value < editorRows.value.length) {
    editorRows.value[scriptEditIdx.value].command = scriptDraft.value
  }
  scriptEditIdx.value = -1
}

// 脚本编辑窗关闭(遮罩/ESC):未点确定则丢弃草稿
function onScriptModalToggle(v: boolean) {
  if (!v) scriptEditIdx.value = -1
}

function scriptSummary(row: CustomMetricDefUI): string {
  if (!row.command) return '未编写'
  const lines = row.command.split('\n').filter((s) => s.trim())
  return lines.length <= 1 ? lines[0] : `${lines[0]} …(${lines.length} 行)`
}

async function saveCustomDefs() {
  const rows = toPayloadRows(editorRows.value)
  savingDefs.value = true
  try {
    await api.put(`/nodes/${nodeId}/custom-metrics`, { metrics: rows })
    message.success('自定义指标已保存,在线 Agent 将在下个心跳周期生效')
    showCustomEditor.value = false
    await loadCustomDefs()
    await loadHistory()
  } catch (e: any) { message.error(e.message) }
  finally { savingDefs.value = false }
}

// —— 网络线路探测 ——
type RouteHopUI = { ip: string; asn: number; org?: string; line?: string; is_dns?: boolean }
type RouteTargetUI = { target: string; hops: RouteHopUI[]; line?: string }
const routeInfo = ref<{ lines: string[]; targets: RouteTargetUI[]; probed_at: number } | null>(null)
const probing = ref(false)
const showRouteDetail = ref(false)
let probeTimer: ReturnType<typeof setTimeout> | undefined

async function loadRoute() {
  try {
    const d = await api.get<{ data: typeof routeInfo.value }>(`/nodes/${nodeId}/route-probe`)
    routeInfo.value = d.data ?? null
  } catch { /* 非关键路径静默 */ }
}

function startRouteProbe() {
  if (probing.value) return
  probing.value = true
  api.post(`/nodes/${nodeId}/route-probe`, {}).then(() => {
    message.success('线路探测已下发,通常 20-60 秒返回(节点离线时排队等待上线)')
    clearTimeout(probeTimer)
    probeTimer = setTimeout(() => { probing.value = false }, 170000)
  }).catch((e: any) => { message.error(e.message); probing.value = false })
}

function finishProbe() {
  clearTimeout(probeTimer)
  probing.value = false
  loadRoute()
}

// —— 概览卡片顺序(拖拽,面板级偏好) ——
const cardOrder = ref<string[] | null>(null)

async function loadLayout() {
  try {
    const d = await api.get<{ data: string[] | null }>('/system/dashboard-layout')
    cardOrder.value = d.data
  } catch { /* 非关键路径静默 */ }
}

// 自定义卡配色(与内置四色错开的调色板循环)
const customPalette = ['#7aa2f7', '#63d3a6', '#e3c47f', '#ef9d93', '#b48ead']

type MetricCardUI = {
  key: string
  title: string
  color: string
  nowText: string
  nowColor?: string
  points: { ts: number; v: number }[] | null
  format?: (v: number) => string
  sub?: string
}

function fmtRateKBps(v: number): string {
  return v >= 1024 ? `${(v / 1024).toFixed(1)} MB/s` : `${v.toFixed(0)} KB/s`
}

// 全部卡片配置驱动渲染(内置 + 各磁盘 + 网速 + 自定义),顺序由 cardOrder 决定
const allCards = computed<MetricCardUI[]>(() => {
  const cards: MetricCardUI[] = [
    {
      key: 'cpu', title: 'CPU', color: '#eef1f5',
      nowText: metric.value ? Math.round(metric.value.cpu) + '%' : '—',
      nowColor: nowColor(metric.value ? Math.round(metric.value.cpu) : null, 85, 60),
      points: history.value?.cpu ?? null,
    },
    {
      key: 'mem', title: '内存', color: '#63d3a6',
      nowText: memPct.value !== null ? memPct.value + '%' : '—',
      nowColor: nowColor(memPct.value, 90, 75),
      points: history.value?.mem ?? null,
      sub: metric.value ? `${metric.value.mem_used} / ${metric.value.mem_total} MB` : undefined,
    },
    {
      key: 'load', title: '负载', color: '#ef9d93',
      nowText: metric.value ? metric.value.load1.toFixed(2) : '—',
      points: history.value?.load1 ?? null,
      format: (v: number) => v.toFixed(2),
      sub: 'load1 · 1 分钟平均',
    },
    {
      key: 'net', title: '网络', color: '#7aa2f7',
      nowText: metric.value ? fmtRateKBps(metric.value.net_rx) : '—',
      points: history.value?.net?.map((p) => ({ ts: p.ts, v: p.rx })) ?? null,
      format: fmtRateKBps,
      sub: metric.value ? `↑ ${fmtRateKBps(metric.value.net_tx)} 上行` : '下行速率折线',
    },
  ]
  for (const disk of diskMetrics.value) {
    cards.push({
      key: `disk:${disk.path}`, title: `磁盘 ${disk.path}`, color: '#e3c47f',
      nowText: diskPercentage(disk.used_gb, disk.total_gb) !== null ? diskPercentage(disk.used_gb, disk.total_gb) + '%' : '—',
      nowColor: nowColor(diskPercentage(disk.used_gb, disk.total_gb), 90, 75),
      points: diskPoints(disk.path),
      sub: `${disk.used_gb} / ${disk.total_gb} GB`,
    })
  }
  let ci = 0
  for (const d of customDefs.value) {
    if (!d.enabled) continue
    const pts = history.value?.custom?.find((c) => c.key === d.key)?.points ?? null
    const fmt = (v: number) => `${Number.isInteger(v) ? v : v.toFixed(1)}${d.unit ? ' ' + d.unit : ''}`
    cards.push({
      key: `custom:${d.key}`, title: d.name, color: customPalette[ci++ % customPalette.length],
      nowText: pts?.length ? fmt(pts[pts.length - 1].v) : '—',
      points: pts, format: fmt,
      sub: d.unit ? `单位 ${d.unit}` : '自定义指标',
    })
  }
  return cards
})

const sortedCards = computed<MetricCardUI[]>(() => {
  const order = cardOrder.value
  if (!order?.length) return allCards.value
  const idx = new Map(order.map((k, i) => [k, i]))
  return [...allCards.value].sort((a, b) => (idx.get(a.key) ?? 1e9) - (idx.get(b.key) ?? 1e9))
})

// 拖拽:拖动过程中实时重排(ghost 图置为 1px 透明像素,消除浏览器默认"幽灵框");
// dragover 在容器上按鼠标坐标找最近卡片换位,dragend 统一保存最终顺序。
const dragFrom = ref(-1)
const gridRef = ref<HTMLElement | null>(null)
const GHOST_GIF = 'data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7'
let ghostImg: HTMLImageElement | null = null

function onDragStart(e: DragEvent, i: number) {
  dragFrom.value = i
  try {
    if (!ghostImg) {
      ghostImg = document.createElement('img')
      ghostImg.src = GHOST_GIF
      ghostImg.style.position = 'fixed'
      ghostImg.style.top = '-100px'
      ghostImg.style.opacity = '0'
      document.body.appendChild(ghostImg)
    }
    e.dataTransfer?.setDragImage(ghostImg, 0, 0)
    e.dataTransfer!.effectAllowed = 'move'
  } catch { /* 隐藏失败退化为默认幽灵框 */ }
}

// dragover 持续触发:找与鼠标中心距离最近的卡片,若与当前源位置不同则实时换位
function onGridDragOver(e: DragEvent) {
  e.preventDefault()
  const from = dragFrom.value
  if (from < 0 || !gridRef.value) return
  const els = gridRef.value.querySelectorAll('.metric-card')
  if (!els.length) return
  let best = 0
  let bestD = Infinity
  els.forEach((el, i) => {
    const r = (el as HTMLElement).getBoundingClientRect()
    const dx = e.clientX - (r.left + r.width / 2)
    const dy = e.clientY - (r.top + r.height / 2)
    const d = dx * dx + dy * dy
    if (d < bestD) { bestD = d; best = i }
  })
  if (best === from) return
  const keys = sortedCards.value.map((c) => c.key)
  const [moved] = keys.splice(from, 1)
  keys.splice(best, 0, moved)
  cardOrder.value = keys
  dragFrom.value = best // 源位置跟随卡片移动
}

function onDragEnd() {
  if (dragFrom.value >= 0) {
    api.put('/system/dashboard-layout', { order: sortedCards.value.map((c) => c.key) })
      .catch(() => { /* 排序保存失败不阻塞,下次再存 */ })
  }
  dragFrom.value = -1
}

// —— 指标详情弹窗(点击卡片打开;时间窗口独立于卡片上的筛选) ——
const detailCard = ref<MetricCardUI | null>(null)
const showDetail = ref(false)
const detailWindow = ref('24h')
const detailPoints = ref<HistPoint[] | null>(null)
const detailLoading = ref(false)

async function openCardDetail(c: MetricCardUI) {
  detailCard.value = c
  showDetail.value = true
  await loadDetailPoints()
}

async function loadDetailPoints() {
  if (!detailCard.value) return
  detailLoading.value = true
  try {
    const h = await api.get<MetricHistoryData>(`/nodes/${nodeId}/metrics/history?window=${detailWindow.value}`)
    detailPoints.value = seriesByKey(h, detailCard.value.key)
  } catch {
    detailPoints.value = null // 详情非关键路径,失败显示空态
  } finally {
    detailLoading.value = false
  }
}

// 按 key 从 history 响应提取对应序列(与 allCards 的 key 约定一致)
function seriesByKey(h: MetricHistoryData, key: string): HistPoint[] | null {
  if (key === 'cpu') return h.cpu
  if (key === 'mem') return h.mem
  if (key === 'load') return h.load1
  if (key === 'net') return h.net?.map((p) => ({ ts: p.ts, v: p.rx })) ?? null
  if (key.startsWith('disk:')) return h.disks.find((d) => d.path === key.slice(5))?.points ?? null
  if (key.startsWith('custom:')) return h.custom?.find((c) => c.key === key.slice(7))?.points ?? null
  return null
}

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
            <n-descriptions-item v-if="node.cpu_model" label="CPU" :span="3">
              <span class="mono">{{ node.cpu_model }}</span>
              <span v-if="node.cpu_cores" class="muted">（{{ node.cpu_cores }} 物理核）</span>
            </n-descriptions-item>
            <n-descriptions-item label="虚拟化">{{ node.virt || '—' }}</n-descriptions-item>
            <n-descriptions-item label="内核版本"><span class="mono">{{ node.kernel_version || '—' }}</span></n-descriptions-item>
            <n-descriptions-item label="运行时间">{{ fmtUptime(uptimeS) }}</n-descriptions-item>
            <n-descriptions-item v-if="node.net_ifaces?.length" label="IP 地址" :span="3">
              <div>
                <span class="mono">{{ selectedIface ? `${selectedIface.name} ${primaryAddr(selectedIface)}` : '—' }}</span>
                <n-button size="tiny" text type="primary" class="iface-toggle"
                  :title="showIfaces ? '收起' : `全部网卡（${node.net_ifaces.length}）`"
                  @click="showIfaces = !showIfaces">
                  <span class="iface-toggle-arrow" :class="{ up: showIfaces }">▾</span>
                </n-button>
                <!-- 展开列表:嵌在 IP 格内,紧贴 IP 行下方;点行选中为展示来源 -->
                <div v-if="showIfaces" class="iface-list">
                  <div v-for="f in node.net_ifaces" :key="f.name" class="iface-row"
                    :class="{ 'iface-selected': selectedIface?.name === f.name }" @click="selectIface(f.name)">
                    <span class="iface-check">{{ selectedIface?.name === f.name ? '●' : '○' }}</span>
                    <span class="mono iface-name">{{ f.name }}</span>
                    <span class="mono muted" style="font-size:12px">{{ f.mac }}</span>
                    <span class="iface-addr-group">
                      <span v-for="a in f.addrs" :key="a" class="mono iface-addr">{{ a }}</span>
                    </span>
                  </div>
                </div>
              </div>
            </n-descriptions-item>
            <n-descriptions-item label="Agent 版本"><span class="mono">{{ node.agent_version }}</span></n-descriptions-item>
            <n-descriptions-item label="协议版本"><span class="mono">{{ node.proto_version }}</span></n-descriptions-item>
            <n-descriptions-item label="纳管时间">{{ fmtTime(node.created_at) }}</n-descriptions-item>
            <n-descriptions-item label="探测能力">
              <n-space :size="4">
                <n-tag v-for="c in node.capabilities" :key="c" size="tiny" :bordered="false">{{ c }}</n-tag>
              </n-space>
            </n-descriptions-item>
            <n-descriptions-item label="网络线路">
              <n-space :size="4" align="center">
                <template v-if="routeInfo?.lines?.length">
                  <n-tag v-for="l in routeInfo.lines" :key="l" size="tiny" :bordered="false" type="info">{{ l }}</n-tag>
                </template>
                <span v-else class="muted" style="font-size:12px">未探测</span>
                <n-button size="tiny" quaternary type="primary" :loading="probing" @click="startRouteProbe">
                  {{ probing ? '探测中…' : '探测线路' }}
                </n-button>
                <n-button v-if="routeInfo" size="tiny" quaternary @click="showRouteDetail = true">明细</n-button>
              </n-space>
            </n-descriptions-item>
          </n-descriptions>
        </n-card>

        <div v-if="history || (metric && hasLiveMetric)" class="metric-zone">
          <div class="metric-bar">
            <div class="metric-bar-title">
              <span class="metric-bar-name">资源趋势</span>
              <span class="muted">每 30s 采样</span>
            </div>
            <n-space :size="10" align="center">
              <n-button size="tiny" text type="primary" @click="openCustomEditor">+ 自定义指标</n-button>
              <n-radio-group v-model:value="histWindow" size="small" @update:value="loadHistory">
                <n-radio-button v-for="o in WINDOW_OPTS" :key="o.v" :value="o.v">{{ o.label }}</n-radio-button>
              </n-radio-group>
            </n-space>
          </div>
          <!-- TransitionGroup:拖拽实时重排时其他卡片 FLIP 平滑滑动(.metric-card-anim-move);
               外层 div 仅为拿 gridRef(TransitionGroup ref 是组件实例非 DOM) -->
          <!-- 启发式建议:负载异常时的命令快捷入口 -->
          <div v-if="suggestChips.length" style="margin-bottom:10px">
            <span class="muted" style="font-size:12px; margin-right:8px">负载建议</span>
            <n-space :size="6" style="display:inline-flex">
              <n-tag v-for="s in suggestChips" :key="s.cmd" size="small" :bordered="false" type="warning"
                style="cursor:pointer" @click="gotoWorkbench(s.cmd)">{{ s.label }}</n-tag>
            </n-space>
          </div>
          <div ref="gridRef" @dragover="onGridDragOver">
            <TransitionGroup tag="div" name="metric-card-anim" class="metric-grid">
              <!-- 把手负责拖拽排序,卡体点击打开详情大图 -->
              <n-card v-for="(c, i) in sortedCards" :key="c.key" size="small" class="metric-card clickable"
                :class="{ 'card-dragging': dragFrom === i }" @click="openCardDetail(c)">
                <template #header>
                  <span class="drag-grip" title="拖动调整顺序" draggable="true"
                    @dragstart="onDragStart($event, i)" @dragend="onDragEnd">⠿</span>
                  {{ c.title }}
                </template>
                <div class="metric-now" :style="c.nowColor ? { color: c.nowColor } : {}">{{ c.nowText }}</div>
                <MetricSparkline v-if="c.points?.length" :points="c.points" :color="c.color" :format="c.format" />
                <div v-else class="spark-none">暂无历史数据</div>
                <div v-if="c.sub" class="muted metric-sub">{{ c.sub }}</div>
              </n-card>
            </TransitionGroup>
          </div>
        </div>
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

    <!-- 自定义指标编辑(节点级命令探测;命令/脚本双模式) -->
    <n-modal v-model:show="showCustomEditor" preset="card" title="自定义指标(命令探测)" style="width:900px">
      <div class="muted" style="font-size:12px; margin-bottom:10px">
        Agent 随 30s 心跳在节点本地执行,取 stdout 中<b>首个数值</b>作为指标值(单次超时 5 秒)。
        可选「命令」(单行)或「脚本」(多行,点编辑窗编写)——在节点上执行,可 curl 任意厂商接口。
        最多 {{ CUSTOM_MAX }} 条;新增后首个心跳生效(约 30s)。
      </div>
      <div v-for="(row, idx) in editorRows" :key="idx" class="cm-row">
        <n-select v-model:value="row.mode" size="small" style="width:88px"
          :options="[{ label: '命令', value: 'cmd' }, { label: '脚本', value: 'script' }]"
          @update:value="(v) => switchRowMode(row, v)" />
        <n-input v-model:value="row.name" placeholder="名称(如:剩余流量)" style="width:130px" :maxlength="32" />
        <n-input v-model:value="row.key" placeholder="标识(如:traffic_left)" style="width:150px" :maxlength="64" />
        <n-input v-if="row.mode !== 'script'" v-model:value="row.command" placeholder="shell 命令,输出首个数值" style="flex:1" :maxlength="512" />
        <button v-else class="script-edit-btn" type="button" @click="openScriptEditor(idx)">
          <span :class="{ 'script-empty': !row.command }">{{ scriptSummary(row) }}</span>
          <span class="script-edit-tag">编辑脚本</span>
        </button>
        <n-input v-model:value="row.unit" placeholder="单位" style="width:70px" :maxlength="16" />
        <n-button size="small" quaternary type="error" @click="editorRows.splice(idx, 1)">删</n-button>
      </div>
      <n-space style="margin-top:12px" :size="8">
        <n-button size="small" dashed :disabled="editorRows.length >= CUSTOM_MAX" @click="addEditorRow">+ 添加指标</n-button>
        <span class="muted" style="font-size:12px">{{ editorRows.length }} / {{ CUSTOM_MAX }}</span>
      </n-space>
      <template #footer>
        <n-space justify="end" :size="8">
          <n-button size="small" @click="showCustomEditor = false">取消</n-button>
          <n-button size="small" type="primary" :loading="savingDefs" @click="saveCustomDefs">保存</n-button>
        </n-space>
      </template>
    </n-modal>

    <!-- 脚本编辑窗(多行 sh;Agent 以 sh -c 整体执行) -->
    <n-modal :show="scriptEditIdx >= 0" preset="card" title="编辑探测脚本" style="width:680px"
      @update:show="onScriptModalToggle">
      <div class="muted" style="font-size:12px; margin-bottom:8px">
        多行 sh 脚本,由 Agent 以 <code>sh -c</code> 整体执行;stdout 中<b>首个数值</b>即指标值(超时 5 秒)。
      </div>
      <n-input v-model:value="scriptDraft" type="textarea" :rows="12" :maxlength="4096"
        placeholder="#!/bin/sh&#10;# 例如:查询厂商剩余流量&#10;curl -s &quot;https://api.example.com/v1/info?key=KEY&quot; | jq -r '.data_left'"
        style="font-family: 'JetBrains Mono', Consolas, monospace; font-size:12.5px" />
      <template #footer>
        <n-space justify="end" :size="8">
          <n-button size="small" @click="scriptEditIdx = -1">取消</n-button>
          <n-button size="small" type="primary" @click="saveScriptEditor">确定</n-button>
        </n-space>
      </template>
    </n-modal>

    <!-- 线路探测逐跳明细 -->
    <n-modal v-model:show="showRouteDetail" preset="card" title="线路探测明细(去程路由)" style="width:860px">
      <div class="muted" style="font-size:12px; margin-bottom:10px">
        判定口径:节点发出的去程路径,按特征骨干段/ASN 给出倾向性标注;逐跳明细供人工核验。
        探测时间:{{ routeInfo ? fmtTime(routeInfo.probed_at) : '—' }}
      </div>
      <div v-for="t in routeInfo?.targets ?? []" :key="t.target" class="route-target">
        <div class="route-target-head">
          <span style="font-weight:600">{{ t.target }}</span>
          <n-tag v-if="t.line" size="tiny" :bordered="false" type="info">{{ t.line }}</n-tag>
        </div>
        <div class="route-hops mono">
          <div v-for="(h, hi) in t.hops ?? []" :key="hi" class="route-hop-row"
            :class="{ 'route-hop-line': !!h.line, 'route-hop-dns': h.is_dns }">
            <span class="route-hop-idx">{{ hi + 1 }}</span>
            <span class="route-hop-ip">{{ h.ip || '*' }}</span>
            <span v-if="h.asn" class="route-hop-asn">AS{{ h.asn }}</span>
            <span v-if="h.line" class="route-hop-tag">{{ h.line }}</span>
            <span v-if="h.is_dns" class="route-hop-tag">目标</span>
          </div>
        </div>
      </div>
    </n-modal>

    <!-- 指标详情大图(点击资源卡打开;窗口独立于卡片筛选) -->
    <n-modal v-model:show="showDetail" preset="card" :title="`${detailCard?.title ?? ''} · 趋势详情`" style="width:940px">
      <div class="detail-head">
        <div class="metric-now" :style="detailCard?.nowColor ? { color: detailCard.nowColor } : {}">{{ detailCard?.nowText }}</div>
        <n-radio-group v-model:value="detailWindow" size="small" @update:value="loadDetailPoints">
          <n-radio-button v-for="o in WINDOW_OPTS" :key="o.v" :value="o.v">{{ o.label }}</n-radio-button>
        </n-radio-group>
      </div>
      <n-spin :show="detailLoading">
        <div style="min-height:280px">
          <MetricDetailChart v-if="detailPoints && detailPoints.length >= 2"
            :points="detailPoints" :color="detailCard?.color" :format="detailCard?.format" />
          <n-empty v-else-if="!detailLoading" description="该时间段暂无采样数据" style="padding:90px 0" />
        </div>
      </n-spin>
      <div class="muted" style="font-size:12px; margin-top:8px">
        每 30s 采样一次;悬停查看逐点读数;历史数据保留 7 天。
      </div>
    </n-modal>
  </div>
</template>

<style scoped>
/* 概览资源趋势区:筛选行 + 拖拽排序指标卡(折线替代进度条) */
.metric-zone {
  margin-bottom: 4px;
}
.metric-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 10px;
}
.metric-bar-title {
  display: flex;
  align-items: baseline;
  gap: 10px;
}
.metric-bar-name {
  font-size: 14px;
  font-weight: 600;
  color: var(--text-1, #eef1f5);
}
.metric-grid {
  /* 自适应网格:卡片按 minmax 伸缩等分铺满容器,行尾不留空白死角 */
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(260px, 1fr));
  gap: 16px;
}
/* TransitionGroup FLIP:拖拽重排时其他卡片平滑滑动;180ms 短时长保证跟手 */
.metric-card-anim-move,
.metric-card-anim-enter-active {
  transition: transform 0.18s ease, opacity 0.18s ease;
}
.metric-card-anim-enter-from {
  opacity: 0;
  transform: scale(0.94);
}
.metric-card-anim-leave-active {
  transition: opacity 0.15s ease;
  /* grid 布局下 absolute 会让离场卡乱飘,仅渐隐即可;其余卡由 move 动画滑动补位 */
}
.metric-card-anim-leave-to {
  opacity: 0;
}
.metric-card {
  min-width: 0; /* grid 子项允许收缩,防长内容撑破列宽 */
}
.metric-card.clickable {
  cursor: pointer;
  transition: border-color 0.15s ease;
}
.metric-card.clickable:hover {
  border-color: var(--line-strong, #2f343c);
}
/* 全部网卡展开列表(嵌在 IP 地址格内)+ 箭头开关 */
.iface-list {
  margin-top: 6px;
}
.iface-toggle {
  margin-left: 10px;
}
.iface-toggle-arrow {
  font-size: 12px;
  display: inline-block;
  transition: transform 0.15s ease;
}
.iface-toggle-arrow.up {
  transform: rotate(180deg);
}
.iface-row {
  display: flex;
  align-items: center;
  gap: 14px;
  padding: 8px 12px;
  border-radius: 8px;
  cursor: pointer;
  transition: background 0.15s ease;
  border-left: 2px solid transparent;
}
.iface-row:hover {
  background: var(--bg-3, #1b1f25);
}
.iface-row.iface-selected {
  background: var(--bg-3, #1b1f25);
  border-left-color: var(--gold, #e3c47f);
}
.iface-check {
  width: 14px;
  text-align: center;
  color: var(--gold, #e3c47f);
  font-size: 11px;
}
.iface-name {
  font-weight: 600;
  color: var(--text-1, #eef1f5);
  min-width: 90px;
}
.iface-addr-group {
  display: flex;
  gap: 8px;
  flex-wrap: wrap;
}
.iface-addr {
  font-size: 12.5px;
  background: var(--bg-2, #15181d);
  padding: 2px 8px;
  border-radius: 4px;
}
.detail-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  margin-bottom: 10px;
}
.detail-head .metric-now {
  font-size: 30px;
}
.card-dragging {
  opacity: 0.45;
  outline: 1.5px dashed var(--accent, #a9b1bd);
  outline-offset: -1.5px;
}
/* 拖拽把手 */
.drag-grip {
  cursor: grab;
  opacity: 0.35;
  margin-right: 6px;
  font-size: 12px;
  user-select: none;
}
.metric-card:active .drag-grip {
  cursor: grabbing;
}
.metric-now {
  font-size: 24px;
  font-weight: 700;
  line-height: 1.2;
  margin-bottom: 8px;
  font-variant-numeric: tabular-nums;
}
.metric-sub {
  margin-top: 6px;
  font-size: 12px;
}
.spark-none {
  display: flex;
  align-items: center;
  justify-content: center;
  height: 64px;
  font-size: 12px;
  opacity: 0.45;
}
/* 自定义指标编辑行 */
.cm-row {
  display: flex;
  gap: 8px;
  align-items: center;
  margin-bottom: 8px;
}
/* 脚本模式:行内编辑入口(摘要 + 编辑标签) */
.script-edit-btn {
  flex: 1;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  height: 34px;
  padding: 0 10px;
  border: 1px solid var(--line, #23272e);
  border-radius: 3px;
  background: transparent;
  color: var(--text-2, #a4abb8);
  font-size: 12.5px;
  cursor: pointer;
  text-align: left;
  font-family: "JetBrains Mono", Consolas, monospace;
  transition: border-color 0.15s ease, color 0.15s ease;
}
.script-edit-btn:hover {
  border-color: var(--line-strong, #2f343c);
  color: var(--text-1, #eef1f5);
}
.script-edit-btn .script-empty {
  opacity: 0.45;
}
.script-edit-btn .script-edit-tag {
  flex-shrink: 0;
  color: var(--gold, #e3c47f);
  font-size: 11.5px;
  font-family: inherit;
}
/* 线路明细 */
.route-target {
  margin-bottom: 16px;
}
.route-target-head {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 6px;
}
.route-hop-row {
  display: flex;
  align-items: baseline;
  gap: 12px;
  padding: 2px 8px;
  font-size: 12.5px;
  border-radius: 4px;
}
.route-hop-row:nth-child(odd) {
  background: var(--bg-2, #15181d);
}
.route-hop-idx {
  width: 22px;
  opacity: 0.5;
  text-align: right;
}
.route-hop-ip {
  min-width: 140px;
}
.route-hop-asn {
  opacity: 0.7;
}
.route-hop-tag {
  color: var(--gold, #e3c47f);
  font-size: 11.5px;
}
.route-hop-line {
  background: rgba(227, 196, 127, 0.08);
}
.route-hop-dns .route-hop-ip {
  font-weight: 600;
}
</style>
