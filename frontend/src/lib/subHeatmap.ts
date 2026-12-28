import { clamp } from './format.ts'
import { subAlignmentOf, subDelayOf, subGainOf, subModelOf, subModeMixOf, subPolarityOf, subReflectionMixOf } from './subArray.ts'
import type { SubParamsLike, SubSpeakerState } from './subArray.ts'

export const HEATMAP_DB_MIN = -60
export const HEATMAP_DB_MAX = 24
export const HEATMAP_HZ_MIN = 20
export const HEATMAP_HZ_MAX = 150
export const HEATMAP_DEFAULT_HZ = 63
export const HEATMAP_DEBOUNCE_MS = 120

export interface HeatmapProjectLike {
  venue: {
    preset: string
    speakers?: Array<{ x: number; y: number; z: number }>
    subs: SubSpeakerState[]
  }
  listener: {
    x?: number
    y?: number
    z: number
  }
  sub: SubParamsLike
  reverb?: {
    ceilingHeightM?: number
    wallMaterial?: string
    audienceDensity?: number
    decayScale?: number
  }
  spatial?: {
    distanceRolloff?: number
  }
}

export function parseHeatmapHz(raw: string | null | undefined): number {
  if (raw === null || raw === undefined || raw.trim() === '') return HEATMAP_DEFAULT_HZ
  const n = Number(raw)
  return Number.isFinite(n) ? clamp(Math.round(n), HEATMAP_HZ_MIN, HEATMAP_HZ_MAX) : HEATMAP_DEFAULT_HZ
}

export interface ColorStop {
  t: number
  r: number
  g: number
  b: number
}

/** 低(青)〜中(シアン/緑)〜高(黄/橙/赤)の滑らかなカラースケール(-60 dB 〜 +24 dB) */
export const HEATMAP_COLOR_STOPS: readonly ColorStop[] = [
  { t: 0.0, r: 18, g: 38, b: 120 },
  { t: 0.3, r: 28, g: 92, b: 200 },
  { t: 0.5, r: 36, g: 172, b: 210 },
  { t: 0.64, r: 78, g: 208, b: 146 },
  { t: 0.76, r: 242, g: 208, b: 72 },
  { t: 0.88, r: 242, g: 122, b: 46 },
  { t: 1.0, r: 218, g: 48, b: 56 },
]

export function normalizeRangeDb(db: number, minDb: number, maxDb: number): number {
  if (!Number.isFinite(db) || maxDb <= minDb) return 0
  return clamp((db - minDb) / (maxDb - minDb), 0, 1)
}

export function normalizeHeatmapDb(db: number): number {
  return normalizeRangeDb(db, HEATMAP_DB_MIN, HEATMAP_DB_MAX)
}

export function colorFromStops(
  db: number,
  minDb: number,
  maxDb: number,
  stops: readonly ColorStop[],
  alpha = 175,
): [number, number, number, number] {
  const t = normalizeRangeDb(db, minDb, maxDb)
  for (let i = 0; i < stops.length - 1; i++) {
    const a = stops[i]
    const b = stops[i + 1]
    if (t <= b.t) {
      const span = b.t - a.t
      const f = span > 0 ? (t - a.t) / span : 0
      return [
        Math.round(a.r + (b.r - a.r) * f),
        Math.round(a.g + (b.g - a.g) * f),
        Math.round(a.b + (b.b - a.b) * f),
        clamp(Math.round(alpha), 0, 255),
      ]
    }
  }
  const last = stops[stops.length - 1]
  return [last.r, last.g, last.b, clamp(Math.round(alpha), 0, 255)]
}

export function heatmapColor(db: number, alpha = 175): [number, number, number, number] {
  return colorFromStops(db, HEATMAP_DB_MIN, HEATMAP_DB_MAX, HEATMAP_COLOR_STOPS, alpha)
}

export function cssGradientFromStops(stops: readonly ColorStop[]): string {
  const parts = stops.map(
    (s) => `rgb(${s.r}, ${s.g}, ${s.b}) ${(s.t * 100).toFixed(1)}%`,
  )
  return `linear-gradient(90deg, ${parts.join(', ')})`
}

export function heatmapCssGradient(): string {
  return cssGradientFromStops(HEATMAP_COLOR_STOPS)
}

export function heatmapZeroPercent(): number {
  return normalizeHeatmapDb(0) * 100
}

/** 会場のアスペクト比を保ったまま格子サイズを決める(両端含む)。 */
export function heatmapGridSize(widthM: number, depthM: number, maxSide = 44): { cols: number; rows: number } {
  const w = Number.isFinite(widthM) && widthM > 0 ? widthM : 10
  const d = Number.isFinite(depthM) && depthM > 0 ? depthM : 10
  const hi = Math.max(16, Math.round(maxSide))
  const lo = 16
  if (w >= d) {
    const cols = hi
    const rows = clamp(Math.round((hi * d) / w), lo, hi)
    return { cols, rows }
  }
  const rows = hi
  const cols = clamp(Math.round((hi * w) / d), lo, hi)
  return { cols, rows }
}

/**
 * 行優先 dB 配列(x=-幅/2..幅/2, y=0..奥行の両端含む)から、任意座標 (x, y) の値を双線形補間する。
 */
export function sampleGridDb(
  values: ArrayLike<number>,
  cols: number,
  rows: number,
  widthM: number,
  depthM: number,
  x: number,
  y: number,
  minDb: number,
  maxDb: number,
): number | null {
  if (
    !values ||
    cols < 1 ||
    rows < 1 ||
    values.length !== cols * rows ||
    !Number.isFinite(widthM) ||
    !Number.isFinite(depthM) ||
    widthM <= 0 ||
    depthM <= 0 ||
    !Number.isFinite(x) ||
    !Number.isFinite(y)
  ) {
    return null
  }
  const u = cols === 1 ? 0 : clamp((x + widthM / 2) / widthM, 0, 1) * (cols - 1)
  const v = rows === 1 ? 0 : clamp(y / depthM, 0, 1) * (rows - 1)
  const c0 = Math.floor(u)
  const r0 = Math.floor(v)
  const c1 = Math.min(c0 + 1, cols - 1)
  const r1 = Math.min(r0 + 1, rows - 1)
  const fc = u - c0
  const fr = v - r0

  const v00 = values[r0 * cols + c0]
  const v10 = values[r0 * cols + c1]
  const v01 = values[r1 * cols + c0]
  const v11 = values[r1 * cols + c1]
  if (!Number.isFinite(v00) || !Number.isFinite(v10) || !Number.isFinite(v01) || !Number.isFinite(v11)) {
    return null
  }
  const top = v00 + (v10 - v00) * fc
  const bot = v01 + (v11 - v01) * fc
  return clamp(top + (bot - top) * fr, minDb, maxDb)
}

export function sampleHeatmapDb(
  values: ArrayLike<number>,
  cols: number,
  rows: number,
  widthM: number,
  depthM: number,
  x: number,
  y: number,
): number | null {
  return sampleGridDb(values, cols, rows, widthM, depthM, x, y, HEATMAP_DB_MIN, HEATMAP_DB_MAX)
}

export function formatRelativeDb(db: number | null): string {
  if (db === null || !Number.isFinite(db)) return '-- dB'
  const rounded = Math.round(db * 10) / 10
  return `${rounded > 0 ? '+' : ''}${rounded.toFixed(1)} dB`
}

/**
 * 低音分布に影響する項目だけからキーを作る(Go internal/venue/sub.go の SubHeatmap / SubModelParamsFor と一致)。
 * - enabled=off やサブ0台時は結果が一律 -60dB のため、状態変化を検出できるよう enabled と台数を含める。
 * - FOH 整合は固定基準点 (0, depth/2, 1.2) を使うため listener.x / listener.y は不要。
 * - FOH 整合が有効なとき(!physical || alignment !== 'manual')はメインPA位置を含める。
 * - 物理モデル時のみ反射・定在波・部屋寸法/材質・観客密度・decayScale・各台補正を含める。
 */
export function buildHeatmapKey(
  p: HeatmapProjectLike,
  hz: number,
  widthM: number,
  depthM: number,
  cols: number,
  rows: number,
): string {
  const enabled = p.sub?.enabled === 'on'
  const clampedHz = clamp(Math.round(hz), HEATMAP_HZ_MIN, HEATMAP_HZ_MAX)
  if (!enabled || p.venue.subs.length === 0) {
    return JSON.stringify([enabled, clampedHz, cols, rows, widthM, depthM, p.venue.preset, p.venue.subs.length])
  }
  const model = subModelOf(p.sub)
  const alignment = subAlignmentOf(p.sub)
  const physical = model === 'physical'
  const usesFoh = !physical || alignment !== 'manual'
  return JSON.stringify([
    enabled,
    clampedHz,
    cols,
    rows,
    widthM,
    depthM,
    p.venue.preset,
    p.listener.z,
    model,
    alignment,
    usesFoh ? (p.venue.speakers?.map((s) => [s.x, s.y, s.z]) ?? []) : null,
    physical ? subReflectionMixOf(p.sub) : 0,
    physical ? subModeMixOf(p.sub) : 0,
    physical ? (p.reverb?.ceilingHeightM ?? 0) : 0,
    physical ? (p.reverb?.wallMaterial ?? '') : '',
    physical ? clamp(p.reverb?.audienceDensity ?? 0, 0, 1) : 0,
    physical ? Math.max(p.reverb?.decayScale ?? 0, 0.05) : 0,
    p.spatial?.distanceRolloff ?? 1,
    p.venue.subs.map((s) => [
      s.id,
      s.x,
      s.y,
      s.z,
      physical ? subDelayOf(s) : 0,
      physical ? subPolarityOf(s) : 'normal',
      physical ? subGainOf(s) : 0,
    ]),
  ])
}

export interface HeatmapVenueShape {
  presetId: string
  widthM: number
  depthM: number
}

export interface HeatmapSnapshot {
  key: string
  presetId: string
  values: number[]
  cols: number
  rows: number
  widthM: number
  depthM: number
  url: string
}

export function isSameHeatmapVenue(
  snap: Pick<HeatmapSnapshot, 'presetId' | 'widthM' | 'depthM'> | null | undefined,
  venue: HeatmapVenueShape | null | undefined,
): boolean {
  if (!snap || !venue) return false
  return snap.presetId === venue.presetId && snap.widthM === venue.widthM && snap.depthM === venue.depthM
}

/**
 * 描画用の分布と数値表示用の最新分布を分離する。
 * - 無効化・利用不可・エラー時はどちらも消去する。
 * - 同じ会場形状のときのみ更新前の分布を薄く残し(stale=true)、数値表示用(fresh)は null にする。
 * - 会場形状が異なる場合は旧分布を保持せず消去する。
 */
export function resolveHeatmapDisplay<T extends HeatmapSnapshot>(
  data: T | null,
  opts: {
    enabled: boolean
    unavailableReason: string
    error: string
    currentKey: string
    venue: HeatmapVenueShape | null | undefined
  },
): {
  visible: T | null
  fresh: T | null
  stale: boolean
} {
  if (!opts.enabled || opts.unavailableReason || opts.error || !opts.currentKey || !data) {
    return { visible: null, fresh: null, stale: false }
  }
  if (!isSameHeatmapVenue(data, opts.venue)) {
    return { visible: null, fresh: null, stale: false }
  }
  const isFresh = data.key === opts.currentKey
  return {
    visible: data,
    fresh: isFresh ? data : null,
    stale: !isFresh,
  }
}

export interface TimerScheduler {
  set(fn: () => void, ms: number): ReturnType<typeof setTimeout>
  clear(id: ReturnType<typeof setTimeout>): void
}

const defaultScheduler: TimerScheduler = {
  set: (fn, ms) => setTimeout(fn, ms),
  clear: (id) => clearTimeout(id),
}

export interface DebouncedLatestController<TArgs, TResult> {
  schedule(args: TArgs): void
  cancel(): void
  readonly activeSeq: number
  readonly pending: boolean
}

/**
 * デバウンス付き「最新のみ採用」コントローラー。
 * - OFF(cancel)時は予約中の呼び出しを取り消し、進行中の結果も破棄する。
 * - 連続した変更は1回にまとめ、古い呼び出しの結果は無視する。
 */
export function createDebouncedLatest<TArgs, TResult>(
  delayMs: number,
  run: (args: TArgs) => Promise<TResult>,
  handlers: {
    onStart?: () => void
    onResult: (result: TResult, args: TArgs) => void
    onError?: (err: unknown, args: TArgs) => void
  },
  scheduler: TimerScheduler = defaultScheduler,
): DebouncedLatestController<TArgs, TResult> {
  let timer: ReturnType<typeof setTimeout> | null = null
  let seq = 0

  function cancel() {
    seq++
    if (timer !== null) {
      scheduler.clear(timer)
      timer = null
    }
  }

  function schedule(args: TArgs) {
    cancel()
    const mine = seq
    timer = scheduler.set(() => {
      timer = null
      if (mine !== seq) return
      handlers.onStart?.()
      Promise.resolve()
        .then(() => run(args))
        .then(
          (result) => {
            if (mine !== seq) return
            handlers.onResult(result, args)
          },
          (err) => {
            if (mine !== seq) return
            handlers.onError?.(err, args)
          },
        )
    }, delayMs)
  }

  return {
    schedule,
    cancel,
    get activeSeq() {
      return seq
    },
    get pending() {
      return timer !== null
    },
  }
}
