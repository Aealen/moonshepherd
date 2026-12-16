<script setup lang="ts">
// 指标详情大图:Y 轴刻度 + 网格 + 面积折线 + hover 竖线读数 + 窗口统计摘要。
// viewBox 等比缩放(文字不变形),视觉对齐 NetSeriesCard。
import { computed, ref } from 'vue'

const props = withDefaults(defineProps<{
  points: { ts: number; v: number }[]
  color?: string
  format?: (v: number) => string
}>(), {
  color: '#eef1f5',
  format: (v: number) => `${Math.round(v)}`,
})

const W = 960
const H = 330
const PAD = { l: 64, r: 16, t: 16, b: 30 }
const plotW = W - PAD.l - PAD.r
const plotH = H - PAD.t - PAD.b

const yDomain = computed(() => {
  const pts = props.points
  if (!pts?.length) return { lo: 0, hi: 1 }
  let lo = Infinity, hi = -Infinity
  for (const p of pts) {
    if (p.v < lo) lo = p.v
    if (p.v > hi) hi = p.v
  }
  const span = hi - lo
  const pad = span > 0 ? span * 0.08 : Math.max(1, Math.abs(hi) * 0.05)
  return { lo: lo - pad, hi: hi + pad }
})

const yTicks = computed(() => {
  const { lo, hi } = yDomain.value
  return [1, 0.75, 0.5, 0.25, 0].map((f) => ({
    y: PAD.t + (1 - f) * plotH,
    label: props.format(lo + (hi - lo) * f),
  }))
})

const tRange = computed(() => {
  const pts = props.points ?? []
  if (!pts.length) return { t0: 0, t1: 1 }
  return { t0: pts[0].ts, t1: pts[pts.length - 1].ts }
})

const xOf = (ts: number) => PAD.l + ((ts - tRange.value.t0) / Math.max(1, tRange.value.t1 - tRange.value.t0)) * plotW
const yOf = (v: number) => PAD.t + (1 - (v - yDomain.value.lo) / Math.max(1e-9, yDomain.value.hi - yDomain.value.lo)) * plotH

const linePath = computed(() => {
  const pts = props.points ?? []
  if (pts.length < 2) return ''
  return pts.map((p, i) => `${i ? 'L' : 'M'}${xOf(p.ts).toFixed(1)} ${yOf(p.v).toFixed(1)}`).join(' ')
})
const areaPath = computed(() => {
  if (!linePath.value) return ''
  const pts = props.points
  const y0 = (PAD.t + plotH).toFixed(1)
  return `${linePath.value} L${xOf(pts[pts.length - 1].ts).toFixed(1)} ${y0} L${xOf(pts[0].ts).toFixed(1)} ${y0} Z`
})

const xTicks = computed(() => {
  const pts = props.points ?? []
  if (!pts.length) return []
  const { t0, t1 } = tRange.value
  return [0, 0.5, 1].map((f) => {
    const x = PAD.l + f * plotW
    return { x, label: fmtTs(t0 + (t1 - t0) * f), anchor: f === 0 ? 'start' : f === 1 ? 'end' : 'middle' }
  })
})

// 窗口统计摘要
const stats = computed(() => {
  const pts = props.points ?? []
  if (!pts.length) return null
  let lo = Infinity, hi = -Infinity, sum = 0
  for (const p of pts) {
    if (p.v < lo) lo = p.v
    if (p.v > hi) hi = p.v
    sum += p.v
  }
  return { hi, lo, avg: sum / pts.length }
})

const hover = ref<{ x: number; p: { ts: number; v: number } } | null>(null)

function onMove(e: MouseEvent) {
  const pts = props.points ?? []
  if (pts.length < 2) return
  const svg = e.currentTarget as SVGSVGElement
  const r = svg.getBoundingClientRect()
  const vx = ((e.clientX - r.left) / r.width) * W
  if (vx < PAD.l || vx > PAD.l + plotW) { hover.value = null; return }
  // 时间反解 + 最近点
  const ts = tRange.value.t0 + ((vx - PAD.l) / plotW) * (tRange.value.t1 - tRange.value.t0)
  let best = pts[0]
  for (const p of pts) if (Math.abs(p.ts - ts) < Math.abs(best.ts - ts)) best = p
  hover.value = { x: xOf(best.ts), p: best }
}

function fmtTs(ts: number) {
  const d = new Date(ts * 1000)
  const p = (n: number) => String(n).padStart(2, '0')
  return `${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`
}
const hasData = computed(() => (props.points?.length ?? 0) >= 2)
</script>

<template>
  <div>
    <div v-if="stats" class="mcd-stats">
      <span>最高 <b :style="{ color: color }">{{ format(stats.hi) }}</b></span>
      <span>平均 <b>{{ format(stats.avg) }}</b></span>
      <span>最低 <b>{{ format(stats.lo) }}</b></span>
    </div>
    <svg :viewBox="`0 0 ${W} ${H}`" class="mcd-svg" @mousemove="onMove" @mouseleave="hover = null">
      <defs>
        <linearGradient id="mcd-area" x1="0" y1="0" x2="0" y2="1">
          <stop offset="0" :stop-color="color" stop-opacity="0.14" />
          <stop offset="1" :stop-color="color" stop-opacity="0.02" />
        </linearGradient>
      </defs>

      <g v-for="t in yTicks" :key="t.y">
        <line :x1="PAD.l" :x2="PAD.l + plotW" :y1="t.y" :y2="t.y" stroke="#23272e" stroke-dasharray="3 5" vector-effect="non-scaling-stroke" />
        <text :x="PAD.l - 10" :y="t.y + 3.5" text-anchor="end" class="mcd-axis">{{ t.label }}</text>
      </g>
      <g v-for="(t, i) in xTicks" :key="'x' + i">
        <text :x="t.x" :y="H - 8" :text-anchor="t.anchor" class="mcd-axis">{{ t.label }}</text>
      </g>

      <template v-if="hasData">
        <path :d="areaPath" fill="url(#mcd-area)" />
        <path :d="linePath" fill="none" :stroke="color" stroke-width="1.8" stroke-linejoin="round" vector-effect="non-scaling-stroke" />
        <g v-if="hover">
          <line :x1="hover.x" :x2="hover.x" :y1="PAD.t" :y2="PAD.t + plotH" stroke="#3a3f47" vector-effect="non-scaling-stroke" />
          <circle :cx="hover.x" :cy="yOf(hover.p.v)" r="3" :fill="color" />
          <g :transform="`translate(${hover.x > PAD.l + plotW / 2 ? hover.x - 150 : hover.x + 10}, ${PAD.t + 6})`">
            <rect width="140" height="44" rx="8" fill="#1b1f25" stroke="#3a3f47" />
            <text x="10" y="17" class="mcd-tip-strong">{{ fmtTs(hover.p.ts) }}</text>
            <text x="10" y="35" class="mcd-tip">{{ format(hover.p.v) }}</text>
          </g>
        </g>
      </template>
      <text v-else x="480" y="160" text-anchor="middle" class="mcd-axis" style="fill:#676e7a">该时间段暂无采样数据</text>
    </svg>
  </div>
</template>

<style scoped>
.mcd-stats {
  display: flex;
  gap: 24px;
  font-size: 12.5px;
  color: var(--text-2, #a4abb8);
  margin-bottom: 6px;
}
.mcd-stats b {
  color: var(--text-1, #eef1f5);
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}
.mcd-svg {
  display: block;
  width: 100%;
  height: auto;
  cursor: crosshair;
}
.mcd-axis {
  font-size: 11px;
  fill: var(--text-2, #a4abb8);
  font-family: "JetBrains Mono", Consolas, monospace;
}
.mcd-tip {
  font-size: 12px;
  fill: var(--text-1, #eef1f5);
  font-family: "JetBrains Mono", Consolas, monospace;
}
.mcd-tip-strong {
  font-size: 11px;
  fill: var(--text-2, #a4abb8);
  font-family: "JetBrains Mono", Consolas, monospace;
}
</style>
