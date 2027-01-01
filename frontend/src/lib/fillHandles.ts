import { clamp } from './format.ts'
import {
  PA_RECT_H_UNITS,
  PA_RECT_W_UNITS,
  SUB_RECT_H_UNITS,
  SUB_RECT_W_UNITS,
  rectsOverlap,
  type PointLike,
  type Rect,
  type ViewBounds,
} from './subHandles.ts'
import { FILL_STAGE_DEPTH, FILL_Z_MIN, fillKindOf } from './fills.ts'

// VenueMap.svelte の上面図 SVG と共有するフィル図形寸法(unit 倍率)
export const FILL_SHAPE_W_UNITS = 1.9
export const FILL_SHAPE_H_UNITS = 1.5
export const FILL_HANDLE_GAP_UNITS = 0.28
export const FILL_DOT_R_UNITS = 0.34

export interface FillHandleLayout {
  index: number
  number: number
  x: number
  y: number
  hx: number
  hy: number
  crowded: boolean
}

function clampToBounds(x: number, y: number, w: number, h: number, bounds?: ViewBounds): PointLike {
  if (!bounds) return { x, y }
  const minX = bounds.minX + w / 2
  const maxX = bounds.maxX - w / 2
  const minY = bounds.minY + h / 2
  const maxY = bounds.maxY - h / 2
  return {
    x: minX <= maxX ? clamp(x, minX, maxX) : (bounds.minX + bounds.maxX) / 2,
    y: minY <= maxY ? clamp(y, minY, maxY) : (bounds.minY + bounds.maxY) / 2,
  }
}

function isFree(cand: Rect, obstacles: Rect[]): boolean {
  return obstacles.every((o) => !rectsOverlap(cand, o))
}

function countOverlaps(cand: Rect, obstacles: Rect[]): number {
  let count = 0
  for (const o of obstacles) {
    if (rectsOverlap(cand, o)) count++
  }
  return count
}

/**
 * 上面図で他のフィル・メインPA・サブと重なるフィルに限り、
 * 引き出し線付きのずらしたつまみ位置(hx, hy)を返す。
 * つまみは必ず bounds 内に収める。
 */
export function computeFillHandleLayouts(
  fills: readonly PointLike[],
  speakers: readonly PointLike[],
  subs: readonly PointLike[],
  unit: number,
  bounds?: ViewBounds,
): FillHandleLayout[] {
  const n = fills.length
  if (n === 0) return []
  if (!Number.isFinite(unit) || unit <= 0) {
    return fills.map((f, i) => ({ index: i, number: i + 1, x: f.x, y: f.y, hx: f.x, hy: f.y, crowded: false }))
  }

  const fw = FILL_SHAPE_W_UNITS * unit
  const fh = FILL_SHAPE_H_UNITS * unit
  const gap = FILL_HANDLE_GAP_UNITS * unit
  const cellX = fw + gap
  const cellY = fh + gap

  const fillRects: Rect[] = fills.map((f) => ({ x: f.x, y: f.y, w: fw, h: fh }))
  const otherRects: Rect[] = [
    ...speakers.map((s) => ({ x: s.x, y: s.y, w: PA_RECT_W_UNITS * unit, h: PA_RECT_H_UNITS * unit })),
    ...subs.map((s) => ({ x: s.x, y: s.y, w: SUB_RECT_W_UNITS * unit, h: SUB_RECT_H_UNITS * unit })),
  ]

  const crowded = new Array<boolean>(n).fill(false)
  for (let i = 0; i < n; i++) {
    for (let j = i + 1; j < n; j++) {
      if (rectsOverlap(fillRects[i], fillRects[j])) {
        crowded[i] = true
        crowded[j] = true
      }
    }
    if (!crowded[i]) {
      for (const o of otherRects) {
        if (rectsOverlap(fillRects[i], o)) {
          crowded[i] = true
          break
        }
      }
    }
  }

  const results: FillHandleLayout[] = fills.map((f, i) => {
    const clamped = clampToBounds(f.x, f.y, fw, fh, bounds)
    return {
      index: i,
      number: i + 1,
      x: f.x,
      y: f.y,
      hx: clamped.x,
      hy: clamped.y,
      crowded: crowded[i],
    }
  })

  if (!crowded.some(Boolean)) return results

  const obstacles: Rect[] = [...otherRects]
  for (let i = 0; i < n; i++) {
    if (!crowded[i]) obstacles.push({ x: results[i].hx, y: results[i].hy, w: fw, h: fh })
  }

  // 左→右、手前→奥の順に配置して決定論的にする
  const order = fills
    .map((_, i) => i)
    .filter((i) => crowded[i])
    .sort((a, b) => fills[a].x - fills[b].x || fills[a].y - fills[b].y || a - b)

  const stepX = cellX * 0.55
  const stepY = cellY * 0.65
  const maxRing = 14

  for (const idx of order) {
    const f = fills[idx]
    // フロントフィルはステージ前端(y=0)に並ぶため、少し客席側(+y)または手前(-y)へずらす
    const seed = clampToBounds(f.x, f.y + cellY * 0.25, fw, fh, bounds)
    const direct: Rect = { x: seed.x, y: seed.y, w: fw, h: fh }
    let chosen: PointLike | null = null

    if (isFree(direct, obstacles)) {
      chosen = seed
    } else {
      let bestFree: { pt: PointLike; score: number } | null = null
      let bestFallback: { pt: PointLike; overlaps: number; score: number } | null = null
      const check = (rx: number, ry: number) => {
        const pt = clampToBounds(rx, ry, fw, fh, bounds)
        const rect: Rect = { x: pt.x, y: pt.y, w: fw, h: fh }
        const ov = countOverlaps(rect, obstacles)
        // 実位置に近い候補を優先し、同じ距離なら客席側をわずかに好む
        const score = Math.hypot(pt.x - f.x, pt.y - f.y) + (pt.y < f.y ? 0.05 * cellY : 0)
        if (ov === 0) {
          if (!bestFree || score < bestFree.score) bestFree = { pt, score }
        } else if (!bestFallback || ov < bestFallback.overlaps || (ov === bestFallback.overlaps && score < bestFallback.score)) {
          bestFallback = { pt, overlaps: ov, score }
        }
      }
      check(seed.x, seed.y)
      for (let r = 1; r <= maxRing; r++) {
        for (let ix = -r; ix <= r; ix++) {
          check(seed.x + ix * stepX, seed.y + r * stepY)
          check(seed.x + ix * stepX, seed.y - r * stepY)
        }
        for (let iy = -r + 1; iy <= r - 1; iy++) {
          check(seed.x - r * stepX, seed.y + iy * stepY)
          check(seed.x + r * stepX, seed.y + iy * stepY)
        }
        if (bestFree && r >= 2) break
      }
      chosen = (bestFree as { pt: PointLike; score: number } | null)?.pt ??
        (bestFallback as { pt: PointLike; overlaps: number; score: number } | null)?.pt ??
        seed
    }

    results[idx].hx = chosen.x
    results[idx].hy = chosen.y
    obstacles.push({ x: chosen.x, y: chosen.y, w: fw, h: fh })
  }

  return results
}

export interface SideFillLike {
  id: string
  kind?: string
  y: number
  z: number
  muted?: boolean
}

export interface SideFillGroup<T extends SideFillLike = SideFillLike> {
  key: string
  indices: number[]
  fills: T[]
  y: number
  z: number
  names: string
  label: string
}

/**
 * 側面図でメインPAのつまみと重なる補助(サイドアレイは同じ奥行き・高さに吊る)を、
 * ステージ側へずらして描く位置(y)を返す。重ならなければ元の y のまま。
 */
export function sideFillDisplayY(
  y: number,
  z: number,
  speakers: readonly { y: number; z: number }[],
  sideUnit: number,
): number {
  const near = 2.1 * sideUnit
  const hit = speakers.filter((s) => Math.hypot(s.y - y, s.z - z) < near)
  return hit.length === 0 ? y : Math.min(...hit.map((s) => s.y)) - 2.8 * sideUnit
}

/**
 * 側面図で同じ奥行き(y)・高さ(z)に重なっている同じ種類のフィルを1つのつまみにまとめる。
 */
export function groupSideFills<T extends SideFillLike>(fills: readonly T[], eps = 0.05): SideFillGroup<T>[] {
  const groups: SideFillGroup<T>[] = []
  for (let i = 0; i < fills.length; i++) {
    const f = fills[i]
    const existing = groups.find((g) => fillKindOf(g.fills[0]) === fillKindOf(f) && Math.abs(g.y - f.y) < eps && Math.abs(g.z - f.z) < eps)
    if (existing) {
      existing.indices.push(i)
      existing.fills.push(f)
    } else {
      groups.push({ key: f.id, indices: [i], fills: [f], y: f.y, z: f.z, names: f.id, label: '' })
    }
  }
  for (const g of groups) {
    g.names = g.fills.map((f) => f.id).join('/')
    g.label = g.fills.length > 1 ? `${fillKindOf(g.fills[0]) === 'side' ? 'サイド' : 'FF'}×${g.fills.length} ${g.z.toFixed(1)}m` : `${g.names} ${g.z.toFixed(1)}m`
  }
  return groups
}

/**
 * 上面図でのフィル矢印キー移動。会場範囲内に収める。
 */
export function stepFillTop(
  x: number,
  y: number,
  key: string,
  shiftKey: boolean,
  widthM: number,
  depthM: number,
  snapStep = 0.5,
): { x: number; y: number } | null {
  const d = ({ ArrowLeft: [-1, 0], ArrowRight: [1, 0], ArrowUp: [0, -1], ArrowDown: [0, 1] } as Record<string, [number, number]>)[key]
  if (!d) return null
  const step = shiftKey ? 5 : snapStep
  const snap = (v: number) => Math.round(v / snapStep) * snapStep
  return {
    x: clamp(snap(x + d[0] * step), -widthM / 2, widthM / 2),
    y: clamp(snap(y + d[1] * step), -FILL_STAGE_DEPTH, depthM),
  }
}

/**
 * 側面図でのフィル高さ矢印キー移動。
 */
export function stepFillSideZ(
  z: number,
  key: string,
  shiftKey: boolean,
  ceil: number,
  snapStep = 0.1,
): number | null {
  const dir = key === 'ArrowUp' ? 1 : key === 'ArrowDown' ? -1 : 0
  if (dir === 0) return null
  const step = shiftKey ? 1.0 : snapStep
  return Number(clamp(z + dir * step, FILL_Z_MIN, ceil).toFixed(1))
}
