<script setup lang="ts">
// 命令工作台(docs/06 §4):Tab1 工作台(发起 → 批次执行流 → 对比) / Tab2 审计(批次档案 + 全部记录)。
// exec 过程流(command.stream topic)实时追加到节点行;最终 stdout 以回执为准。
import { computed, h, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  NCard, NDataTable, NTag, NButton, NInput, NInputNumber, NSelect, NSpace, NModal,
  NDescriptions, NDescriptionsItem, NPagination, NPopconfirm, NTabs, NTabPane, NPopover,
  NGrid, NGi, NEmpty, useMessage, type DataTableColumns,
} from 'naive-ui'
import { api, fmtTime, type Command, type Node, type Page, type Metric } from '../api'
import { onEvent } from '../api/ws'
import CommandDetailDrawer from '../components/CommandDetailDrawer.vue'

const message = useMessage()
const route = useRoute()
const router = useRouter()

const activeTab = ref<'workspace' | 'audit'>('workspace')

// ---------- 执行台:发起(单选走同一 batch 端点;多选即批量下发) ----------
const nodes = ref<Node[]>([])
const execNodes = ref<string[]>([])
const execCmd = ref('')
const execTimeout = ref(120)
const execSending = ref(false)
const showConfirm = ref(false)

const nodeOptions = computed(() =>
  nodes.value.map((n) => ({ label: n.name + (n.status === 'online' ? '' : '（离线）'), value: n.id })))
const selectAllOnline = () => {
  execNodes.value = nodes.value.filter((n) => n.status === 'online' && n.enabled).map((n) => n.id)
}

// ---------- 历史回填 + 收藏 ----------
const histCmds = ref<string[]>([])
const showHist = ref(false)
const favs = ref<string[]>([])
const showFavs = ref(false)

async function loadHist() {
  try {
    const d = await api.get<{ data: string[] }>('/commands/history-commands?limit=30')
    histCmds.value = d.data ?? []
  } catch { histCmds.value = [] }
}
async function loadFavs() {
  try {
    const d = await api.get<{ data: string[] }>('/command-favorites')
    favs.value = d.data ?? []
  } catch { favs.value = [] }
}
async function saveFavs() {
  try { await api.put('/command-favorites', { data: favs.value }) } catch { /* 收藏失败静默 */ }
}
function toggleFav() {
  const cmd = execCmd.value.trim()
  if (!cmd) return
  const idx = favs.value.indexOf(cmd)
  if (idx >= 0) {
    favs.value.splice(idx, 1)
    message.info('已取消收藏')
  } else {
    favs.value.unshift(cmd)
    message.success('已收藏当前命令')
  }
  saveFavs()
}
const isFav = computed(() => favs.value.includes(execCmd.value.trim()))

// ---------- 启发式建议:按所选节点最新指标生成(规则版,点击填入不自动执行) ----------
const suggestChips = ref<{ label: string; cmd: string }[]>([])
let suggestSeq = 0

async function refreshSuggestions() {
  const id = execNodes.value[0]
  if (!id) { suggestChips.value = []; return }
  const seq = ++suggestSeq
  try {
    const data = await api.get<{ node: Node; latest_metric: Metric | null }>(`/nodes/${id}`)
    if (seq !== suggestSeq) return // 选区已变,丢弃过期结果
    suggestChips.value = buildSuggestions(data.latest_metric, data.node.cpu_cores)
  } catch { suggestChips.value = [] }
}

function buildSuggestions(m: Metric | null, cores: number): { label: string; cmd: string }[] {
  if (!m) return []
  const chips: { label: string; cmd: string }[] = []
  const diskOver = (m.disks?.length)
    ? m.disks.some((d) => (d.total_gb ?? 0) > 0 && d.used_gb / d.total_gb > 0.85)
    : (m.disk_total > 0 && m.disk_used / m.disk_total > 0.85)
  if (diskOver) {
    chips.push({ label: '磁盘吃紧 → 看挂载点', cmd: 'df -h' })
    chips.push({ label: '找大文件', cmd: 'du -sh /* 2>/dev/null | sort -rh | head -10' })
  }
  if (m.cpu > 85) {
    chips.push({ label: 'CPU 高 → 按占用排进程', cmd: 'ps aux --sort=-%cpu | head -15' })
    chips.push({ label: 'CPU 快照', cmd: 'top -bn1 | head -20' })
  }
  if (m.mem_total > 0 && m.mem_used / m.mem_total > 0.85) {
    chips.push({ label: '内存吃紧 → 用量', cmd: 'free -m' })
    chips.push({ label: '按内存排进程', cmd: 'ps aux --sort=-%mem | head -10' })
  }
  if (m.load1 > Math.max(2, cores * 1.5)) {
    chips.push({ label: '负载高 → 排队情况', cmd: 'uptime' })
  }
  return chips.slice(0, 4)
}

watch(execNodes, () => refreshSuggestions())

// ---------- 批次卡片流(工作台执行流) ----------
type CommandBatchSummary = {
  batch_id: string; type: string; cmd?: string
  total: number; success: number; failed: number; running: number
  created_by: string; created_at: number
}
type BatchCard = { b: CommandBatchSummary; items: Command[]; loading: boolean; compare: boolean }

const wsBatches = ref<BatchCard[]>([])
const curBatch = ref('') // 刚下发的批次(置顶展开)
const commandStreams = ref<Record<string, string>>({}) // command_id → 流式实时输出

async function fetchBatchItems(batchID: string): Promise<Command[]> {
  try {
    const d = await api.get<Page<Command>>(`/commands?parent=${batchID}&page_size=100`)
    return d.data ?? []
  } catch { return [] }
}

async function loadWorkspaceBatches() {
  try {
    const d = await api.get<Page<CommandBatchSummary>>('/commands/batches?page=1&page_size=6')
    const summaries = d.data ?? []
    const old = new Map(wsBatches.value.map((c) => [c.b.batch_id, c]))
    wsBatches.value = summaries.map((b) => {
      const prev = old.get(b.batch_id)
      return { b, items: prev?.items ?? [], loading: prev?.items.length ? false : true, compare: prev?.compare ?? false }
    })
    await Promise.all(wsBatches.value.map(async (card, i) => {
      card.items = await fetchBatchItems(card.b.batch_id)
      card.loading = false
      void i
    }))
  } catch { /* 工作台非关键路径静默 */ }
}

function openBatchFromAudit(batchID: string) {
  curBatch.value = batchID
  activeTab.value = 'workspace'
  // 置顶展开该批次(不在最近列表则前插)
  if (!wsBatches.value.some((c) => c.b.batch_id === batchID)) {
    loadBatchSummary(batchID)
  }
}

async function loadBatchSummary(batchID: string) {
  try {
    const d = await api.get<Page<Command>>(`/commands?parent=${batchID}&page_size=100`)
    const items = d.data ?? []
    if (!items.length) return
    const b: CommandBatchSummary = {
      batch_id: batchID, type: items[0].type,
      cmd: items[0].type === 'exec' ? items[0].payload?.cmd : '',
      total: items.length,
      success: items.filter((c) => c.status === 'success').length,
      failed: items.filter((c) => ['failed', 'lost', 'expired'].includes(c.status)).length,
      running: items.filter((c) => ['pending', 'sent', 'running'].includes(c.status)).length,
      created_by: items[0].created_by, created_at: items[0].created_at,
    }
    wsBatches.value = [{ b, items, loading: false, compare: false }, ...wsBatches.value.filter((c) => c.b.batch_id !== batchID)]
  } catch { /* 静默 */ }
}

function batchSummaryOf(b: CommandBatchSummary) {
  const done = b.success + b.failed
  return { finished: b.total > 0 && done === b.total, running: b.running }
}

// 流式实时输出(atob 解 UTF-8)
function appendStream(commandId: string, dataB64: string) {
  try {
    const bytes = Uint8Array.from(atob(dataB64), (c) => c.charCodeAt(0))
    commandStreams.value[commandId] = (commandStreams.value[commandId] ?? '') + new TextDecoder().decode(bytes)
  } catch { /* 解码失败丢弃该块 */ }
}
function streamTail(c: Command): string {
  const live = commandStreams.value[c.command_id]
  const src = live ?? c.stdout ?? ''
  const lines = src.split('\n')
  return lines.slice(-3).join('\n')
}
function isStreaming(c: Command): boolean {
  return !!commandStreams.value[c.command_id] && ['pending', 'sent', 'running'].includes(c.status)
}

// ---------- 下发 ----------
async function sendExec() {
  if (!execNodes.value.length || !execCmd.value.trim()) return
  execSending.value = true
  try {
    const data = await api.post<{ batch_id: string; created: any[]; skipped: any[] }>('/commands/batch', {
      node_ids: execNodes.value, type: 'exec', timeout_s: execTimeout.value, payload: { cmd: execCmd.value },
    })
    const skippedNote = data.skipped.length ? `，${data.skipped.length} 个节点跳过（离线/禁用）` : ''
    message.success(`已下发 ${data.created.length} 条指令${skippedNote}`)
    execCmd.value = ''
    curBatch.value = data.batch_id
    activeTab.value = 'workspace'
    commandStreams.value = {} // 新批次清流缓存
    await loadHist()
    await loadWorkspaceBatches()
  } catch (e: any) {
    message.error(e.message)
  } finally {
    execSending.value = false
    showConfirm.value = false
  }
}

// ---------- 审计 Tab ----------
// 批次档案
const auditBatches = ref<CommandBatchSummary[]>([])
const auditTotal = ref(0)
const auditPage = ref(1)
const auditLoading = ref(false)

const batchColumns: DataTableColumns<CommandBatchSummary> = [
  { title: '时间', key: 'created_at', width: 160, render: (r) => h('span', { class: 'muted' }, fmtTime(r.created_at)) },
  { title: '类型', key: 'type', width: 100, render: (r) => h('span', { class: 'mono' }, r.type) },
  { title: '命令', key: 'cmd', minWidth: 240, render: (r) => h('span', { class: 'mono muted', style: 'font-size:12px' }, r.cmd || '—') },
  { title: '节点数', key: 'total', width: 80 },
  {
    title: '结果', key: 'result', width: 190,
    render: (r) => h(NSpace, { size: 6 }, {
      default: () => [
        h(NTag, { size: 'tiny', bordered: false, type: 'success' }, { default: () => `成功 ${r.success}` }),
        h(NTag, { size: 'tiny', bordered: false, type: 'error' }, { default: () => `失败 ${r.failed}` }),
        r.running > 0 ? h(NTag, { size: 'tiny', bordered: false, type: 'info' }, { default: () => `进行中 ${r.running}` }) : null,
      ],
    }),
  },
  { title: '发起人', key: 'created_by', width: 100 },
  {
    title: '', key: 'op', width: 90,
    render: (r) => h(NButton, { size: 'tiny', quaternary: true, type: 'primary', onClick: () => openBatchFromAudit(r.batch_id) },
      { default: () => '查看批次' }),
  },
]

async function loadAuditBatches() {
  auditLoading.value = true
  try {
    const d = await api.get<Page<CommandBatchSummary>>(`/commands/batches?page=${auditPage.value}&page_size=15`)
    auditBatches.value = d.data ?? []
    auditTotal.value = d.total
  } catch (e: any) { message.error(e.message) }
  finally { auditLoading.value = false }
}

// 全部记录(筛选增强)
const commands = ref<Command[]>([])
const total = ref(0)
const page = ref(1)
const pageSize = 20
const loading = ref(false)
const statusFilter = ref<string | null>(null)
const typeFilter = ref<string | null>(null)
const nodeFilter = ref<string | null>(null)
const keywordFilter = ref('')
const rangeFilter = ref('all') // all / 1h / 24h / 7d

const TYPE_OPTIONS = ['exec', 'probe', 'config.apply', 'docker.op', 'agent.update', 'route.probe']
const RANGE_OPTIONS = [
  { label: '全部时间', value: 'all' },
  { label: '近 1 小时', value: '1h' },
  { label: '近 24 小时', value: '24h' },
  { label: '近 7 天', value: '7d' },
]

async function loadRecords() {
  loading.value = true
  try {
    const params = new URLSearchParams({ page: String(page.value), page_size: String(pageSize) })
    if (statusFilter.value) params.set('status', statusFilter.value)
    if (typeFilter.value) params.set('type', typeFilter.value)
    if (nodeFilter.value) params.set('node_id', nodeFilter.value)
    if (keywordFilter.value.trim()) params.set('keyword', keywordFilter.value.trim())
    const ranges: Record<string, number> = { '1h': 3600, '24h': 86400, '7d': 604800 }
    if (rangeFilter.value && ranges[rangeFilter.value]) params.set('since', String(Math.floor(Date.now() / 1000) - ranges[rangeFilter.value]))
    const data = await api.get<Page<Command>>(`/commands?${params}`)
    commands.value = data.data ?? []
    total.value = data.total
  } catch (e: any) {
    message.error(e.message)
  } finally {
    loading.value = false
  }
}

// ---------- 记录表格 ----------
const statusTag = (s: string) => {
  const map: Record<string, [string, string]> = {
    success: ['success', 'success'], failed: ['error', 'failed'],
    lost: ['warning', 'lost（结果未知）'], running: ['info', 'running'],
    pending: ['default', 'pending'], sent: ['info', 'sent'], expired: ['default', 'expired'],
  }
  const [type, label] = map[s] ?? ['default', s]
  return h(NTag, { size: 'tiny', round: true, bordered: false, type: type as any }, { default: () => label })
}

function payloadPreview(c: Command): string {
  if (c.type === 'exec') return c.payload?.cmd ?? ''
  if (c.type === 'probe') return (c.payload?.probe_names ?? []).join(', ') || '全部探测器'
  if (c.type === 'config.apply') return c.payload?.target_path ?? ''
  if (c.type === 'route.probe') return '三网线路探测'
  if (c.type === 'docker.op') return `${c.payload?.op ?? ''} ${c.payload?.container ?? ''}`.trim()
  return ''
}

function nodeName(id: string): string {
  return nodes.value.find((n) => n.id === id)?.name ?? id.slice(0, 10) + '…'
}

const recordColumns: DataTableColumns<Command> = [
  { title: '时间', key: 'created_at', width: 160, render: (r) => h('span', { class: 'muted' }, fmtTime(r.created_at)) },
  { title: '指令', key: 'type', width: 110, render: (r) => h('span', { class: 'mono' }, r.type) },
  {
    title: '目标', key: 'payload', minWidth: 260,
    render: (r) => h('span', { class: 'mono muted', style: 'font-size:12px' }, payloadPreview(r)),
  },
  { title: '节点', key: 'node_id', width: 110, render: (r) => nodeName(r.node_id) },
  { title: '状态', key: 'status', width: 120, render: (r) => statusTag(r.status) },
  {
    title: '', key: 'op', width: 140,
    render: (r) => h(NSpace, { size: 4 }, {
      default: () => [
        h(NButton, { size: 'tiny', quaternary: true, onClick: () => openDetail(r) }, { default: () => '详情' }),
        (r.status === 'lost' || r.status === 'failed')
          ? h(NPopconfirm, { onPositiveClick: () => retry(r) }, {
              trigger: () => h(NButton, { size: 'tiny', quaternary: true, type: 'warning' }, { default: () => '重发' }),
              default: () => '重发将生成新指令再次执行（原指令保留在历史中），确定？',
            })
          : null,
      ],
    }),
  },
]

// ---------- 详情抽屉 / 重发 ----------
const detailId = ref<string | null>(null)
const showDetail = ref(false)
function openDetail(c: Command) {
  detailId.value = c.command_id
  showDetail.value = true
}
async function retry(c: Command) {
  try {
    const data = await api.post<{ command_id: string }>(`/commands/${c.command_id}/retry`)
    message.success(`已重发：${data.command_id}`)
    loadRecords()
    loadWorkspaceBatches()
  } catch (e: any) { message.error(e.message) }
}

// ---------- 事件驱动刷新(300ms 防抖) ----------
let reloadTimer: number | null = null
function reloadSoon() {
  if (reloadTimer) return
  reloadTimer = window.setTimeout(() => {
    reloadTimer = null
    if (activeTab.value === 'audit') loadRecords()
    loadWorkspaceBatches()
  }, 300)
}

async function loadNodes() {
  try {
    const data = await api.get<Page<Node>>('/nodes?page_size=100')
    nodes.value = data.data ?? []
    if (!execNodes.value.length && nodes.value.length) execNodes.value = [nodes.value[0].id]
  } catch { /* 忽略 */ }
}

let off: (() => void) | null = null
onMounted(() => {
  loadNodes(); loadHist(); loadFavs()
  loadWorkspaceBatches(); loadAuditBatches(); loadRecords()
  // NodeDetail 建议跳转预填:?node=<id>&cmd=<命令>
  const qNode = route.query.node as string | undefined
  const qCmd = route.query.cmd as string | undefined
  if (qNode) { execNodes.value = [qNode]; refreshSuggestions() }
  if (qCmd) execCmd.value = qCmd
  if (qNode || qCmd) message.info('已按建议预填,确认后执行')
  off = onEvent((ev) => {
    if (ev.topic === 'command.status') reloadSoon()
    else if (ev.topic === 'command.stream') {
      const p = ev.payload as { command_id?: string; data?: string }
      if (p?.command_id && p.data) appendStream(p.command_id, p.data)
    }
  })
})
onUnmounted(() => off?.())

// 从节点详情跳来后清掉 query,避免刷新重复预填
watch(() => route.fullPath, () => {
  if (route.path === '/commands' && (route.query.node || route.query.cmd)) {
    router.replace({ path: '/commands' })
  }
})
</script>

<template>
  <div class="page">
    <div class="page-title">指令中心</div>
    <div class="page-sub">非交互 · 全程审计 · 可批量 —— 交互式调试请用「终端」</div>

    <n-tabs v-model:value="activeTab" type="line" animated style="margin-top:14px">
      <!-- ============ 工作台 ============ -->
      <n-tab-pane name="workspace" tab="工作台">
        <!-- 执行台 -->
        <n-card size="small" :bordered="false" style="margin-bottom:16px">
          <n-space align="center" :wrap="false" style="margin-bottom:10px">
            <n-select v-model:value="execNodes" :options="nodeOptions" multiple filterable
              placeholder="目标节点（可多选批量下发）" size="small" style="min-width:340px; flex:1" :max-tag-count="3" />
            <n-button size="small" @click="selectAllOnline">全部在线</n-button>
            <n-button size="small" quaternary @click="execNodes = nodeOptions.map((o) => o.value)">全选</n-button>
          </n-space>

          <!-- 启发式建议 chips -->
          <div v-if="suggestChips.length" style="margin-bottom:10px">
            <span class="muted" style="font-size:12px; margin-right:8px">按所选节点负载建议</span>
            <n-space :size="6" style="display:inline-flex">
              <n-tag v-for="s in suggestChips" :key="s.cmd" size="small" :bordered="false" type="info"
                style="cursor:pointer" @click="execCmd = s.cmd">{{ s.label }}</n-tag>
            </n-space>
          </div>

          <n-input v-model:value="execCmd" type="textarea" :rows="2"
            placeholder="命令或脚本（经 /bin/sh -c 执行，取完整 stdout/stderr 回执；支持多行）" size="small" />
          <n-space align="center" style="margin-top:8px">
            <n-popover v-model:show="showHist" trigger="click" placement="bottom-start" :width="480">
              <template #trigger>
                <n-button size="small" quaternary :disabled="!histCmds.length">历史 ▾</n-button>
              </template>
              <div style="max-height:320px; overflow:auto">
                <div v-for="c in histCmds" :key="c" class="hist-row mono" @click="execCmd = c; showHist = false">{{ c }}</div>
                <n-empty v-if="!histCmds.length" description="暂无历史命令" style="padding:20px" />
              </div>
            </n-popover>
            <n-popover v-model:show="showFavs" trigger="click" placement="bottom-start" :width="480">
              <template #trigger>
                <n-button size="small" quaternary :disabled="!favs.length">收藏 ▾</n-button>
              </template>
              <div style="max-height:320px; overflow:auto">
                <div v-for="c in favs" :key="c" class="hist-row mono" @click="execCmd = c; showFavs = false">
                  <span>{{ c }}</span>
                  <n-button size="tiny" quaternary type="error" style="float:right"
                    @click.stop="favs = favs.filter((x) => x !== c); saveFavs()">删</n-button>
                </div>
                <n-empty v-if="!favs.length" description="暂无收藏（输入命令后点 ★）" style="padding:20px" />
              </div>
            </n-popover>
            <n-button size="small" quaternary :type="isFav ? 'warning' : 'default'" :title="isFav ? '取消收藏' : '收藏当前命令'"
              @click="toggleFav">★</n-button>

            <span class="muted" style="font-size:12px; margin-left:auto">超时</span>
            <n-input-number v-model:value="execTimeout" size="small" style="width:100px" :min="5" :max="600" />
            <span class="muted" style="font-size:12px">秒</span>
            <n-button type="primary" size="small" :disabled="!execNodes.length || !execCmd.trim()" @click="showConfirm = true">
              执行（{{ execNodes.length }} 节点）
            </n-button>
          </n-space>
          <div class="muted" style="font-size:12px; margin-top:8px">
            输出上限 1MiB；批量下发为每节点一条独立指令、全程审计；离线节点自动跳过；执行中输出实时回显
          </div>
        </n-card>

        <!-- 批次卡片流 -->
        <div class="muted" style="font-size:12px; margin-bottom:8px">最近批次（审计全量见「审计」Tab）</div>
        <n-empty v-if="!wsBatches.length" description="暂无批次记录 —— 从上方执行台发起第一条命令" style="padding:40px 0" />
        <n-card v-for="card in wsBatches" :key="card.b.batch_id" size="small" :bordered="false" style="margin-bottom:12px">
          <div style="display:flex; align-items:center; gap:12px; flex-wrap:wrap">
            <span style="font-weight:600; max-width:420px; overflow:hidden; text-overflow:ellipsis; white-space:nowrap"
              :title="card.b.cmd || card.b.type">
              <span class="mono">{{ card.b.cmd || card.b.type }}</span>
            </span>
            <n-tag size="small" :bordered="false" :type="batchSummaryOf(card.b).finished ? 'success' : 'info'">
              {{ batchSummaryOf(card.b).finished ? '已完成' : `进行中 ${batchSummaryOf(card.b).running}` }}
            </n-tag>
            <span style="font-size:12.5px">
              共 {{ card.b.total }} 节点 ·
              <span style="color:#63d3a6">成功 {{ card.b.success }}</span> ·
              <span style="color:#ef9d93">失败 {{ card.b.failed }}</span>
            </span>
            <span class="muted" style="font-size:12px">{{ fmtTime(card.b.created_at) }} · {{ card.b.created_by }}</span>
            <n-button size="tiny" quaternary style="margin-left:auto"
              @click="card.compare = !card.compare">{{ card.compare ? '列表视图' : '对比视图' }}</n-button>
          </div>

          <!-- 对比视图:节点 × 输出平铺 -->
          <n-grid v-if="card.compare" :cols="2" :x-gap="10" :y-gap="10" style="margin-top:12px">
            <n-gi v-for="c in card.items" :key="c.command_id">
              <div class="cmp-cell">
                <div class="cmp-head">
                  <component :is="() => statusTag(c.status)" />
                  <span style="font-weight:600">{{ nodeName(c.node_id) }}</span>
                  <n-button size="tiny" quaternary style="margin-left:auto" @click="openDetail(c)">详情</n-button>
                </div>
                <pre class="cmp-out mono">{{ isStreaming(c) ? (commandStreams[c.command_id] + '\n▋') : (c.stdout || c.stderr || c.error || '（无输出）') }}</pre>
              </div>
            </n-gi>
          </n-grid>

          <!-- 列表视图:节点行 + 输出尾部 -->
          <div v-else style="margin-top:10px">
            <div v-if="card.loading" class="muted" style="font-size:12px; padding:8px 0">加载中…</div>
            <div v-for="c in card.items" :key="c.command_id" class="batch-row">
              <component :is="() => statusTag(c.status)" />
              <span style="width:150px; overflow:hidden; text-overflow:ellipsis; white-space:nowrap">{{ nodeName(c.node_id) }}</span>
              <pre class="batch-out mono">{{ streamTail(c) || '（无输出）' }}{{ isStreaming(c) ? ' ▋' : '' }}</pre>
              <n-tag v-if="isStreaming(c)" size="tiny" type="info" :bordered="false">实时</n-tag>
              <n-button size="tiny" quaternary @click="openDetail(c)">详情</n-button>
              <n-popconfirm v-if="c.status === 'lost' || c.status === 'failed'" @positive-click="retry(c)">
                <template #trigger>
                  <n-button size="tiny" quaternary type="warning">重发</n-button>
                </template>
                重发将生成新指令再次执行（原指令保留在历史中），确定？
              </n-popconfirm>
            </div>
          </div>
        </n-card>

        <!-- 批次查看入口:审计置顶的当前批次高亮提示 -->
      </n-tab-pane>

      <!-- ============ 审计 ============ -->
      <n-tab-pane name="audit" tab="审计">
        <n-card size="small" :bordered="false" title="批次档案" style="margin-bottom:16px">
          <n-data-table :loading="auditLoading" :bordered="false" size="small"
            :columns="batchColumns" :data="auditBatches" :row-key="(r: any) => r.batch_id" />
          <div style="display:flex; justify-content:flex-end; margin-top:12px" v-if="auditTotal > 15">
            <n-pagination v-model:page="auditPage" :page-size="15" :item-count="auditTotal" @update:page="loadAuditBatches" />
          </div>
        </n-card>

        <n-card size="small" :bordered="false" title="全部记录">
          <n-space style="margin-bottom:12px" align="center">
            <n-select v-model:value="nodeFilter" size="small" style="width:180px" clearable filterable placeholder="节点"
              :options="nodeOptions" @update:value="page = 1; loadRecords()" />
            <n-input v-model:value="keywordFilter" size="small" style="width:200px" clearable placeholder="搜索命令内容"
              @keyup.enter="page = 1; loadRecords()" @clear="page = 1; loadRecords()" />
            <n-select v-model:value="statusFilter" size="small" style="width:130px" clearable placeholder="状态"
              :options="['pending', 'sent', 'running', 'success', 'failed', 'lost', 'expired'].map((s) => ({ label: s, value: s }))"
              @update:value="page = 1; loadRecords()" />
            <n-select v-model:value="typeFilter" size="small" style="width:140px" clearable placeholder="类型"
              :options="TYPE_OPTIONS.map((t) => ({ label: t, value: t }))"
              @update:value="page = 1; loadRecords()" />
            <n-select v-model:value="rangeFilter" size="small" style="width:120px" :options="RANGE_OPTIONS"
              @update:value="page = 1; loadRecords()" />
          </n-space>
          <n-data-table :columns="recordColumns" :data="commands" :loading="loading" :bordered="false" size="small" />
          <div style="display:flex; justify-content:flex-end; margin-top:14px" v-if="total > pageSize">
            <n-pagination v-model:page="page" :page-size="pageSize" :item-count="total" @update:page="loadRecords" />
          </div>
        </n-card>
      </n-tab-pane>
    </n-tabs>

    <!-- 二次确认：目标节点数 + 命令全文（docs/06 §4.2 交互规范） -->
    <n-modal v-model:show="showConfirm" preset="dialog" type="warning" title="确认执行远程命令"
      positive-text="执行" negative-text="取消" @positive-click="sendExec">
      <n-descriptions :column="1" size="small" style="margin-top:8px">
        <n-descriptions-item label="目标节点（{{ execNodes.length }}）">
          <span style="font-weight:600">{{ execNodes.map((id) => nodeName(id)).join('、') }}</span>
        </n-descriptions-item>
        <n-descriptions-item label="命令">
          <span class="mono" style="color:#ffb84d; white-space:pre-wrap">{{ execCmd }}</span>
        </n-descriptions-item>
        <n-descriptions-item label="超时">{{ execTimeout }} 秒（每节点独立计时）</n-descriptions-item>
        <n-descriptions-item label="说明">每节点一条独立指令、独立审计；离线节点自动跳过</n-descriptions-item>
      </n-descriptions>
    </n-modal>

    <!-- 指令详情抽屉（共享组件）：输出 + config.apply 阶段时间线 -->
    <CommandDetailDrawer v-model:show="showDetail" :command-id="detailId" />
  </div>
</template>

<style scoped>
.hist-row {
  padding: 6px 10px;
  font-size: 12px;
  cursor: pointer;
  border-radius: 6px;
  word-break: break-all;
}
.hist-row:hover {
  background: var(--bg-3, #1b1f25);
}
.batch-row {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 6px 4px;
  border-bottom: 1px solid var(--line, #23272e);
  font-size: 12.5px;
}
.batch-row:last-child {
  border-bottom: none;
}
.batch-out {
  flex: 1;
  margin: 0;
  font-size: 11.5px;
  line-height: 1.45;
  max-height: 52px;
  overflow: hidden;
  white-space: pre;
  opacity: 0.8;
}
.cmp-cell {
  border: 1px solid var(--line, #23272e);
  border-radius: 10px;
  overflow: hidden;
}
.cmp-head {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 6px 10px;
  background: var(--bg-2, #15181d);
  font-size: 12.5px;
}
.cmp-out {
  margin: 0;
  padding: 8px 10px;
  font-size: 11.5px;
  line-height: 1.5;
  max-height: 220px;
  overflow: auto;
  white-space: pre-wrap;
  word-break: break-all;
}
</style>
