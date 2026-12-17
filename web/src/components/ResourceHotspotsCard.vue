<script setup lang="ts">
// 牧群资源热点:按节点横向条形对比 CPU/内存/磁盘(取最高挂载点),点击行进入节点详情。
// 数据源 /metrics/latest(每节点最新快照,复用告警侧查询);心跳事件节流刷新 + 60s 兜底。
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { NCard, NRadioButton, NRadioGroup, NEmpty } from 'naive-ui'
import { api, type Page, type Node } from '../api'
import { onEvent } from '../api/ws'

type DiskPt = { path: string; pct: number }
type NodeLatest = { node_id: string; ts: number; cpu: number; mem_pct: number; disks: DiskPt[]; load1: number }

const router = useRouter()
const metric = ref<'cpu' | 'mem' | 'disk'>('cpu')
const latest = ref<NodeLatest[]>([])
const names = ref<Record<string, string>>({})
const loading = ref(true)
let timer: ReturnType<typeof setInterval> | undefined
let throttleAt = 0
let off: (() => void) | null = null

async function load() {
  try {
    const [d, nd] = await Promise.all([
      api.get<{ data: NodeLatest[] }>('/metrics/latest'),
      api.get<Page<Node>>('/nodes?page_size=100'),
    ])
    latest.value = d.data ?? []
    names.value = Object.fromEntries((nd.data ?? []).map((n) => [n.id, n.name]))
  } catch { /* 非关键路径静默 */ }
  finally { loading.value = false }
}

type Row = { id: string; name: string; v: number; sub: string }
const rows = computed<Row[]>(() =>
  latest.value.map((n) => {
    let v = n.cpu
    let sub = ''
    if (metric.value === 'mem') {
      v = n.mem_pct
    } else if (metric.value === 'disk') {
      const top = [...(n.disks ?? [])].sort((a, b) => b.pct - a.pct)[0]
      v = top?.pct ?? 0
      sub = top?.path ?? ''
    }
    return { id: n.node_id, name: names.value[n.node_id] ?? n.node_id, v, sub }
  }).sort((a, b) => b.v - a.v))

function barColor(v: number): string {
  if (v > 90) return '#ef9d93'
  if (v > 75) return '#e3c47f'
  return '#a9b1bd'
}

onMounted(() => {
  load()
  timer = setInterval(load, 60000)
  off = onEvent((ev) => {
    if (ev.topic !== 'node.snapshot') return
    const t = Date.now()
    if (t - throttleAt < 15000) return
    throttleAt = t
    load()
  })
})
onUnmounted(() => { off?.(); if (timer) clearInterval(timer) })
</script>

<template>
  <n-card size="small" class="hot-card">
    <template #header>
      <div class="hot-head">
        <span class="hot-title">牧群资源热点</span>
        <span class="muted hot-sub">各节点最新快照 · 点击行进入详情</span>
        <n-radio-group v-model:value="metric" size="small" style="margin-left:auto">
          <n-radio-button value="cpu">CPU</n-radio-button>
          <n-radio-button value="mem">内存</n-radio-button>
          <n-radio-button value="disk">磁盘</n-radio-button>
        </n-radio-group>
      </div>
    </template>
    <div v-if="rows.length" class="hot-body">
      <div v-for="r in rows" :key="r.id" class="hot-row" @click="router.push(`/nodes/${r.id}`)">
        <span class="hot-name" :title="r.name">{{ r.name }}</span>
        <div class="hot-track">
          <div class="hot-bar" :style="{ width: Math.min(100, r.v) + '%', background: barColor(r.v) }" />
        </div>
        <span class="hot-val mono">{{ r.v.toFixed(1) }}%<span v-if="metric === 'disk' && r.sub" class="muted"> {{ r.sub }}</span></span>
      </div>
    </div>
    <n-empty v-else :description="loading ? '加载中…' : '暂无节点快照 —— 节点接入后自动出现'" style="padding:24px 0" />
  </n-card>
</template>

<style scoped>
.hot-card { margin-bottom: 14px; }
.hot-head { display: flex; align-items: center; gap: 14px; }
.hot-title { font-weight: 600; font-size: 14px; }
.hot-sub { font-size: 12px; }
.hot-body { display: flex; flex-direction: column; gap: 2px; }
.hot-row {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 5px 8px;
  border-radius: 8px;
  cursor: pointer;
  transition: background 0.15s ease;
}
.hot-row:hover { background: var(--bg-2, #15181d); }
.hot-name {
  width: 200px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 13px;
  color: var(--text-1, #eef1f5);
  flex-shrink: 0;
}
.hot-track {
  flex: 1;
  height: 10px;
  background: var(--bg-2, #15181d);
  border-radius: 5px;
  overflow: hidden;
}
.hot-bar {
  height: 100%;
  border-radius: 5px;
  transition: width 0.4s ease;
}
.hot-val {
  width: 130px;
  text-align: right;
  font-size: 12px;
  color: var(--text-2, #a4abb8);
  flex-shrink: 0;
}
</style>
