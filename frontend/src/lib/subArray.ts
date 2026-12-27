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
export const DEFAULT_SAMPLE_RATE = 48000
export const DEFAULT_SUB_CROSSOVER_HZ = 90
export const DEFAULT_DISTANCE_ROLLOFF = 0.55

export const SUB_DELAY_MIN = 0
export const SUB_DELAY_MAX = 50
export const SUB_GAIN_MIN = -24
export const SUB_GAIN_MAX = 12

const REF_DISTANCE_M = 10
const MAX_DISTANCE_GAIN = 4
const FOH_REF_Z = 1.2
const SUB_CANCEL_RATIO_GUARD = 1e-2
const SUB_PHASE_SKIP_WRAP_DEG = 15

export interface Point3D {
  x: number
  y: number
  z: number
}

export interface SubCardioidAlignOptions {
  /** メインPA座標(指定時のみ客席中央での位相整合を行う) */
  mains?: readonly Point3D[]
  /** クロスオーバー周波数(Hz)。未指定時は 90 Hz */
  crossoverHz?: number
  /** 距離減衰係数。未指定時は 0.55 */
  distanceRolloff?: number
  /** サンプルレート(Hz)。未指定時は 48000 Hz */
  sampleRate?: number
}

export type SubAlignGuardReason = 'no-mains' | 'no-subs' | 'cancelled'

export interface SubCardioidAlignmentResult {
  commonDelayMs: number
  capped: boolean
  guarded?: SubAlignGuardReason
}

function wrapPi(rad: number): number {
  const twoPi = Math.PI * 2
  const x = (rad + Math.PI) % twoPi
  return (x < 0 ? x + twoPi : x) - Math.PI
}

function distanceGain(distM: number, rolloff: number): number {
  return Math.min(Math.pow(REF_DISTANCE_M / Math.max(distM, 1e-3), rolloff), MAX_DISTANCE_GAIN)
}

function sumDirectPath(
  items: readonly Point3D[],
  refY: number,
  sr: number,
  omega: number,
  rolloff: number,
  subs?: readonly SubSpeakerState[],
) {
  let re = 0
  let im = 0
  let absSum = 0
  let wSum = 0
  let tSum = 0
  for (let i = 0; i < items.length; i++) {
    const p = items[i]
    const s = subs?.[i]
    const dist = Math.hypot(p.x, p.y - refY, p.z - FOH_REF_Z)
    const amp = distanceGain(dist, rolloff) * (s ? Math.pow(10, subGainOf(s) / 20) : 1)
    const pol = s && subPolarityOf(s) === 'inverted' ? -1 : 1
    const delayMs = s ? subDelayOf(s) : 0
    const samp = Math.round((dist / SPEED_OF_SOUND) * sr) + Math.round(delayMs * 1e-3 * sr)
    const g = pol * amp
    re += g * Math.cos(-omega * samp)
    im += g * Math.sin(-omega * samp)
    absSum += amp
    wSum += amp
    tSum += amp * ((dist / SPEED_OF_SOUND) * 1000 + delayMs)
  }
  return { re, im, absSum, meanMs: wSum > 0 ? tSum / wSum : 0 }
}

/**
 * クロスオーバー周波数での直接音の複素和(LR4は両経路で同位相)から
 * 客席中央(0, depthM/2, 1.2)で位相を合わせる非負の共通遅延(ms)を求める。
 * 非負の整合解のうち平均到達時間差に近い周期を選び、50ms上限と各台の遅延差を維持する。
 */
export function computeSubCommonDelay(
  subs: readonly SubSpeakerState[],
  depthM: number,
  options: SubCardioidAlignOptions = {},
): SubCardioidAlignmentResult {
  const mains = options.mains ?? []
  if (mains.length === 0) return { commonDelayMs: 0, capped: false, guarded: 'no-mains' }
  if (subs.length === 0) return { commonDelayMs: 0, capped: false, guarded: 'no-subs' }

  const sr =
    typeof options.sampleRate === 'number' && Number.isFinite(options.sampleRate) && options.sampleRate > 0
      ? Math.round(options.sampleRate)
      : DEFAULT_SAMPLE_RATE
  const fcRaw = options.crossoverHz
  const fc =
    typeof fcRaw === 'number' && Number.isFinite(fcRaw) && fcRaw > 0
      ? clamp(fcRaw, 1, sr * 0.49)
      : DEFAULT_SUB_CROSSOVER_HZ
  const rollRaw = options.distanceRolloff
  const rolloff =
    typeof rollRaw === 'number' && Number.isFinite(rollRaw) ? Math.max(0, rollRaw) : DEFAULT_DISTANCE_ROLLOFF
  const refY = (Number.isFinite(depthM) && depthM > 0 ? depthM : 10) / 2
  const omega = (2 * Math.PI * fc) / sr

  const main = sumDirectPath(mains, refY, sr, omega, rolloff)
  const sub = sumDirectPath(subs, refY, sr, omega, rolloff, subs)
  const mainMag = Math.hypot(main.re, main.im)
  const subMag = Math.hypot(sub.re, sub.im)
  if (
    !Number.isFinite(mainMag) ||
    !Number.isFinite(subMag) ||
    main.absSum <= 0 ||
    sub.absSum <= 0 ||
    mainMag < main.absSum * SUB_CANCEL_RATIO_GUARD ||
    subMag < sub.absSum * SUB_CANCEL_RATIO_GUARD
  ) {
    return { commonDelayMs: 0, capped: false, guarded: 'cancelled' }
  }

  const diffRad = wrapPi(Math.atan2(sub.im, sub.re) - Math.atan2(main.im, main.re))
  const periodMs = 1000 / fc
  const omegaMs = (2 * Math.PI * fc) / 1000
  const tau0Ms = diffRad / omegaMs
  const tauPosMs = ((tau0Ms % periodMs) + periodMs) % periodMs
  const meanDiffMs = main.meanMs - sub.meanMs
  const rawMs = tau0Ms + Math.round((meanDiffMs - tau0Ms) / periodMs) * periodMs

  const maxBaseMs = subs.reduce((acc, s) => Math.max(acc, subDelayOf(s)), 0)
  const maxCommonMs = Math.max(0, Math.floor((SUB_DELAY_MAX - maxBaseMs) * 100 + 1e-9) / 100)

  let chosenMs = rawMs
  let capped = false
  if (rawMs < 0) {
    if (Math.abs((diffRad * 180) / Math.PI) < SUB_PHASE_SKIP_WRAP_DEG) {
      chosenMs = 0
    } else if (tauPosMs <= maxCommonMs) {
      chosenMs = tauPosMs
    } else {
      capped = true
      chosenMs = Math.abs(wrapPi(diffRad - omegaMs * maxCommonMs)) < Math.abs(diffRad) ? maxCommonMs : 0
    }
  } else if (rawMs > maxCommonMs) {
    capped = true
    const kMax = Math.floor((maxCommonMs - tau0Ms) / periodMs)
    const candidateMs = tau0Ms + kMax * periodMs
    chosenMs =
      kMax >= 0 && candidateMs >= 0
        ? candidateMs
        : Math.abs(wrapPi(diffRad - omegaMs * maxCommonMs)) < Math.abs(diffRad)
          ? maxCommonMs
          : 0
  }

  return { commonDelayMs: clamp(round2(chosenMs), 0, maxCommonMs), capped }
}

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
 * alignOpts.mains が渡されたときは、クロスオーバー周波数での直接音の複素和から
 * 客席中央の位相を合わせる非負の共通遅延を全台に加算する(前後差は維持)。
 */
export function buildSubPreset(
  preset: SubPresetId,
  widthM: number,
  depthM: number,
  alignOpts?: SubCardioidAlignOptions,
): {
  subs: SubSpeakerState[]
  alignment: SubAlignment
  rearDelayMs?: number
  commonDelayMs?: number
  capped?: boolean
  guarded?: SubAlignGuardReason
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

  if (!alignOpts) {
    return {
      alignment: 'manual',
      rearDelayMs: delayMs,
      subs: baseSubs,
    }
  }

  const aligned = computeSubCommonDelay(baseSubs, d, alignOpts)
  const alignedSubs = baseSubs.map((s) => ({
    ...s,
    subDelayMs: clampSubDelay(subDelayOf(s) + aligned.commonDelayMs),
  }))
  return {
    alignment: 'manual',
    rearDelayMs: delayMs,
    commonDelayMs: aligned.commonDelayMs,
    capped: aligned.capped,
    guarded: aligned.guarded,
    subs: alignedSubs,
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
