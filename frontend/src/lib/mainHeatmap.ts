import {
  colorFromStops,
  cssGradientFromStops,
  normalizeRangeDb,
  sampleGridDb,
  type ColorStop,
} from './subHeatmap.ts'
import { FILL_KINDS, fillKindOf, isFillAudible, isMainAudible, sanitizeVenueSolo, type FillKind } from './fills.ts'
import type { render } from '../../wailsjs/go/models'

export type HeatmapMode = 'off' | 'sub' | 'main'
export type MainSignal = 'uncorrelated' | 'identical'
export type MainMetric = 'level' | 'interference' | 'diff'

export const HEATMAP_MODE_KEY = 'tottemolive.heatmapMode'
export const MAIN_HEATMAP_BANDS = [500, 1000, 2000, 4000, 8000] as const
export const MAIN_HEATMAP_DEFAULT_HZ = 1000

export const MAIN_LEVEL_DB_MIN = -24
export const MAIN_LEVEL_DB_MAX = 12
export const MAIN_INTERF_DB_MIN = -12
export const MAIN_INTERF_DB_MAX = 6
export const MAIN_DIFF_DB_MIN = -12
export const MAIN_DIFF_DB_MAX = 12

export const MAIN_HEATMAP_MAX_SIDE_DEFAULT = 45
export const MAIN_HEATMAP_MAX_SIDE_FRINGES = 97
export const MAIN_NO_INTERF_UNCORRELATED_NOTE =
  '左右別々の音では、左右1台ずつの構成に打ち消しは起きません。左右同じ音を選ぶと確認できます。'

export interface MainHeatmapSpeakerLike {
  id?: string
  x: number
  y: number
  z: number
  aimYawDeg?: number
  aimTiltDeg?: number
}

export interface MainHeatmapSpatialLike {
  distanceRolloff: number
  airAbsorption: number
  airCompensation: number
  airCompensationMaxDb: number
  paDirectivity: string
  paHorizDeg: number
  paVertDeg: number
  arrayElements: number
  arrayLengthM: number
  arraySplayDeg: number
  arrayCurve?: number
}

export interface MainHeatmapFillLike {
  id?: string
  kind?: string
  x: number
  y: number
  z: number
  aimYawDeg?: number
  aimTiltDeg?: number
  input?: string
  gainDb?: number
  delayMs?: number
  lowCutHz?: number
  horizDeg?: number
  vertDeg?: number
  muted?: boolean
}

export interface MainHeatmapProjectLike {
  venue: {
    preset: string
    speakers: readonly MainHeatmapSpeakerLike[]
    subs?: readonly unknown[]
    fills?: readonly MainHeatmapFillLike[]
    mainMuted?: boolean
    subMuted?: boolean
    solo?: string
  }
  sub?: {
    enabled?: string
    crossoverHz?: number
  }
  listener: {
    x?: number
    y?: number
    z: number
    yawDeg?: number
  }
  spatial: MainHeatmapSpatialLike
}

export interface MainHeatmapBaselineMeta {
  presetId: string
  resetSeq: number
  speakerCount: number
  fillCount?: number
}

export type MainTargetSelection =
  | { kind: 'all' }
  | { kind: 'main' }
  | { kind: 'fill' }
  | { kind: 'fillKind'; fillKind: FillKind }
  | { kind: 'speaker'; id: string }
  | { kind: 'fillSingle'; id: string }

export interface MainTargetOption {
  value: string
  label: string
  selection: MainTargetSelection
}

export interface MainTargetRequestFields {
  target: string
  speakerIndex: number
  fillIndex?: number
}

export interface MainDiffBaselineVenueLike {
  speakers: readonly { id: string }[]
  fills?: readonly { id: string; kind?: string; muted?: boolean }[]
  mainMuted?: boolean
  subMuted?: boolean
  solo?: string
}

export function isSameMainTargetSelection(a: MainTargetSelection, b: MainTargetSelection): boolean {
  if (a.kind !== b.kind) return false
  if (a.kind === 'speaker' && b.kind === 'speaker') return a.id === b.id
  if (a.kind === 'fillKind' && b.kind === 'fillKind') return a.fillKind === b.fillKind
  if (a.kind === 'fillSingle' && b.kind === 'fillSingle') return a.id === b.id
  return true
}

/**
 * ID ベースの対象選択を、指定プロジェクトの speakerIndex / fillIndex へ解決する。
 * 選んだ ID がそのプロジェクトに存在しない場合は null を返す(別の台同士の差を出さない)。
 */
export function resolveMainTargetRequestFields(
  sel: MainTargetSelection,
  speakers: readonly { id: string }[],
  fills?: readonly { id: string }[],
): MainTargetRequestFields | null {
  switch (sel.kind) {
    case 'all':
      return { target: '', speakerIndex: -1 }
    case 'main':
      return { target: 'main', speakerIndex: -1 }
    case 'fill':
      return { target: 'fill', speakerIndex: -1 }
    case 'fillKind':
      return { target: sel.fillKind, speakerIndex: -1 }
    case 'speaker': {
      const idx = speakers.findIndex((s) => s.id === sel.id)
      return idx >= 0 ? { target: '', speakerIndex: idx } : null
    }
    case 'fillSingle': {
      const idx = (fills ?? []).findIndex((f) => f.id === sel.id)
      return idx >= 0 ? { target: 'fill', speakerIndex: -1, fillIndex: idx } : null
    }
  }
}

export function formatMainTargetValue(sel: MainTargetSelection): string {
  switch (sel.kind) {
    case 'all':
      return 'all'
    case 'main':
      return 'main'
    case 'fill':
      return 'fill'
    case 'fillKind':
      return sel.fillKind
    case 'speaker':
      return `speaker:${sel.id}`
    case 'fillSingle':
      return `fill:${sel.id}`
  }
}

export function parseMainTargetValue(value: string): MainTargetSelection {
  if (value === 'all' || value === '-1') return { kind: 'all' }
  if (value === 'main') return { kind: 'main' }
  if (value === 'fill') return { kind: 'fill' }
  if (value === 'front' || value === 'side' || value === 'delay') return { kind: 'fillKind', fillKind: value }
  if (value.startsWith('speaker:')) {
    const id = value.slice('speaker:'.length)
    return id ? { kind: 'speaker', id } : { kind: 'all' }
  }
  if (value.startsWith('fill:')) {
    const id = value.slice('fill:'.length)
    return id ? { kind: 'fillSingle', id } : { kind: 'all' }
  }
  return { kind: 'all' }
}

/**
 * 分布の「対象」選択肢を作る。
 * フィルが無いときは「全台」+各メインスピーカーだけを返す。種類別の選択肢は、2種類以上置いたときだけ出す。
 * 値には番号でなく ID を使い、削除・並べ替えでも別の台を指さないようにする。
 */
export function buildMainTargetOptions(
  speakers: readonly { id: string }[],
  fills: readonly { id: string; kind?: string }[] | undefined,
): MainTargetOption[] {
  const fillList = fills ?? []
  if (fillList.length === 0) {
    return [
      { value: 'all', label: '全台', selection: { kind: 'all' } },
      ...speakers.map((s) => ({
        value: `speaker:${s.id}`,
        label: s.id,
        selection: { kind: 'speaker' as const, id: s.id },
      })),
    ]
  }
  const kinds = FILL_KINDS.filter((k) => fillList.some((f) => fillKindOf(f) === k.kind))
  return [
    { value: 'all', label: '全台+補助', selection: { kind: 'all' } },
    { value: 'main', label: 'メインだけ', selection: { kind: 'main' } },
    { value: 'fill', label: '補助だけ', selection: { kind: 'fill' } },
    ...(kinds.length > 1
      ? kinds.map((k) => ({
          value: k.kind,
          label: `${k.label}だけ`,
          selection: { kind: 'fillKind' as const, fillKind: k.kind },
        }))
      : []),
    ...speakers.map((s) => ({
      value: `speaker:${s.id}`,
      label: s.id,
      selection: { kind: 'speaker' as const, id: s.id },
    })),
    ...fillList.map((f) => ({
      value: `fill:${f.id}`,
      label: f.id,
      selection: { kind: 'fillSingle' as const, id: f.id },
    })),
  ]
}

/**
 * 現在のスピーカー・フィル一覧に対して選択を検証する。
 * 比較元に無い台も選べるようにするため、ここでは比較元の有無で全台へ戻さない。
 * 選んだ台が現在のプロジェクトから消えたときだけ全台へ戻す。
 */
export function sanitizeMainTarget(
  sel: MainTargetSelection,
  speakers: readonly { id: string }[],
  fills?: readonly { id: string; kind?: string }[],
): MainTargetSelection {
  const fillList = fills ?? []
  if (sel.kind === 'speaker') {
    return speakers.some((s) => s.id === sel.id) ? sel : { kind: 'all' }
  }
  if (fillList.length === 0 && (sel.kind === 'main' || sel.kind === 'fill' || sel.kind === 'fillSingle')) {
    return { kind: 'all' }
  }
  if (sel.kind === 'fillSingle') {
    return fillList.some((f) => f.id === sel.id) ? sel : { kind: 'all' }
  }
  if (sel.kind === 'fillKind') {
    // 選んだ種類が無くなったら全台へ、ほかの種類が無くなったら同じ範囲の「補助だけ」へ戻す
    if (!fillList.some((f) => fillKindOf(f) === sel.fillKind)) return { kind: 'all' }
    return fillList.some((f) => fillKindOf(f) !== sel.fillKind) ? sel : { kind: 'fill' }
  }
  return sel
}

/**
 * 現在の対象について「比較元との差」を無効にする短い理由を返す(有効なら空文字)。
 * - 単体のスピーカー/フィルが比較元に無い(ID不一致)場合は無効。
 * - 対象「補助だけ」(または種類別)で、比較元にフィルが0台または補助が1台も鳴らない場合は無効。
 */
export function getMainDiffDisabledReason(
  sel: MainTargetSelection,
  baselineVenue: MainDiffBaselineVenueLike | null | undefined,
): string {
  if (!baselineVenue) return ''
  const baseSpeakers = baselineVenue.speakers
  const baseFills = baselineVenue.fills ?? []
  if (sel.kind === 'speaker') {
    if (!baseSpeakers.some((s) => s.id === sel.id)) {
      return '比較元にこのスピーカーがありません'
    }
  } else if (sel.kind === 'fillSingle') {
    if (!baseFills.some((f) => f.id === sel.id)) {
      return '比較元にこの補助スピーカーがありません'
    }
  } else if (sel.kind === 'fill' || sel.kind === 'fillKind') {
    const targetFills = sel.kind === 'fill' ? baseFills : baseFills.filter((f) => fillKindOf(f) === sel.fillKind)
    if (targetFills.length === 0) {
      return sel.kind === 'fill'
        ? '比較元に補助スピーカーがありません'
        : `比較元に${FILL_KINDS.find((k) => k.kind === sel.fillKind)?.label}がありません`
    }
    const solo = sanitizeVenueSolo(baselineVenue.solo)
    if (!targetFills.some((f) => isFillAudible({ solo }, f))) {
      return '比較元で補助が鳴っていません'
    }
  }
  return ''
}

export function isSingleTargetSelection(sel: MainTargetSelection): boolean {
  return sel.kind === 'speaker' || sel.kind === 'fillSingle'
}

export function sanitizeMainMetricForTarget(
  metric: MainMetric,
  sel: MainTargetSelection,
  hasBaseline: boolean,
  diffDisabled = false,
): MainMetric {
  if (metric === 'interference' && isSingleTargetSelection(sel)) return 'level'
  if (metric === 'diff' && (!hasBaseline || diffDisabled)) return 'level'
  return metric
}

/** 届く大きさ(基準点比、-24..+12 dB)の逐次配色 */
export const MAIN_LEVEL_COLOR_STOPS: readonly ColorStop[] = [
  { t: 0.0, r: 18, g: 38, b: 120 },
  { t: 0.25, r: 28, g: 98, b: 204 },
  { t: 0.5, r: 42, g: 176, b: 202 },
  { t: 0.6666667, r: 88, g: 208, b: 142 }, // 0 dB
  { t: 0.82, r: 242, g: 206, b: 74 },
  { t: 0.92, r: 242, g: 122, b: 48 },
  { t: 1.0, r: 218, g: 48, b: 56 },
]

/** 打ち消し(-12..+6 dB)の発散配色。0 dB(t=12/18=2/3)を中立色にする。 */
export const MAIN_INTERF_COLOR_STOPS: readonly ColorStop[] = [
  { t: 0.0, r: 34, g: 92, b: 214 },
  { t: 0.35, r: 78, g: 148, b: 230 },
  { t: 12 / 18, r: 196, g: 202, b: 212 }, // 0 dB 中立
  { t: 0.84, r: 238, g: 148, b: 82 },
  { t: 1.0, r: 218, g: 64, b: 64 },
]

/** 配置比較の差分(-12..+12 dB)の発散配色。0 dB(t=0.5)を中立色にする。 */
export const MAIN_DIFF_COLOR_STOPS: readonly ColorStop[] = [
  { t: 0.0, r: 34, g: 92, b: 214 },
  { t: 0.25, r: 86, g: 152, b: 232 },
  { t: 0.5, r: 196, g: 202, b: 212 }, // 0 dB 中立
  { t: 0.75, r: 238, g: 148, b: 82 },
  { t: 1.0, r: 218, g: 64, b: 64 },
]

export function parseHeatmapMode(
  modeRaw: string | null | undefined,
  legacySubOnRaw: string | null | undefined,
): HeatmapMode {
  if (modeRaw === 'off' || modeRaw === 'sub' || modeRaw === 'main') return modeRaw
  return legacySubOnRaw === 'on' ? 'sub' : 'off'
}

export function formatBandLabel(hz: number): string {
  if (hz >= 1000 && hz % 1000 === 0) return `${hz / 1000}k`
  return `${Math.round(hz)}`
}

export function mainMetricRange(metric: MainMetric): { minDb: number; maxDb: number; stops: readonly ColorStop[] } {
  if (metric === 'interference') {
    return { minDb: MAIN_INTERF_DB_MIN, maxDb: MAIN_INTERF_DB_MAX, stops: MAIN_INTERF_COLOR_STOPS }
  }
  if (metric === 'diff') {
    return { minDb: MAIN_DIFF_DB_MIN, maxDb: MAIN_DIFF_DB_MAX, stops: MAIN_DIFF_COLOR_STOPS }
  }
  return { minDb: MAIN_LEVEL_DB_MIN, maxDb: MAIN_LEVEL_DB_MAX, stops: MAIN_LEVEL_COLOR_STOPS }
}

export function mainHeatmapColor(
  db: number,
  metric: MainMetric,
  alpha = 175,
): [number, number, number, number] {
  const { minDb, maxDb, stops } = mainMetricRange(metric)
  return colorFromStops(db, minDb, maxDb, stops, alpha)
}

export function mainHeatmapCssGradient(metric: MainMetric): string {
  return cssGradientFromStops(mainMetricRange(metric).stops)
}

export function mainHeatmapZeroPercent(metric: MainMetric): number {
  const { minDb, maxDb } = mainMetricRange(metric)
  return normalizeRangeDb(0, minDb, maxDb) * 100
}

export function sampleMainHeatmapDb(
  values: ArrayLike<number>,
  cols: number,
  rows: number,
  widthM: number,
  depthM: number,
  x: number,
  y: number,
  metric: MainMetric,
): number | null {
  const { minDb, maxDb } = mainMetricRange(metric)
  return sampleGridDb(values, cols, rows, widthM, depthM, x, y, minDb, maxDb)
}

/**
 * 対象スピーカー index を現在のスピーカー数(および比較元があればその台数)に収める。
 * 範囲外や存在しない場合は全台(-1)に戻す。
 */
export function sanitizeSpeakerIndex(
  index: number,
  currentCount: number,
  baselineCount?: number,
): number {
  if (!Number.isInteger(index) || index < 0) return -1
  if (index >= currentCount) return -1
  if (baselineCount !== undefined && index >= baselineCount) return -1
  return index
}

/**
 * 対象・比較元の有無に応じて表示指標を補正する。
 * - 「打ち消し」は全台(-1)のときだけ選べる。
 * - 「比較元との差」は比較元があるときだけ選べる。
 */
export function sanitizeMainMetric(
  metric: MainMetric,
  speakerIndex: number,
  hasBaseline: boolean,
): MainMetric {
  if (metric === 'interference' && speakerIndex !== -1) return 'level'
  if (metric === 'diff' && !hasBaseline) return 'level'
  return metric
}

/**
 * 会場プリセット変更や別プロジェクト読込・新規作成が起きたら比較元を破棄する。
 */
export function shouldDiscardBaseline(
  baseline: MainHeatmapBaselineMeta | null,
  currentPresetId: string,
  currentResetSeq: number,
): boolean {
  if (!baseline) return false
  return baseline.presetId !== currentPresetId || baseline.resetSeq !== currentResetSeq
}

export function mainHeatmapMaxSide(speakerIndex: number, signal: MainSignal): number {
  return speakerIndex === -1 && signal === 'identical'
    ? MAIN_HEATMAP_MAX_SIDE_FRINGES
    : MAIN_HEATMAP_MAX_SIDE_DEFAULT
}

function nearestOdd(n: number, minOdd: number, maxOdd: number): number {
  const odd = 2 * Math.round((n - 1) / 2) + 1
  return Math.min(maxOdd, Math.max(minOdd, odd))
}

/**
 * メインPA分布の格子サイズ(両辺とも奇数にして x=0 を格子に載せる)。
 * 全台(-1)かつ左右同じ音(identical)のときは長辺 97、それ以外は長辺 45。
 */
export function mainHeatmapGridSize(
  widthM: number,
  depthM: number,
  speakerIndex: number,
  signal: MainSignal,
): { cols: number; rows: number } {
  const w = Number.isFinite(widthM) && widthM > 0 ? widthM : 10
  const d = Number.isFinite(depthM) && depthM > 0 ? depthM : 10
  const hi = mainHeatmapMaxSide(speakerIndex, signal)
  const lo = 17
  if (w >= d) {
    const cols = hi
    const rows = nearestOdd((hi * d) / w, lo, hi)
    return { cols, rows }
  }
  const rows = hi
  const cols = nearestOdd((hi * w) / d, lo, hi)
  return { cols, rows }
}

/**
 * メインPA分布描画 canvas のサイズ(中央の縞がつぶれないよう両辺を奇数にし、格子に見合う解像度にする)。
 */
export function mainHeatmapCanvasSize(
  cols: number,
  rows: number,
  widthM: number,
  depthM: number,
): { cw: number; ch: number } {
  const maxPx = Math.max(129, Math.max(cols, rows) * 3)
  const w = Number.isFinite(widthM) && widthM > 0 ? widthM : 10
  const d = Number.isFinite(depthM) && depthM > 0 ? depthM : 10
  if (w >= d) {
    const cw = maxPx % 2 === 0 ? maxPx + 1 : maxPx
    const ch = Math.max(33, 2 * Math.round(((cw * d) / w - 1) / 2) + 1)
    return { cw, ch }
  }
  const ch = maxPx % 2 === 0 ? maxPx + 1 : maxPx
  const cw = Math.max(33, 2 * Math.round(((ch * w) / d - 1) / 2) + 1)
  return { cw, ch }
}

export function mainHeatmapGridSpacingM(
  widthM: number,
  depthM: number,
  cols: number,
  rows: number,
): number | null {
  if (
    !Number.isFinite(widthM) ||
    !Number.isFinite(depthM) ||
    widthM <= 0 ||
    depthM <= 0 ||
    cols < 2 ||
    rows < 2
  ) {
    return null
  }
  return Math.max(widthM / (cols - 1), depthM / (rows - 1))
}

export function mainFringeResolutionNote(
  speakerIndex: number,
  signal: MainSignal,
  widthM: number,
  depthM: number,
  cols: number,
  rows: number,
): string {
  if (speakerIndex !== -1 || signal !== 'identical') return ''
  const spacing = mainHeatmapGridSpacingM(widthM, depthM, cols, rows)
  if (spacing === null) return ''
  const x = spacing >= 1 ? spacing.toFixed(1) : spacing.toFixed(2)
  return `細かい縞は格子の間隔(約 ${x} m)より詳しくは表示できません。座席の値は座席の位置で計算しています。`
}

export function mainInterferenceNote(
  metric: MainMetric,
  signal: MainSignal,
  speakerIndex: number,
  speakerCount: number,
): string {
  if (metric !== 'interference' || signal !== 'uncorrelated' || speakerIndex !== -1) return ''
  return speakerCount <= 2 ? MAIN_NO_INTERF_UNCORRELATED_NOTE : ''
}

export function withListenerZ<T extends MainHeatmapProjectLike>(proj: T, z: number): T {
  return {
    ...proj,
    listener: {
      ...proj.listener,
      z,
    },
  }
}

export function withListenerPos<T extends MainHeatmapProjectLike>(
  proj: T,
  listener: { x?: number; y?: number; z: number },
): T {
  return {
    ...proj,
    listener: {
      ...proj.listener,
      x: listener.x,
      y: listener.y,
      z: listener.z,
    },
  }
}

function directivityKeyPart(s: MainHeatmapSpatialLike): unknown {
  const mode = s.paDirectivity
  if (!mode || mode === 'omni') return 'omni'
  if (mode === 'horn') return ['horn', s.paHorizDeg, s.paVertDeg]
  if (mode === 'line-array') return [mode, s.paHorizDeg, s.paVertDeg, s.arrayElements, s.arrayLengthM, s.arraySplayDeg]
  return [mode, s.paHorizDeg, s.paVertDeg, s.arrayElements, s.arrayLengthM, s.arraySplayDeg, s.arrayCurve ?? 1]
}

function fillKeyTuple(f: MainHeatmapFillLike): unknown[] {
  return [
    f.x,
    f.y,
    f.z,
    f.aimYawDeg ?? 0,
    f.aimTiltDeg ?? 0,
    f.input === 'left' || f.input === 'right' ? f.input : 'mono',
    f.gainDb ?? 0,
    f.delayMs ?? 0,
    f.lowCutHz ?? 0,
    f.horizDeg ?? 0,
    f.vertDeg ?? 0,
  ]
}

function mainCommonProjectKeyParts(
  p: MainHeatmapProjectLike,
  req: Pick<render.MainHeatmapRequest, 'hz' | 'speakerIndex' | 'signal' | 'target' | 'fillIndex'>,
  widthM: number,
  depthM: number,
): unknown[] {
  const sp = p.spatial
  const airComp = sp.airAbsorption > 0 && sp.airCompensation > 0 ? [sp.airCompensation, sp.airCompensationMaxDb] : null
  const target = req.target ?? ''
  const fillIdx = req.fillIndex !== undefined && req.fillIndex !== null && req.fillIndex >= 0 ? req.fillIndex : null
  const fills = p.venue.fills ?? []

  // Go MainHeatmapFor / MainSeatLevelFor の分岐に合わせて、結果に影響する系統・フィルだけを含める。
  // subMuted や、対象外・ミュート済みのフィル、fill.id はキーに含めない。
  // メインとフィルを一緒に足すときだけ、サブの有効状態(台数を含む)とクロスオーバーを含める。
  let targetKeyPart: unknown = null
  if (fillIdx !== null) {
    const f = fills[fillIdx]
    targetKeyPart = ['fillIdx', fillIdx, f ? fillKeyTuple(f) : null]
  } else if (target === 'main') {
    targetKeyPart = 'main'
  } else if (target === 'fill') {
    targetKeyPart = ['fillAll', fills.map(fillKeyTuple)]
  } else if (target === 'front' || target === 'side' || target === 'delay') {
    targetKeyPart = ['fillAll', fills.filter((f) => fillKindOf(f) === target).map(fillKeyTuple)]
  } else if (req.speakerIndex >= 0) {
    targetKeyPart = ['spk', req.speakerIndex]
  } else {
    const mainOn = isMainAudible({ speakers: p.venue.speakers, mainMuted: p.venue.mainMuted, solo: p.venue.solo })
    const audibleFills = fills.filter((f) => isFillAudible({ solo: p.venue.solo }, f))
    if (mainOn && audibleFills.length > 0) {
      const subCount = p.venue.subs?.length ?? 0
      const subsActive = p.sub?.enabled === 'on' && subCount > 0
      targetKeyPart = ['all', mainOn, audibleFills.map(fillKeyTuple), [subsActive, subCount, subsActive ? (p.sub?.crossoverHz ?? 0) : 0]]
    } else if (!mainOn) {
      targetKeyPart = ['all', mainOn, audibleFills.map(fillKeyTuple)]
    }
  }

  return [
    p.venue.preset,
    widthM,
    depthM,
    req.hz,
    req.speakerIndex,
    req.signal,
    targetKeyPart,
    p.listener.z,
    sp.distanceRolloff,
    sp.airAbsorption,
    airComp,
    directivityKeyPart(sp),
    p.venue.speakers.map((s) => [s.x, s.y, s.z, s.aimYawDeg ?? 0, s.aimTiltDeg ?? 0]),
  ]
}

/**
 * Go internal/render/main_heatmap.go の MainHeatmapFor が読む値だけからキーを作る。
 * - listener.x / listener.y / listener.yawDeg は読まない。
 * - スピーカーは i%2 の割り当てに関わるので順番を含め、位置と向きを含める。
 * - 空気吸収補正が無効(airAbsorption<=0 または airCompensation<=0)のときは maxDb を含めない。
 * - omni のときは指向性角度・アレイ設定を含めず、horn のときはアレイ設定を含めない。
 * - target / fillIndex / mainMuted / solo / 鳴るフィルを含め、subMuted やミュート済みフィルは含めない。
 */
export function buildMainRequestKey(
  p: MainHeatmapProjectLike,
  req: render.MainHeatmapRequest,
  widthM: number,
  depthM: number,
): string {
  return JSON.stringify([req.cols, req.rows, ...mainCommonProjectKeyParts(p, req, widthM, depthM)])
}

/**
 * Go internal/render/main_heatmap.go の MainSeatLevelFor が読む値だけからキーを作る。
 * - listener.x / listener.y / listener.z を含み、cols / rows と listener.yawDeg は含めない。
 */
export function buildMainSeatRequestKey(
  p: MainHeatmapProjectLike,
  req: Pick<render.MainHeatmapRequest, 'hz' | 'speakerIndex' | 'signal' | 'target' | 'fillIndex'>,
  widthM: number,
  depthM: number,
): string {
  return JSON.stringify([p.listener.x ?? 0, p.listener.y ?? 0, ...mainCommonProjectKeyParts(p, req, widthM, depthM)])
}

export function buildMainDisplayKey(
  currentReqKey: string,
  baselineReqKey: string,
  metric: MainMetric,
): string {
  if (!currentReqKey) return ''
  return JSON.stringify([currentReqKey, baselineReqKey, metric])
}

/**
 * Go の MainSeatLevel 結果(および任意の比較元結果)から、座席表示用の dB 値を作る。
 * 表示範囲では丸めない。
 */
export function computeMainSeatDisplayDb(
  current: render.MainSeatLevel | null,
  baseline: render.MainSeatLevel | null,
  metric: MainMetric,
): number | null {
  if (!current) return null
  if (!Number.isFinite(current.levelDb) || !Number.isFinite(current.interferenceDb) || !Number.isFinite(current.refDb)) {
    return null
  }
  if (metric === 'interference') {
    return current.interferenceDb
  }
  if (metric === 'diff') {
    if (!baseline || !Number.isFinite(baseline.levelDb)) return null
    return current.levelDb - baseline.levelDb
  }
  const refDb = baseline ? baseline.refDb : current.refDb
  if (!Number.isFinite(refDb)) return null
  return current.levelDb - refDb
}

/**
 * Go の MainHeatmap 結果(および任意の比較元結果)から、マップ描画・座席表示用の値配列を作る。
 * - level: 比較元がある間は基準 RefDb も比較元のものを使う(現在 - 比較元のRefDb)。
 * - interference: 現在 - 無相関和 の dB 値。
 * - diff: 現在 - 比較元。比較元が無いかサイズが合わなければ null。
 */
export function computeMainDisplayValues(
  current: render.MainHeatmap,
  baseline: render.MainHeatmap | null,
  metric: MainMetric,
): number[] | null {
  const n = current.cols * current.rows
  if (n < 1 || !Array.isArray(current.levelDb) || current.levelDb.length !== n) return null
  if (metric === 'interference') {
    if (!Array.isArray(current.interferenceDb) || current.interferenceDb.length !== n) return null
    return current.interferenceDb
  }
  if (metric === 'diff') {
    if (!baseline || !Array.isArray(baseline.levelDb) || baseline.levelDb.length !== n) return null
    const out = new Array<number>(n)
    for (let i = 0; i < n; i++) {
      out[i] = current.levelDb[i] - baseline.levelDb[i]
    }
    return out
  }
  const refDb = baseline ? baseline.refDb : current.refDb
  const out = new Array<number>(n)
  for (let i = 0; i < n; i++) {
    out[i] = current.levelDb[i] - refDb
  }
  return out
}
