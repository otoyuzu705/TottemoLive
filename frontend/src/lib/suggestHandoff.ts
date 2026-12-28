import type { HeatmapMode, MainHeatmapBaselineMeta, MainMetric } from './mainHeatmap.ts'
import type { project, render } from '../../wailsjs/go/models'

export interface MainBaselineSnapshot {
  meta: MainHeatmapBaselineMeta
  proj: project.Project
}

export interface AppliedBaselinePayload {
  seq: number
  proj: project.Project
  presetId: string
  resetSeq: number
}

export interface SuggestViewSnapshot {
  mode: HeatmapMode
  userChangedMode: boolean
  baseline: MainBaselineSnapshot | null
  baselineRaw: { reqKey: string; res: render.MainHeatmap } | null
  seatBaselineRaw: { reqKey: string; res: render.MainSeatLevel } | null
  metric: MainMetric
}

export interface SuggestViewStateInput {
  mode: HeatmapMode
  baseline: MainBaselineSnapshot | null
  baselineRaw: { reqKey: string; res: render.MainHeatmap } | null
  seatBaselineRaw: { reqKey: string; res: render.MainSeatLevel } | null
  metric: MainMetric
}

export type SuggestViewAction =
  | { type: 'none' }
  | {
      type: 'apply'
      baseline: MainBaselineSnapshot
      targetMode: HeatmapMode
      clearSavedSnapshot: true
    }
  | {
      type: 'enter'
      savedSnapshot: SuggestViewSnapshot
      targetMode: HeatmapMode
    }
  | {
      type: 'remount'
      targetMode: HeatmapMode
    }
  | {
      type: 'exit'
      restored: SuggestViewSnapshot
      clearSavedSnapshot: true
    }

/**
 * 適用時の比較元受け渡しを一度だけ消費し、保持側は null にする。
 */
export function consumeAppliedBaselineHandoff(
  applied: AppliedBaselinePayload | null,
): { consumed: AppliedBaselinePayload | null; nextApplied: null } {
  return { consumed: applied, nextApplied: null }
}

/**
 * 提案の表示中に利用者が分布の種類を変えたとき、復帰用スナップショットの mode を更新する。
 * やめた後も利用者の選択(および localStorage の保存値)と一致させる。
 */
export function updateSuggestSnapshotMode(
  saved: SuggestViewSnapshot | null,
  nextMode: HeatmapMode,
): SuggestViewSnapshot | null {
  if (!saved) return null
  return {
    ...saved,
    mode: nextMode,
    userChangedMode: true,
  }
}

/**
 * 角度提案の開始・適用・作り直し(remount)・終了/破棄における表示状態の遷移を計算する。
 * appliedBaseline は消費済みとして呼び出し側が消す前提。
 */
export function resolveSuggestViewAction(
  applied: AppliedBaselinePayload | null,
  hasActiveSuggestion: boolean,
  savedSnapshot: SuggestViewSnapshot | null,
  current: SuggestViewStateInput,
): SuggestViewAction {
  if (applied) {
    return {
      type: 'apply',
      baseline: {
        meta: {
          presetId: applied.presetId,
          resetSeq: applied.resetSeq,
          speakerCount: applied.proj.venue.speakers.length,
        },
        proj: applied.proj,
      },
      targetMode: 'main',
      clearSavedSnapshot: true,
    }
  }
  if (hasActiveSuggestion) {
    if (savedSnapshot === null) {
      return {
        type: 'enter',
        savedSnapshot: {
          mode: current.mode,
          userChangedMode: false,
          baseline: current.baseline,
          baselineRaw: current.baselineRaw,
          seatBaselineRaw: current.seatBaselineRaw,
          metric: current.metric,
        },
        targetMode: 'main',
      }
    }
    // 提案表示中の作り直し: 退避済み状態は上書きせず、利用者が分布種類を変更済みならそのまま保つ
    return {
      type: 'remount',
      targetMode: savedSnapshot.userChangedMode ? savedSnapshot.mode : 'main',
    }
  }
  if (savedSnapshot !== null) {
    return {
      type: 'exit',
      restored: savedSnapshot,
      clearSavedSnapshot: true,
    }
  }
  return { type: 'none' }
}

export interface Point2D {
  x: number
  y: number
}

/**
 * 押下時のレイアウト変化(提案バナー消去・側面図の高さ変化)による座標ずれ量を求める。
 */
export function computeDragShift(beforeWorld: Point2D, afterWorld: Point2D): Point2D {
  return {
    x: afterWorld.x - beforeWorld.x,
    y: afterWorld.y - beforeWorld.y,
  }
}

/**
 * 座標ずれ量を差し引き、押下位置を基準にしたドラッグ位置を返す。
 */
export function applyDragShift(currentWorld: Point2D, shift: Point2D): Point2D {
  return {
    x: currentWorld.x - shift.x,
    y: currentWorld.y - shift.y,
  }
}
