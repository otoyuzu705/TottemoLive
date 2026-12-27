import { clamp } from './format.ts'

// VenueMap.svelte の上面図 SVG と共有する図形寸法(unit 倍率)
export const PA_RECT_W_UNITS = 2.4
export const PA_RECT_H_UNITS = 3.2
export const PA_HANDLE_OFFSET_UNITS = 5
export const PA_HANDLE_R_UNITS = 0.85

export const SUB_RECT_W_UNITS = 2.8
export const SUB_RECT_H_UNITS = 2.2

export const SUB_HANDLE_W_UNITS = 2.1
export const SUB_HANDLE_H_UNITS = 1.7
export const SUB_HANDLE_GAP_UNITS = 0.25
export const SUB_DOT_R_UNITS = 0.42

export interface PointLike {
  x: number
  y: number
}

export interface SpeakerLike extends PointLike {
  aimYawDeg?: number
}

export interface ViewBounds {
  minX: number
  maxX: number
  minY: number
  maxY: number
}

export interface Rect {
  x: number
  y: number
  w: number
  h: number
}

export interface SubHandleLayout {
  index: number
  number: number
  x: number
  y: number
  hx: number
  hy: number
  crowded: boolean
}

export interface SubDragOffset {
  dx: number
  dy: number
  displayDx: number
  displayDy: number
  startPointerX: number
  startPointerY: number
  moved: boolean
}

export function rectsOverlap(a: Rect, b: Rect): boolean {
  return Math.abs(a.x - b.x) < (a.w + b.w) / 2 && Math.abs(a.y - b.y) < (a.h + b.h) / 2
}

export function startSubDragOffset(
  sub: PointLike,
  pointer: PointLike,
  handle?: PointLike,
): SubDragOffset {
  return {
    dx: sub.x - pointer.x,
    dy: sub.y - pointer.y,
    displayDx: handle ? handle.x - sub.x : 0,
    displayDy: handle ? handle.y - sub.y : 0,
    startPointerX: pointer.x,
    startPointerY: pointer.y,
    moved: false,
  }
}

export function applySubDragPosition(
  pointer: PointLike,
  offset: Pick<SubDragOffset, 'dx' | 'dy'>,
): PointLike {
  return {
    x: pointer.x + offset.dx,
    y: pointer.y + offset.dy,
  }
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
 * 上面図で PA または隣の SUB と重なるサブウーファーに限り、
 * 番号付きのずらしたつまみ位置(hx, hy)を返す。
 * 通常の離れたサブウーファーは crowded=false で実位置(x, y)のまま維持する。
 */
export function computeSubHandleLayouts(
  subs: readonly PointLike[],
  speakers: readonly SpeakerLike[],
  unit: number,
  bounds?: ViewBounds,
): SubHandleLayout[] {
  const n = subs.length
  if (n === 0) return []
  if (!Number.isFinite(unit) || unit <= 0) {
    return subs.map((s, i) => ({ index: i, number: i + 1, x: s.x, y: s.y, hx: s.x, hy: s.y, crowded: false }))
  }

  const subW = SUB_RECT_W_UNITS * unit
  const subH = SUB_RECT_H_UNITS * unit
  const paW = PA_RECT_W_UNITS * unit
  const paH = PA_RECT_H_UNITS * unit
  const handleW = SUB_HANDLE_W_UNITS * unit
  const handleH = SUB_HANDLE_H_UNITS * unit
  const gap = SUB_HANDLE_GAP_UNITS * unit
  const cellX = handleW + gap
  const cellY = handleH + gap

  const subRects: Rect[] = subs.map((s) => ({ x: s.x, y: s.y, w: subW, h: subH }))
  const paRects: Rect[] = speakers.map((p) => ({ x: p.x, y: p.y, w: paW, h: paH }))
  const paHandleRects: Rect[] = speakers.map((p) => {
    const rad = ((p.aimYawDeg ?? 0) * Math.PI) / 180
    const len = PA_HANDLE_OFFSET_UNITS * unit
    const d = PA_HANDLE_R_UNITS * 2 * unit
    return {
      x: p.x - Math.sin(rad) * len,
      y: p.y + Math.cos(rad) * len,
      w: d,
      h: d,
    }
  })

  const crowded = new Array<boolean>(n).fill(false)
  for (let i = 0; i < n; i++) {
    for (let j = i + 1; j < n; j++) {
      if (rectsOverlap(subRects[i], subRects[j])) {
        crowded[i] = true
        crowded[j] = true
      }
    }
    if (!crowded[i]) {
      for (const pa of paRects) {
        if (rectsOverlap(subRects[i], pa)) {
          crowded[i] = true
          break
        }
      }
    }
  }

  const results: SubHandleLayout[] = subs.map((s, i) => ({
    index: i,
    number: i + 1,
    x: s.x,
    y: s.y,
    hx: s.x,
    hy: s.y,
    crowded: crowded[i],
  }))

  if (!crowded.some(Boolean)) return results

  // crowded な SUB を重なり関係で連結成分(クラスタ)に分ける
  const visited = new Array<boolean>(n).fill(false)
  const clusters: number[][] = []
  for (let i = 0; i < n; i++) {
    if (!crowded[i] || visited[i]) continue
    const queue = [i]
    visited[i] = true
    const members: number[] = []
    while (queue.length > 0) {
      const cur = queue.shift()!
      members.push(cur)
      for (let j = 0; j < n; j++) {
        if (!crowded[j] || visited[j]) continue
        if (rectsOverlap(subRects[cur], subRects[j])) {
          visited[j] = true
          queue.push(j)
        }
      }
    }
    clusters.push(members)
  }

  // 障害物: PA矩形 + 非crowded SUB矩形 (+ 確定済みのずらしつまみ矩形)
  const obstacles: Rect[] = [...paRects]
  for (let i = 0; i < n; i++) {
    if (!crowded[i]) obstacles.push(subRects[i])
  }

  // クラスタを左→右、上→下順に処理し決定論的な結果にする
  const clusterMeta = clusters.map((members) => {
    const cx = members.reduce((sum, idx) => sum + subs[idx].x, 0) / members.length
    const cy = members.reduce((sum, idx) => sum + subs[idx].y, 0) / members.length
    return { members, cx, cy }
  })
  clusterMeta.sort((a, b) => a.cx - b.cx || a.cy - b.cy || a.members[0] - b.members[0])

  const seedMap = new Map<number, PointLike>()
  const orderedIndices: number[] = []

  for (const { members, cx, cy } of clusterMeta) {
    if (members.length === 1) {
      const idx = members[0]
      const s = subs[idx]
      let vx = 0
      let vy = 0
      for (const pa of paRects) {
        if (rectsOverlap(subRects[idx], pa)) {
          vx += s.x - pa.x
          vy += s.y - pa.y
        }
      }
      if (Math.hypot(vx, vy) < 1e-6) {
        vy = 1
      }
      const len = Math.hypot(vx, vy)
      vx /= len
      vy /= len
      // PA矩形の外へ十分に出る距離を初期シードにする
      const dist = Math.hypot(vx * ((paW + handleW) / 2 + gap), vy * ((paH + handleH) / 2 + gap))
      seedMap.set(idx, { x: s.x + vx * dist, y: s.y + vy * dist })
      orderedIndices.push(idx)
      continue
    }

    const xs = members.map((idx) => subs[idx].x)
    const ys = members.map((idx) => subs[idx].y)
    const spreadX = Math.max(...xs) - Math.min(...xs)
    const spreadY = Math.max(...ys) - Math.min(...ys)

    if (spreadX >= spreadY && spreadX > 1e-6) {
      // 横並び: x順を保ち、引き出し線がクロスしないようにする
      const sorted = [...members].sort((a, b) => subs[a].x - subs[b].x || subs[a].y - subs[b].y || a - b)
      if (sorted.length === 2) {
        seedMap.set(sorted[0], { x: cx - cellX * 0.5, y: cy })
        seedMap.set(sorted[1], { x: cx + cellX * 0.5, y: cy })
      } else {
        // 3台以上の横並び(横一列など)は上下2段の千鳥にして横幅とPA干渉を抑える
        for (let row = 0; row < 2; row++) {
          const rowMembers = sorted.filter((_, k) => k % 2 === row)
          const rowMinGap = rowMembers.length > 1 ? cellX : 0
          const rowY = cy + (row === 0 ? -0.5 : 0.5) * cellY
          // 実位置の X をなるべく保ちつつ、同じ行の隣と cellX 以上離れるようクラスタ中心基準で広げる
          const rxs = rowMembers.map((idx) => subs[idx].x)
          const neededSpan = rowMinGap * (rowMembers.length - 1)
          const actualSpan = rxs.length > 1 ? rxs[rxs.length - 1] - rxs[0] : 0
          if (actualSpan >= neededSpan) {
            for (const idx of rowMembers) {
              seedMap.set(idx, { x: subs[idx].x, y: rowY })
            }
          } else {
            for (let k = 0; k < rowMembers.length; k++) {
              const offset = (k - (rowMembers.length - 1) / 2) * rowMinGap
              seedMap.set(rowMembers[k], { x: cx + offset, y: rowY })
            }
          }
        }
      }
      orderedIndices.push(...sorted)
    } else {
      // 縦並び(カーディオイド前後など)または完全同一座標: y順(ステージ側→客席側)に並べる
      const sorted = [...members].sort((a, b) => subs[a].y - subs[b].y || subs[a].x - subs[b].x || a - b)
      for (let k = 0; k < sorted.length; k++) {
        seedMap.set(sorted[k], {
          x: cx,
          y: cy + (k - (sorted.length - 1) / 2) * cellY,
        })
      }
      orderedIndices.push(...sorted)
    }
  }

  // シード位置を優先しつつ、障害物と重なる場合のみ近傍リングで空きスロットを探す
  const stepX = cellX * 0.5
  const stepY = cellY * 0.5
  const maxRing = 16
  for (const idx of orderedIndices) {
    const s = subs[idx]
    const seed = seedMap.get(idx) ?? { x: s.x, y: s.y }
    const clampedSeed = clampToBounds(seed.x, seed.y, handleW, handleH, bounds)
    const directRect: Rect = { x: clampedSeed.x, y: clampedSeed.y, w: handleW, h: handleH }

    let chosen: PointLike | null = null
    if (isFree(directRect, obstacles) && isFree(directRect, paHandleRects)) {
      chosen = clampedSeed
    } else {
      let bestFree: { pt: PointLike; score: number } | null = null
      let bestFallback: { pt: PointLike; overlaps: number; score: number } | null = null
      const checkCand = (rawX: number, rawY: number) => {
        const pt = clampToBounds(rawX, rawY, handleW, handleH, bounds)
        const rect: Rect = { x: pt.x, y: pt.y, w: handleW, h: handleH }
        const ov = countOverlaps(rect, obstacles)
        const handlePenalty = countOverlaps(rect, paHandleRects) * cellX * 0.9
        const score = Math.hypot(pt.x - seed.x, pt.y - seed.y) + Math.hypot(pt.x - s.x, pt.y - s.y) * 0.15 + handlePenalty
        if (ov === 0) {
          if (!bestFree || score < bestFree.score) bestFree = { pt, score }
        } else if (!bestFallback || ov < bestFallback.overlaps || (ov === bestFallback.overlaps && score < bestFallback.score)) {
          bestFallback = { pt, overlaps: ov, score }
        }
      }

      checkCand(clampedSeed.x, clampedSeed.y)
      for (let r = 1; r <= maxRing; r++) {
        for (let ix = -r; ix <= r; ix++) {
          checkCand(clampedSeed.x + ix * stepX, clampedSeed.y - r * stepY)
          checkCand(clampedSeed.x + ix * stepX, clampedSeed.y + r * stepY)
        }
        for (let iy = -r + 1; iy <= r - 1; iy++) {
          checkCand(clampedSeed.x - r * stepX, clampedSeed.y + iy * stepY)
          checkCand(clampedSeed.x + r * stepX, clampedSeed.y + iy * stepY)
        }
        if (bestFree && r >= 2) break
      }
      chosen = (bestFree as { pt: PointLike; score: number } | null)?.pt ??
        (bestFallback as { pt: PointLike; overlaps: number; score: number } | null)?.pt ??
        clampedSeed
    }

    results[idx].hx = chosen.x
    results[idx].hy = chosen.y
    obstacles.push({ x: chosen.x, y: chosen.y, w: handleW, h: handleH })
  }

  return results
}
