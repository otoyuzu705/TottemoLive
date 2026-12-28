import { subAlignmentOf, subDelayOf, subGainOf, subModelOf, subPolarityOf } from './subArray.ts'
import type { SubAlignment, SubParamsLike, SubSpeakerState } from './subArray.ts'

export const SUB_TIMING_DEBOUNCE_MS = 120
export const SUB_TIMING_DRIFT_DROP_DB = 0.4
export const SUB_PAIR_DIFF_WARN_MS = 0.1

export interface SubUnitTimingLike {
  id: string
  configuredMs: number
  autoMs: number
  effectiveMs: number
  fohArrivalMs: number
  inverted: boolean
}

export interface SubPairTimingLike {
  frontId: string
  rearId: string
  spacingMs: number
  configuredDiffMs: number
  effectiveDiffMs: number
  fohDiffMs: number
}

export interface SubTimingLike {
  units: SubUnitTimingLike[]
  pairs: SubPairTimingLike[]
  crossoverHz: number
  phaseDiffDeg: number
  dropDb: number
  commonDelayMs: number
  proposedCommonMs: number
  capped: boolean
  guarded: string
}

export interface SubTimingProjectLike {
  venue: {
    preset: string
    speakers?: Array<{ x: number; y: number; z: number }>
    subs: SubSpeakerState[]
  }
  sub: SubParamsLike
  spatial?: {
    distanceRolloff?: number
  }
}

export interface PairDiffWarning {
  frontId: string
  rearId: string
  configuredDiffMs: number
  fohDiffMs: number
  text: string
  showAlignButton: boolean
}

/**
 * Go の SubTimingFor に影響する項目だけからキャッシュ/比較キーを作る。
 * (listener 座標や reverb、sub.enabled の変更では変わらない)
 */
export function buildSubTimingKey(p: SubTimingProjectLike | null | undefined): string {
  if (!p) return ''
  return JSON.stringify([
    p.venue.preset,
    subModelOf(p.sub),
    subAlignmentOf(p.sub),
    p.sub.crossoverHz ?? 0,
    p.spatial?.distanceRolloff ?? 0,
    (p.venue.speakers ?? []).map((s) => [s.x, s.y, s.z]),
    p.venue.subs.map((s) => [s.id, s.x, s.y, s.z, subDelayOf(s), subPolarityOf(s), subGainOf(s)]),
  ])
}

export function guardedReasonLabel(guarded: string): string {
  switch (guarded) {
    case 'no-mains':
      return 'メインPAがないため共通遅延を計算できません。'
    case 'no-subs':
      return 'サブウーファーがないため共通遅延を計算できません。'
    case 'cancelled':
      return '基準点(FOH)で信号が打ち消し合うため共通遅延を計算できません。'
    default:
      return ''
  }
}

export function formatMs2(ms: number): string {
  if (!Number.isFinite(ms)) return '--'
  return ms.toFixed(2)
}

export function formatDeg1(deg: number): string {
  if (!Number.isFinite(deg)) return '--°'
  const rounded = Math.round(deg * 10) / 10
  return `${rounded > 0 ? '+' : ''}${rounded.toFixed(1)}°`
}

export function formatDropDb(db: number): string {
  if (!Number.isFinite(db)) return '-- dB'
  return `${Math.max(0, db).toFixed(2)} dB`
}

/**
 * 自動(FOH)整合によって前後ペアの遅延差が 0.1 ms 以上変わる場合の警告文を返す。
 * manual のときは切替前の予告、foh のときは現在の状態と「前後差を保つ整合」ボタン表示フラグを返す。
 */
export function formatPairDiffWarning(
  timing: SubTimingLike | null | undefined,
  alignment: SubAlignment,
): PairDiffWarning | null {
  if (!timing || timing.pairs.length === 0) return null
  let worst: SubPairTimingLike | null = null
  let worstDelta = -1
  for (const pair of timing.pairs) {
    const delta = Math.abs(pair.fohDiffMs - pair.configuredDiffMs)
    if (delta >= SUB_PAIR_DIFF_WARN_MS && delta > worstDelta) {
      worst = pair
      worstDelta = delta
    }
  }
  if (!worst) return null
  const fromText = formatMs2(worst.configuredDiffMs)
  const toText = formatMs2(worst.fohDiffMs)
  if (alignment === 'foh') {
    return {
      frontId: worst.frontId,
      rearId: worst.rearId,
      configuredDiffMs: worst.configuredDiffMs,
      fohDiffMs: worst.fohDiffMs,
      text: `自動(FOH)のため前後差が ${fromText} → ${toText} ms になっています`,
      showAlignButton: true,
    }
  }
  return {
    frontId: worst.frontId,
    rearId: worst.rearId,
    configuredDiffMs: worst.configuredDiffMs,
    fohDiffMs: worst.fohDiffMs,
    text: `自動(FOH)に切り替えると前後差が ${fromText} → ${toText} ms に変わります`,
    showAlignButton: false,
  }
}

/**
 * manual 整合でクロスオーバーの低下が 0.4 dB 以上になったときの再計算案内を返す。
 */
export function formatPhaseDriftNotice(
  timing: SubTimingLike | null | undefined,
  alignment: SubAlignment,
): string {
  if (!timing || alignment !== 'manual' || timing.guarded) return ''
  if (!Number.isFinite(timing.dropDb) || timing.dropDb < SUB_TIMING_DRIFT_DROP_DB) return ''
  const fromText = formatMs2(timing.commonDelayMs)
  const toText = formatMs2(timing.proposedCommonMs)
  if (fromText === toText) {
    return 'クロスオーバーで位相がずれていますが、共通遅延の調整では改善できません。'
  }
  return `配置またはクロスオーバーの変更で位相がずれています。再計算すると共通遅延が ${fromText} → ${toText} ms になります`
}

/**
 * 再計算の提案が 50 ms 上限に当たるときの補足文を返す。
 */
export function formatCappedNotice(timing: SubTimingLike | null | undefined): string {
  if (!timing || timing.guarded || !timing.capped) return ''
  return '共通遅延が 50 ms の上限に当たるため、再計算しても位相を合わせきれないことがあります。'
}

/**
 * AlignSubArray の実行結果を短い通知文に整形する。
 */
export function formatAlignResultNotice(
  timing: SubTimingLike,
  options: { prefix: string; rearDelayMs?: number },
): string {
  if (timing.guarded) {
    const reason = guardedReasonLabel(timing.guarded)
    return `${options.prefix}: ${reason || '共通遅延を計算できませんでした。'}`
  }
  const parts: string[] = [`共通遅延 ${formatMs2(timing.commonDelayMs)} ms`]
  if (timing.capped) parts.push('50ms上限')
  if (options.rearDelayMs !== undefined) parts.push(`前後差 ${formatMs2(options.rearDelayMs)} ms`)
  if (options.prefix.includes('カーディオイド')) {
    parts.push('後列反転', '手動')
  }
  return `${options.prefix}（${parts.join('・')}）`
}
