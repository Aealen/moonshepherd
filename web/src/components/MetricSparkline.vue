<script lang="ts">
// 模块级渐变 id 自增,避免同页多实例串色
let gidSeq = 0
</script>

<script setup lang="ts">
// 资源趋势迷你折线图(SVG 手写,无图表库依赖)。
// viewBox 0 0 100 100 + preserveAspectRatio="none" 做响应式;
// 线宽用 vector-effect 保持不随拉伸变形;点/竖线/气泡用 HTML 叠加(非均匀缩放下 SVG circle 会变椭圆)。
// 视觉对齐 NetSeriesCard(气泡底 #1b1f25、mono 读数、卡片底描边)。
import { computed, ref } from 'vue'

const props = withDefaults(defineProps<{
  points: { ts: number; v: number }[]
  color?: string
  height?: number
  format?: (v: number) => string
}>(), {
  color: '#5b8cff',
  height: 64,
  format: (v: number) => `${Math.round(v)}%`,
})

const gid = `spark-g${++gidSeq}`

const PAD = 0.12 // y 向留白比例,防止折线顶到边

const geo = computed(() => {
  const pts = props.points
  if (!pts || pts.length === 0) return null
  let minV = Infinity, maxV = -Infinity
  let minT = Infinity, maxT = -Infinity
  for (const p of pts) {
    if (p.v < minV) minV = p.v
    if (p.v > maxV) maxV = p.v
    if (p.ts < minT) minT = p.ts
    if (p.ts > maxT) maxT = p.ts
  }
  const span = maxV - minV
  const pad = span > 0 ? span * PAD : Math.max(1, Math.abs(maxV) * 0.02, 1)
  const lo = minV - pad
  const hi = maxV + pad
  const tRange = Math.max(1, maxT - minT)
  const x = (ts: number) => ((ts - minT) / tRange) * 100
  const y = (v: number) => 100 - ((v - lo) / (hi - lo)) * 100
  const linePts = pts.map((p) => `${x(p.ts).toFixed(2)},${y(p.v).toFixed(2)}`)
  const linePath = `M${linePts.join(' L')}`
  const areaPath = `${linePath} L100,100 L0,100 Z`
  const last = pts[pts.length - 1]
  return {
    linePath, areaPath,
    lastX: x(last.ts), lastY: y(last.v),
    xs: pts.map((p) => x(p.ts)),
    ys: pts.map((p) => y(p.v)),
    ts: pts.map((p) => p.ts),
    vs: pts.map((p) => p.v),
  }
})

// hover 态:最近点索引 + HTML 叠加元素定位(百分比)
const hoverIdx = ref(-1)
const hoverX = computed(() => (hoverIdx.value >= 0 ? geo.value!.xs[hoverIdx.value] : 0))
const hoverY = computed(() => (hoverIdx.value >= 0 ? geo.value!.ys[hoverIdx.value] : 0))

function onMove(ev: PointerEvent) {
  const g = geo.value
  if (!g) return
  const rect = (ev.currentTarget as HTMLElement).getBoundingClientRect()
  const px = ((ev.clientX - rect.left) / rect.width) * 100
  let best = 0, bestD = Infinity
  for (let i = 0; i < g.xs.length; i++) {
    const d = Math.abs(g.xs[i] - px)
    if (d < bestD) { bestD = d; best = i }
  }
  hoverIdx.value = best
}
function onLeave() { hoverIdx.value = -1 }

const tipStyle = computed(() => {
  if (hoverIdx.value < 0) return {}
  const flip = hoverX.value > 55 // 右半区气泡朝左弹,防溢出
  return {
    left: `${hoverX.value}%`,
    transform: flip ? 'translateX(calc(-100% - 8px))' : 'translateX(8px)',
    top: 0,
  }
})

function fmtTs(ts: number) {
  const d = new Date(ts * 1000)
  const p = (n: number) => String(n).padStart(2, '0')
  return `${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`
}
</script>

<template>
  <div class="spark-wrap" :style="{ height: height + 'px' }">
    <svg v-if="geo" class="spark-svg" viewBox="0 0 100 100" preserveAspectRatio="none"
      @pointermove="onMove" @pointerleave="onLeave">
      <defs>
        <linearGradient :id="gid" x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" :stop-color="color" stop-opacity="0.30" />
          <stop offset="100%" :stop-color="color" stop-opacity="0.02" />
        </linearGradient>
      </defs>
      <path :d="geo.areaPath" :fill="`url(#${gid})`" />
      <path :d="geo.linePath" fill="none" :stroke="color" stroke-width="1.5"
        stroke-linejoin="round" stroke-linecap="round" vector-effect="non-scaling-stroke" />
    </svg>
    <div v-else class="spark-empty">暂无历史数据</div>

    <!-- hover 竖线 + 点 + 气泡(HTML 叠加) -->
    <template v-if="geo && hoverIdx >= 0">
      <div class="spark-vline" :style="{ left: hoverX + '%' }" />
      <div class="spark-dot" :style="{ left: hoverX + '%', top: hoverY + '%' }" />
      <div class="spark-tip" :style="tipStyle">
        <div class="spark-tip-v">{{ format(geo.vs[hoverIdx]) }}</div>
        <div class="spark-tip-t">{{ fmtTs(geo.ts[hoverIdx]) }}</div>
      </div>
    </template>
  </div>
</template>

<style scoped>
.spark-wrap {
  position: relative;
  width: 100%;
}
.spark-svg {
  display: block;
  width: 100%;
  height: 100%;
  cursor: crosshair;
}
.spark-empty {
  display: flex;
  align-items: center;
  justify-content: center;
  height: 100%;
  font-size: 12px;
  opacity: 0.45;
}
.spark-vline {
  position: absolute;
  top: 0;
  bottom: 0;
  width: 1px;
  background: currentColor;
  opacity: 0.25;
  pointer-events: none;
}
.spark-dot {
  position: absolute;
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: currentColor;
  border: 2px solid var(--bg-2, #15181d);
  transform: translate(-50%, -50%);
  pointer-events: none;
  box-sizing: content-box;
}
.spark-tip {
  position: absolute;
  pointer-events: none;
  background: #1b1f25;
  border: 1px solid #3a3f47;
  color: var(--text-2, #a4abb8);
  border-radius: 8px;
  padding: 5px 9px;
  font-size: 11.5px;
  line-height: 1.5;
  white-space: nowrap;
  z-index: 5;
  font-family: "JetBrains Mono", Consolas, monospace;
  box-shadow: 0 2px 10px rgba(0, 0, 0, 0.4);
}
.spark-tip-v {
  color: var(--text-1, #eef1f5);
  font-weight: 600;
}
.spark-tip-t {
  opacity: 0.75;
  font-size: 11px;
}
</style>
