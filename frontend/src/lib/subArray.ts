import { clamp } from './format.ts'

export type SubModel = 'classic' | 'physical'
export type SubAlignment = 'foh' | 'manual'
export type SubPolarity = 'normal' | 'inverted'
export type SubPresetId = 'lr' | 'center' | 'line' | 'cardioid'

export interface SubSpeakerState {
  id: string
  x: number
  y: number
  z: number
  aimYawDeg?: number
  aimTiltDeg?: number
  subDelayMs?: number
  subPolarity?: string
  subGainDb?: number
}

export interface SubParamsLike {
  enabled?: string
  levelDb?: number
  crossoverHz?: number
  model?: string
  reflectionMix?: number
  modeMix?: number
  alignment?: string
}

export const SPEED_OF_SOUND = 343
export const STAGE_DEPTH = 6
export const MAX_SUBS = 8
export const DEFAULT_SUB_Z = 0.5

export const SUB_DELAY_MIN = 0
export const SUB_DELAY_MAX = 50
export const SUB_GAIN_MIN = -24
export const SUB_GAIN_MAX = 12

export const DEFAULT_SUB_MODEL: SubModel = 'classic'
export const DEFAULT_SUB_REFLECTION_MIX = 0.35
export const DEFAULT_SUB_MODE_MIX = 0.2
export const DEFAULT_SUB_ALIGNMENT: SubAlignment = 'foh'
export const DEFAULT_SUB_POLARITY: SubPolarity = 'normal'

export const SUB_PRESET_LABELS: { id: SubPresetId; label: string; hint: string }[] = [
  { id: 'lr', label: '左右', hint: 'ステージ左右に配置' },
  { id: 'center', label: '中央集中', hint: 'ステージ中央にまとめて配置' },
  { id: 'line', label: '横一列', hint: '幅に合わせて等間隔に配置' },
  { id: 'cardioid', label: 'カーディオイド', hint: '後列を極性反転・遅延し後方放射を抑制' },
]

const SUB_PHYSICAL_ONLY_PATHS = new Set(['sub.reflectionMix', 'sub.modeMix', 'sub.alignment'])

const round1 = (v: number) => Math.round(v * 10) / 10
const round2 = (v: number) => Math.round(v * 100) / 100

export function subModelOf(sub: SubParamsLike | null | undefined): SubModel {
  return sub?.model === 'physical' ? 'physical' : 'classic'
}

export function isSubPhysical(sub: SubParamsLike | null | undefined): boolean {
  return subModelOf(sub) === 'physical'
}

export function subAlignmentOf(sub: SubParamsLike | null | undefined): SubAlignment {
  return sub?.alignment === 'manual' ? 'manual' : 'foh'
}

export function subReflectionMixOf(sub: SubParamsLike | null | undefined): number {
  const v = sub?.reflectionMix
  return typeof v === 'number' && Number.isFinite(v) ? clamp(v, 0, 1) : DEFAULT_SUB_REFLECTION_MIX
}

export function subModeMixOf(sub: SubParamsLike | null | undefined): number {
  const v = sub?.modeMix
  return typeof v === 'number' && Number.isFinite(v) ? clamp(v, 0, 1) : DEFAULT_SUB_MODE_MIX
}

export function subPolarityOf(s: Pick<SubSpeakerState, 'subPolarity'> | null | undefined): SubPolarity {
  return s?.subPolarity === 'inverted' ? 'inverted' : 'normal'
}

export function subDelayOf(s: Pick<SubSpeakerState, 'subDelayMs'> | null | undefined): number {
  const v = s?.subDelayMs
  return typeof v === 'number' && Number.isFinite(v) ? clamp(v, SUB_DELAY_MIN, SUB_DELAY_MAX) : 0
}

export function subGainOf(s: Pick<SubSpeakerState, 'subGainDb'> | null | undefined): number {
  const v = s?.subGainDb
  return typeof v === 'number' && Number.isFinite(v) ? clamp(v, SUB_GAIN_MIN, SUB_GAIN_MAX) : 0
}

export function isSubPhysicalOnlyPath(path: string): boolean {
  return SUB_PHYSICAL_ONLY_PATHS.has(path)
}

/**
 * 今のサブの並びに合う音響モデル・時間合わせの既定値。
 * 極性・遅延・個別ゲインを持つ配置(カーディオイドなど)は、それを使う physical / manual。
 * 持たない配置は、自動で時間が合う classic / foh(manual にすると、メインとの時間合わせが無くなる)。
 */
export function subSetupDefaultFor(
  subs: readonly Pick<SubSpeakerState, 'subPolarity' | 'subDelayMs' | 'subGainDb'>[] | null | undefined,
): { model: SubModel; alignment: SubAlignment } {
  const perUnit = (subs ?? []).some((s) => subPolarityOf(s) === 'inverted' || subDelayOf(s) !== 0 || subGainOf(s) !== 0)
  return perUnit ? { model: 'physical', alignment: 'manual' } : { model: 'classic', alignment: 'foh' }
}

export function subDefaultForPath(path: string): string | number | undefined {
  switch (path) {
    case 'sub.model':
      return DEFAULT_SUB_MODEL
    case 'sub.reflectionMix':
      return DEFAULT_SUB_REFLECTION_MIX
    case 'sub.modeMix':
      return DEFAULT_SUB_MODE_MIX
    case 'sub.alignment':
      return DEFAULT_SUB_ALIGNMENT
    default:
      return undefined
  }
}

export function cardioidDelayMs(frontY: number, rearY: number): number {
  return clamp(round2((Math.max(0, frontY - rearY) / SPEED_OF_SOUND) * 1000), SUB_DELAY_MIN, SUB_DELAY_MAX)
}

function safeHalfSpan(widthM: number, desired: number): number {
  const w = Number.isFinite(widthM) && widthM > 0 ? widthM : 10
  const margin = Math.min(0.5, w * 0.1)
  const limit = Math.max(0, w / 2 - margin)
  return round1(clamp(desired, 0, limit))
}

function makeSub(
  id: string,
  x: number,
  y: number,
  z = DEFAULT_SUB_Z,
  subDelayMs = 0,
  subPolarity: SubPolarity = 'normal',
  subGainDb = 0,
): SubSpeakerState {
  return { id, x, y, z, subDelayMs, subPolarity, subGainDb }
}

/**
 * 会場サイズ(幅・奥行 m)に合わせたサブ配置プリセットを作る。
 * 小会場でも壁外や過度な客席占有を避ける。
 * カーディオイドは前列の y > 後列の y とし、後列を極性反転 + (前後距離/343秒) の遅延、alignment='manual'。
 * 共通遅延の計算は Go 側の AlignSubArray が行う。
 */
export function buildSubPreset(
  preset: SubPresetId,
  widthM: number,
  depthM: number,
): {
  subs: SubSpeakerState[]
  alignment: SubAlignment
  rearDelayMs?: number
} {
  const w = Number.isFinite(widthM) && widthM > 0 ? widthM : 10
  const d = Number.isFinite(depthM) && depthM > 0 ? depthM : 10

  if (preset === 'lr') {
    const half = safeHalfSpan(w, Math.min(w * 0.25, 12))
    return {
      alignment: 'foh',
      subs: [makeSub('SUB-L', -half, 0), makeSub('SUB-R', half, 0)],
    }
  }

  if (preset === 'center') {
    const half = safeHalfSpan(w, Math.min(0.5, w * 0.12))
    return {
      alignment: 'foh',
      subs:
        half < 0.1
          ? [makeSub('SUB-C', 0, 0)]
          : [makeSub('SUB-C1', -half, 0), makeSub('SUB-C2', half, 0)],
    }
  }

  if (preset === 'line') {
    const count = clamp(w < 6 ? 2 : w <= 10 ? 4 : w <= 24 ? 6 : 8, 2, MAX_SUBS)
    const half = safeHalfSpan(w, Math.min(w * 0.35, 8))
    const subs: SubSpeakerState[] = []
    for (let i = 0; i < count; i++) {
      const t = count === 1 ? 0 : i / (count - 1)
      const x = round1(-half + t * half * 2)
      subs.push(makeSub(`SUB-${i + 1}`, x, 0))
    }
    return { alignment: 'foh', subs }
  }

  // cardioid: 前列はステージ前端 y=0、後列はステージ側 y=-spacing (前列y > 後列y)
  const spacing = round1(clamp(d * 0.08, 0.8, 1.2))
  const frontY = 0
  const rearY = -spacing
  const delayMs = cardioidDelayMs(frontY, rearY)
  const baseSubs: SubSpeakerState[] =
    w < 6
      ? [
          makeSub('SUB-F', 0, frontY, DEFAULT_SUB_Z, 0, 'normal', 0),
          makeSub('SUB-R', 0, rearY, DEFAULT_SUB_Z, delayMs, 'inverted', 0),
        ]
      : (() => {
          const half = safeHalfSpan(w, Math.min(w * 0.25, 10))
          return [
            makeSub('SUB-FL', -half, frontY, DEFAULT_SUB_Z, 0, 'normal', 0),
            makeSub('SUB-RL', -half, rearY, DEFAULT_SUB_Z, delayMs, 'inverted', 0),
            makeSub('SUB-FR', half, frontY, DEFAULT_SUB_Z, 0, 'normal', 0),
            makeSub('SUB-RR', half, rearY, DEFAULT_SUB_Z, delayMs, 'inverted', 0),
          ]
        })()

  return {
    alignment: 'manual',
    rearDelayMs: delayMs,
    subs: baseSubs,
  }
}

export function canAddSub(subs: readonly unknown[]): boolean {
  return subs.length < MAX_SUBS
}

export function nextSubId(subs: readonly Pick<SubSpeakerState, 'id'>[]): string {
  const used = new Set(subs.map((s) => s.id))
  for (let i = 1; i <= 99; i++) {
    const id = `SUB-${i}`
    if (!used.has(id)) return id
  }
  return `SUB-${Date.now()}`
}

export function createAddedSub(subs: readonly SubSpeakerState[], widthM: number): SubSpeakerState {
  const w = Number.isFinite(widthM) && widthM > 0 ? widthM : 10
  const limit = safeHalfSpan(w, Math.max(0, w / 2 - 0.5))
  const candidates = [0, -1.5, 1.5, -3, 3, -4.5, 4.5, -6, 6]
  let x = 0
  for (const c of candidates) {
    const clamped = round1(clamp(c, -limit, limit))
    if (subs.every((s) => Math.hypot(s.x - clamped, s.y) > 0.4)) {
      x = clamped
      break
    }
  }
  return makeSub(nextSubId(subs), x, 0, DEFAULT_SUB_Z, 0, 'normal', 0)
}

export function clampSubDelay(ms: number): number {
  if (!Number.isFinite(ms)) return 0
  return round2(clamp(ms, SUB_DELAY_MIN, SUB_DELAY_MAX))
}

export function clampSubGain(db: number): number {
  if (!Number.isFinite(db)) return 0
  return round1(clamp(db, SUB_GAIN_MIN, SUB_GAIN_MAX))
}

export function clampSubCoordX(x: number, widthM: number): number {
  if (!Number.isFinite(x)) return 0
  const half = Number.isFinite(widthM) && widthM > 0 ? widthM / 2 : 5
  return round1(clamp(x, -half, half))
}

export function clampSubCoordY(y: number, depthM: number): number {
  if (!Number.isFinite(y)) return 0
  const d = Number.isFinite(depthM) && depthM > 0 ? depthM : 10
  return round1(clamp(y, -STAGE_DEPTH, d))
}

export function clampSubCoordZ(z: number, ceilM = 20): number {
  if (!Number.isFinite(z)) return DEFAULT_SUB_Z
  const maxZ = ceilM > 0 ? Math.max(2, ceilM) : 20
  return round1(clamp(z, 0.1, maxZ))
}
