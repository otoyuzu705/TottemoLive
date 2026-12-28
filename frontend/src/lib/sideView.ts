import { clamp } from './format.ts'

export const OUTDOOR_MAX_Z_M = 40

/**
 * 会場の高さ上限(m)。天井があるときは天井高、野外(0以下・未設定)のときは 40 m。
 * 側面図と補助スピーカーの高さ数値欄で共有する。
 */
export function venueMaxZ(ceilingHeightM: number | null | undefined): number {
  return ceilingHeightM !== null &&
    ceilingHeightM !== undefined &&
    Number.isFinite(ceilingHeightM) &&
    ceilingHeightM > 0
    ? ceilingHeightM
    : OUTDOOR_MAX_Z_M
}

export interface SideSpeakerLike {
  id: string
  y: number
  z: number
}

export interface SideSpeakerGroup<T extends SideSpeakerLike = SideSpeakerLike> {
  key: string
  indices: number[]
  speakers: T[]
  y: number
  z: number
  names: string
  label: string
}

/**
 * 側面図で同じ奥行き(y)・高さ(z)に重なっているスピーカーを1つのつまみにまとめる。
 * key は先頭スピーカーのIDにして、ドラッグ中に他のスピーカーと高さが一致してもDOMを差し替えない。
 */
export function groupSideSpeakers<T extends SideSpeakerLike>(speakers: T[], eps = 0.01): SideSpeakerGroup<T>[] {
  const groups: SideSpeakerGroup<T>[] = []
  for (let i = 0; i < speakers.length; i++) {
    const s = speakers[i]
    const existing = groups.find((g) => Math.abs(g.y - s.y) < eps && Math.abs(g.z - s.z) < eps)
    if (existing) {
      existing.indices.push(i)
      existing.speakers.push(s)
    } else {
      groups.push({ key: s.id, indices: [i], speakers: [s], y: s.y, z: s.z, names: s.id, label: '' })
    }
  }
  for (const g of groups) {
    g.names = g.speakers.map((s) => s.id).join('/')
    g.label = `${g.names} ${g.z.toFixed(1)}m`
  }
  return groups
}

/** 側面図の矢印キーによる移動結果。対応しないキーなら null。 */
export function stepSideSpeakerZ(z: number, key: string, shiftKey: boolean, ceil: number, snapStep = 0.5): number | null {
  const dir = key === 'ArrowUp' ? 1 : key === 'ArrowDown' ? -1 : 0
  if (dir === 0) return null
  const step = shiftKey ? 2 : snapStep
  return Number(clamp(z + dir * step, 0.5, ceil).toFixed(1))
}

export function stepSideListener(
  y: number,
  z: number,
  key: string,
  shiftKey: boolean,
  depthM: number,
  ceil: number,
  ySnap = 0.5,
  zSnap = 0.1,
): { y: number; z: number } | null {
  const dy = key === 'ArrowRight' ? 1 : key === 'ArrowLeft' ? -1 : 0
  const dz = key === 'ArrowUp' ? 1 : key === 'ArrowDown' ? -1 : 0
  if (dy === 0 && dz === 0) return null
  return {
    y: clamp(y + dy * (shiftKey ? 5 : ySnap), 0, depthM),
    z: Number(clamp(z + dz * (shiftKey ? 0.5 : zSnap), 0.4, ceil).toFixed(1)),
  }
}
