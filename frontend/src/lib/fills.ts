import { clamp } from './format.ts'

export const FILL_GAIN_MIN = -40
export const FILL_GAIN_MAX = 12
export const FILL_DELAY_MIN = 0
export const FILL_DELAY_MAX = 500
export const FILL_LOWCUT_MIN = 20
export const FILL_LOWCUT_MAX = 500
export const FILL_DEFAULT_LOWCUT = 120
export const FILL_HORIZ_MIN = 20
export const FILL_HORIZ_MAX = 180
export const FILL_DEFAULT_HORIZ = 100
export const FILL_VERT_MIN = 20
export const FILL_VERT_MAX = 180
export const FILL_DEFAULT_VERT = 60
export const FILL_STAGE_DEPTH = 6
export const FILL_Z_MIN = 0
export const FILL_Z_MAX_DEFAULT = 40
export const FILL_YAW_MIN = -180
export const FILL_YAW_MAX = 180
export const FILL_TILT_MIN = -90
export const FILL_TILT_MAX = 90

export const FILL_DELAY_DRIFT_WARN_MS = 2.0
export const FILL_LOUD_WARN_DB = 6.0
export const FILL_LOUD_AS_SUGGESTED_TEXT =
  'ステージ直前にはメインの音が届きにくいため、提案どおりの音量でも歌声が足元から聴こえやすくなります。気になるときは音量を下げてください'
export const FILL_LOUD_WARN_TEXT = '歌声が足元から聴こえやすくなります'
export const SIDE_LOUD_WARN_TEXT = '提案より大きく、左右の席でサイドアレイの音が目立ちやすくなります'
export const SIDE_ENOUGH_DB = -4.0
export const SIDE_ENOUGH_TEXT =
  '左右端の席にもメインの音が届いています。サイドアレイを足すと、打ち消しで音色が変わることがあります'
export const DELAY_LOUD_WARN_TEXT = '提案より大きく、後方の席で音がステージではなくディレイスピーカーから聴こえやすくなります'
export const DELAY_ENOUGH_DB = -2.5
export const DELAY_ENOUGH_TEXT =
  '後方の席にもメインの音が届いています。ディレイスピーカーを足す効果は小さく、打ち消しで音色が変わることがあります'
export const MUTE_SOLO_BANNER_TEXT = '一部の系統だけが鳴る設定です(書き出しにも反映されます)'

export type FillInput = 'mono' | 'left' | 'right'
/** 補助スピーカーの種類。front = フロントフィル、side = サイドアレイ、delay = ディレイスピーカー */
export type FillKind = 'front' | 'side' | 'delay'
/** 単独再生。'fill' はフロントフィル(サイドアレイを足す前のプロジェクトと同じ意味を保つ) */
export type VenueSolo = '' | 'main' | 'sub' | 'fill' | 'side' | 'delay'

export const FILL_KINDS: readonly { kind: FillKind; label: string; short: string; solo: 'fill' | 'side' | 'delay' }[] = [
  { kind: 'front', label: 'フロントフィル', short: 'FF', solo: 'fill' },
  { kind: 'side', label: 'サイドアレイ', short: 'サイド', solo: 'side' },
  { kind: 'delay', label: 'ディレイスピーカー', short: 'ディレイ', solo: 'delay' },
]

/** Go の Normalize と同じく、"side" / "delay" 以外はフロントフィルとして扱う */
export function fillKindOf(f: { kind?: string }): FillKind {
  return f.kind === 'side' || f.kind === 'delay' ? f.kind : 'front'
}

function fillKindInfo(f: { kind?: string }) {
  const kind = fillKindOf(f)
  return FILL_KINDS.find((k) => k.kind === kind)!
}

export function fillKindLabel(f: { kind?: string }): string {
  return fillKindInfo(f).label
}

export function fillKindShort(f: { kind?: string }): string {
  return fillKindInfo(f).short
}

export function fillsOfKind<T extends { kind?: string }>(fills: readonly T[] | undefined, kind: FillKind): T[] {
  return (fills ?? []).filter((f) => fillKindOf(f) === kind)
}

/** 指定した種類だけを next に入れ替えた一覧(FILL_KINDS の順)を返す */
export function replaceFillsOfKind<T extends { kind?: string }>(
  fills: readonly T[] | undefined,
  kind: FillKind,
  next: readonly T[],
): T[] {
  return FILL_KINDS.flatMap((k) => (k.kind === kind ? [...next] : fillsOfKind(fills, k.kind)))
}

export interface FillLike {
  id: string
  kind?: string
  x: number
  y: number
  z: number
  aimYawDeg?: number
  aimTiltDeg?: number
  input: string
  gainDb: number
  delayMs: number
  lowCutHz: number
  horizDeg: number
  vertDeg: number
  muted?: boolean
}

export interface FillVenueLike {
  preset?: string
  speakers?: readonly { x: number; y: number; z: number; aimYawDeg?: number; aimTiltDeg?: number }[]
  fills?: readonly FillLike[]
  mainMuted?: boolean
  subMuted?: boolean
  solo?: string
}

export interface FillDelaySuggestionLike {
  delayMs: number
  rawDelayMs: number
  shortfallMs: number
  negative: boolean
  capped: boolean
}

export interface FillGainSuggestionLike {
  gainDb: number
  rawGainDb: number
  capped: boolean
  mainDb: number
  centerMainDb: number
  fillZeroDb: number
  fillMinusMainDb: number
  currentFillMinusMainDb?: number
  hasCurrentFillDb?: boolean
}

export function parseFillNumber(raw: string): number | null {
  const trimmed = raw.trim()
  if (trimmed === '') return null
  const n = Number(trimmed)
  return Number.isFinite(n) ? n : null
}

function clampOrDefaultZero(v: number, lo: number, hi: number, def: number): number {
  if (!Number.isFinite(v) || v === 0) return def
  return clamp(v, lo, hi)
}

export function clampFillGain(v: number): number {
  if (!Number.isFinite(v)) return 0
  return clamp(v, FILL_GAIN_MIN, FILL_GAIN_MAX)
}

export function clampFillDelay(v: number): number {
  if (!Number.isFinite(v)) return 0
  return clamp(v, FILL_DELAY_MIN, FILL_DELAY_MAX)
}

export function clampFillLowCut(v: number): number {
  return clampOrDefaultZero(v, FILL_LOWCUT_MIN, FILL_LOWCUT_MAX, FILL_DEFAULT_LOWCUT)
}

export function clampFillHoriz(v: number): number {
  return clampOrDefaultZero(v, FILL_HORIZ_MIN, FILL_HORIZ_MAX, FILL_DEFAULT_HORIZ)
}

export function clampFillVert(v: number): number {
  return clampOrDefaultZero(v, FILL_VERT_MIN, FILL_VERT_MAX, FILL_DEFAULT_VERT)
}

export function clampFillX(v: number, widthM: number): number {
  if (!Number.isFinite(v)) return 0
  const half = Number.isFinite(widthM) && widthM > 0 ? widthM / 2 : 40
  return clamp(v, -half, half)
}

export function clampFillY(v: number, depthM: number): number {
  if (!Number.isFinite(v)) return 0
  const maxY = Number.isFinite(depthM) && depthM > 0 ? depthM : 70
  return clamp(v, -FILL_STAGE_DEPTH, maxY)
}

export function clampFillZ(v: number, maxZ = FILL_Z_MAX_DEFAULT): number {
  if (!Number.isFinite(v)) return 0
  const hi = Number.isFinite(maxZ) && maxZ > 0 ? maxZ : FILL_Z_MAX_DEFAULT
  return clamp(v, FILL_Z_MIN, hi)
}

export function clampFillYaw(v: number): number {
  if (!Number.isFinite(v)) return 0
  return clamp(v, FILL_YAW_MIN, FILL_YAW_MAX)
}

export function clampFillTilt(v: number): number {
  if (!Number.isFinite(v)) return 0
  return clamp(v, FILL_TILT_MIN, FILL_TILT_MAX)
}

export function sanitizeFillInput(v: string | undefined): FillInput {
  if (v === 'left' || v === 'right') return v
  return 'mono'
}

export type FillNumericField =
  | 'x'
  | 'y'
  | 'z'
  | 'aimYawDeg'
  | 'aimTiltDeg'
  | 'gainDb'
  | 'delayMs'
  | 'lowCutHz'
  | 'horizDeg'
  | 'vertDeg'

export function parseAndClampFillField(
  field: FillNumericField,
  raw: string,
  bounds: { widthM: number; depthM: number; maxZ?: number },
): number | null {
  const n = parseFillNumber(raw)
  if (n === null) return null
  switch (field) {
    case 'x':
      return clampFillX(n, bounds.widthM)
    case 'y':
      return clampFillY(n, bounds.depthM)
    case 'z':
      return clampFillZ(n, bounds.maxZ)
    case 'aimYawDeg':
      return clampFillYaw(n)
    case 'aimTiltDeg':
      return clampFillTilt(n)
    case 'gainDb':
      return clampFillGain(n)
    case 'delayMs':
      return clampFillDelay(n)
    case 'lowCutHz':
      return clampFillLowCut(n)
    case 'horizDeg':
      return clampFillHoriz(n)
    case 'vertDeg':
      return clampFillVert(n)
  }
}

export function sanitizeVenueSolo(v: string | undefined): VenueSolo {
  if (v === 'main' || v === 'sub' || v === 'fill' || v === 'side' || v === 'delay') return v
  return ''
}

export function toggleVenueSolo(current: string | undefined, target: Exclude<VenueSolo, ''>): VenueSolo {
  return sanitizeVenueSolo(current) === target ? '' : target
}

export function areAllFillsMuted(venue: FillVenueLike | null | undefined, kind: FillKind): boolean {
  const fills = fillsOfKind(venue?.fills, kind)
  return fills.length > 0 && fills.every((f) => Boolean(f.muted))
}

export function isMainAudible(venue: FillVenueLike | null | undefined): boolean {
  if (!venue || (venue.speakers?.length ?? 0) === 0) return false
  const solo = sanitizeVenueSolo(venue.solo)
  if (solo !== '') return solo === 'main'
  return !venue.mainMuted
}

export function isSubAudible(venue: FillVenueLike | null | undefined, subEnabled: string | undefined): boolean {
  if (!venue || subEnabled !== 'on') return false
  const solo = sanitizeVenueSolo(venue.solo)
  if (solo !== '') return solo === 'sub'
  return !venue.subMuted
}

export function isFillAudible(venue: FillVenueLike | null | undefined, fill: Pick<FillLike, 'muted' | 'kind'>): boolean {
  if (!venue) return false
  const solo = sanitizeVenueSolo(venue.solo)
  if (solo !== '') return solo === fillKindInfo(fill).solo
  return !fill.muted
}

/**
 * メイン・サブ・補助のミュートまたは単独再生が1つでも有効かを返す。
 */
export function isSystemMuteOrSoloActive(venue: FillVenueLike | null | undefined): boolean {
  if (!venue) return false
  if (venue.mainMuted || venue.subMuted) return true
  if (sanitizeVenueSolo(venue.solo) !== '') return true
  return (venue.fills ?? []).some((f) => Boolean(f.muted))
}

/**
 * ミュート・単独再生をすべて解除した状態を返す。元の配列は変更しない。
 */
export function clearAllMuteAndSolo<T extends FillLike>(venue: {
  mainMuted?: boolean
  subMuted?: boolean
  solo?: string
  fills?: readonly T[]
}): { mainMuted: false; subMuted: false; solo: ''; fills: T[] } {
  return {
    mainMuted: false,
    subMuted: false,
    solo: '',
    fills: (venue.fills ?? []).map((f) => ({ ...f, muted: false })),
  }
}

export interface FillDelayWarning {
  kind: 'negative' | 'capped' | 'drift'
  message: string
}

/**
 * 現在の遅延値と遅延提案の結果から警告一覧を作る。値は変更しない。
 */
export function getFillDelayWarnings(
  delayMs: number,
  sug: FillDelaySuggestionLike | null | undefined,
): FillDelayWarning[] {
  if (!sug) return []
  const warnings: FillDelayWarning[] = []
  if (sug.negative) {
    warnings.push({
      kind: 'negative',
      message: `必要な遅延が負です(約 ${sug.shortfallMs.toFixed(1)} ms 遅れています)`,
    })
  } else if (sug.capped) {
    warnings.push({
      kind: 'capped',
      message: `必要な遅延が上限(${FILL_DELAY_MAX} ms)を超えています(計算値 ${sug.rawDelayMs.toFixed(1)} ms)`,
    })
  }
  const diff = delayMs - sug.delayMs
  if (Number.isFinite(diff) && Math.abs(diff) >= FILL_DELAY_DRIFT_WARN_MS) {
    const sign = diff > 0 ? '+' : ''
    warnings.push({
      kind: 'drift',
      message: `提案(${sug.delayMs.toFixed(1)} ms)から ${sign}${diff.toFixed(1)} ms ずれています`,
    })
  }
  return warnings
}

/**
 * 代表席での現在の各フィル音量(個別ミュート除外)での合計とメインの差(dB)を返す。
 * Go の FillGainSuggestion.currentFillMinusMainDb をそのまま使い、
 * 6 dB を超えるときは注意文を返す。
 */
export function computeFillMinusMainDb(
  sug: FillGainSuggestionLike | null | undefined,
): number | null {
  if (!sug) return null
  if (sug.hasCurrentFillDb === false) return null
  if (sug.currentFillMinusMainDb !== undefined && Number.isFinite(sug.currentFillMinusMainDb)) {
    return sug.currentFillMinusMainDb
  }
  return null
}

export function getFillLoudWarning(
  sug: FillGainSuggestionLike | null | undefined,
  kind: FillKind,
): string {
  const diff = computeFillMinusMainDb(sug)
  if (kind !== 'front') {
    // 左右端や後方ではメインが届かないぶん補助が大きくて当然なので、提案との差で判断する
    const text = kind === 'side' ? SIDE_LOUD_WARN_TEXT : DELAY_LOUD_WARN_TEXT
    return diff !== null && sug && diff - sug.fillMinusMainDb > FILL_LOUD_WARN_DB ? text : ''
  }
  if (diff !== null && sug && diff > FILL_LOUD_WARN_DB) {
    // 提案どおりの音量なら、下げるべき設定ではなく会場とメインPAの向きによるもの
    if (sug.fillMinusMainDb > FILL_LOUD_WARN_DB && diff - sug.fillMinusMainDb < 1) return FILL_LOUD_AS_SUGGESTED_TEXT
    return FILL_LOUD_WARN_TEXT
  }
  return ''
}

/**
 * メインだけで受け持ちの席まで届いていて、補助の効果が小さいときの案内を返す(それ以外は空文字)。
 * 代表席でのメインが客席中央から下がる量を目安にする(左右端は 4 dB、後方は 2.5 dB)。フロントフィルには出さない。
 */
export function getCoverageHint(sug: FillGainSuggestionLike | null | undefined, kind: FillKind): string {
  if (kind === 'front' || !sug || !Number.isFinite(sug.mainDb) || !Number.isFinite(sug.centerMainDb)) return ''
  const [limit, text] = kind === 'side' ? [SIDE_ENOUGH_DB, SIDE_ENOUGH_TEXT] : [DELAY_ENOUGH_DB, DELAY_ENOUGH_TEXT]
  return sug.mainDb - sug.centerMainDb > limit ? text : ''
}

/**
 * 会場とメインスピーカー配置を表すキー。
 * 補助スピーカーの追加などの非同期応答を待つ間に会場・メイン配置が変わったら結果を捨てるために使う。
 */
export function fillLayoutKey(
  p:
    | {
        venue: {
          preset: string
          speakers: readonly { x: number; y: number; z: number; aimYawDeg?: number; aimTiltDeg?: number }[]
        }
      }
    | null
    | undefined,
): string {
  if (!p) return ''
  return JSON.stringify([
    p.venue.preset,
    p.venue.speakers.map((s) => [s.x, s.y, s.z, s.aimYawDeg ?? 0, s.aimTiltDeg ?? 0]),
  ])
}

export interface FillSuggestKeyProject {
  venue: {
    preset: string
    speakers: readonly { x: number; y: number; z: number; aimYawDeg?: number; aimTiltDeg?: number }[]
    fills?: readonly FillLike[]
  }
  spatial: {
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
}

/**
 * 遅延・音量提案(および現在の各フィル音量での代表席レベル差)の再計算キー。
 * リスナー位置・メイン/サブのミュート・Solo・各フィルの delayMs は影響しない。
 * 各フィルの gainDb と muted は currentFillMinusMainDb に影響するため含める。
 */
export function buildFillSuggestKey(p: FillSuggestKeyProject | null | undefined): string {
  const fills = p?.venue.fills ?? []
  if (!p || fills.length === 0) return ''
  const sp = p.spatial
  return JSON.stringify([
    p.venue.preset,
    sp.distanceRolloff,
    sp.airAbsorption,
    sp.airCompensation,
    sp.airCompensationMaxDb,
    sp.paDirectivity,
    sp.paHorizDeg,
    sp.paVertDeg,
    sp.arrayElements,
    sp.arrayLengthM,
    sp.arraySplayDeg,
    sp.arrayCurve ?? 1,
    p.venue.speakers.map((s) => [s.x, s.y, s.z, s.aimYawDeg ?? 0, s.aimTiltDeg ?? 0]),
    fills.map((f) => [
      fillKindOf(f),
      f.x,
      f.y,
      f.z,
      f.aimYawDeg ?? 0,
      f.aimTiltDeg ?? 0,
      sanitizeFillInput(f.input),
      f.gainDb,
      f.lowCutHz,
      f.horizDeg,
      f.vertDeg,
      Boolean(f.muted),
    ]),
  ])
}
