import { clamp } from './format.ts'

export const PA_DIRECTIVITY_OMNI = 'omni'
export const PA_DIRECTIVITY_HORN = 'horn'
export const PA_DIRECTIVITY_LINE_ARRAY = 'line-array'
export const PA_DIRECTIVITY_LINE_ARRAY_DETAILED = 'line-array-detailed'

/** 会場の標準の傾きから、これより外れていたら標準のラインアレイの開き方と合わないとみなす(度) */
export const PA_DEFAULT_TILT_TOLERANCE_DEG = 10

/**
 * 今のメインPAの傾きに合う、PAの種類の既定値。
 * 標準のラインアレイの開き角・下段への集中は、標準の傾きと組で決めた値なので、傾きが大きく違う配置
 * (標準を変える前に保存したプロジェクトなど)では、向きの影響を受けない無指向を既定とみなす。
 */
export function paDirectivityDefaultFor(
  presetDirectivity: string,
  presetSpeakers: readonly { aimTiltDeg?: number }[] | null | undefined,
  speakers: readonly { aimTiltDeg?: number }[] | null | undefined,
): string {
  if (presetDirectivity !== PA_DIRECTIVITY_LINE_ARRAY_DETAILED || !presetSpeakers?.length) return presetDirectivity
  const std = presetSpeakers[0].aimTiltDeg ?? 0
  const off = (speakers ?? []).some((s) => Math.abs((s.aimTiltDeg ?? 0) - std) > PA_DEFAULT_TILT_TOLERANCE_DEG)
  return off ? PA_DIRECTIVITY_OMNI : presetDirectivity
}

const MAX_SPLAY_DEG = 170
const MAX_ELEMENTS = 64
const STRAIGHT_EPS_RAD = 1e-6
const MIN_CURVE = 1
const MAX_CURVE = 4

// 8点 Gauss-Legendre 求積の正側分点と重み(Go internal/spatial/direct_band.go と同一)。
const GL8_X = [
  0.1834346424956498,
  0.525532409916329,
  0.7966664774136267,
  0.9602898564975363,
] as const
const GL8_W = [
  0.362683783378362,
  0.3137066458778873,
  0.2223810344533745,
  0.1012285362903763,
] as const

export function clampArrayCurve(curve: number | undefined): number {
  if (!Number.isFinite(curve)) return MIN_CURVE
  return clamp(curve!, MIN_CURVE, MAX_CURVE)
}

function integrateJCurveStep(
  a: number,
  b: number,
  lengthM: number,
  splayRad: number,
  gamma: number,
): { dpf: number; dpu: number } {
  if (a === b) return { dpf: 0, dpu: 0 }
  const halfS = splayRad * 0.5
  let dpf = 0
  let dpu = 0
  if (a === 0) {
    for (let k = 0; k < 4; k++) {
      for (const sign of [-1, 1] as const) {
        const u = 0.5 + 0.5 * sign * GL8_X[k]
        const t = b * u * u
        const alpha = halfS - splayRad * Math.pow(t, gamma)
        const w = 0.5 * GL8_W[k] * 2 * b * u
        dpf += w * lengthM * Math.sin(alpha)
        dpu += w * -lengthM * Math.cos(alpha)
      }
    }
    return { dpf, dpu }
  }
  const mid = 0.5 * (a + b)
  const half = 0.5 * (b - a)
  for (let k = 0; k < 4; k++) {
    const dx = half * GL8_X[k]
    const w = half * GL8_W[k]
    const a1 = halfS - splayRad * Math.pow(mid - dx, gamma)
    const a2 = halfS - splayRad * Math.pow(mid + dx, gamma)
    dpf += w * lengthM * (Math.sin(a1) + Math.sin(a2))
    dpu += w * -lengthM * (Math.cos(a1) + Math.cos(a2))
  }
  return { dpf, dpu }
}

export interface Vec3 {
  x: number
  y: number
  z: number
}

export interface SpeakerBasis {
  /** 正面(+y が yaw=0, tilt=0 の基準) */
  fwd: Vec3
  /** 右方向(yaw=0, tilt=0 で -x。+y を正面・+z を上とした右手系) */
  right: Vec3
  /** 上方向(yaw=0, tilt=0 で +z) */
  up: Vec3
}

export interface LineArraySpatialLike {
  paDirectivity?: string
  paVertDeg?: number
  arrayElements?: number
  arrayLengthM?: number
  arraySplayDeg?: number
  arrayCurve?: number
}

export interface LineArrayGeometryInput {
  x?: number
  y?: number
  z?: number
  aimYawDeg?: number
  aimTiltDeg?: number
  arrayElements?: number
  arrayLengthM?: number
  arraySplayDeg?: number
  arrayCurve?: number
}

export interface LineArrayElement {
  /** 下端から 0..N-1 */
  index: number
  /** 弧中央からの弧長(m)。下が負、上が正 */
  arcS: number
  /** 弧中央からの向き角(rad)。下が負、上が正 */
  angleRad: number
  /** スピーカーローカル座標での前後位置(m)。正面 +、後退 - */
  localFwd: number
  /** スピーカーローカル座標での上下位置(m)。上 +、下 - */
  localUp: number
  /** ワールド座標の素子中心(m) */
  world: Vec3
  /** ワールド座標の素子正面単位ベクトル */
  fwd: Vec3
  /** ワールド座標の素子上端方向(弧接線)単位ベクトル */
  tangent: Vec3
}

export interface LineArrayGeometry {
  /** 1素子相当(ホーン相当)か */
  isSingleHorn: boolean
  /** 直線配置か(総開き角 0 または 1素子相当) */
  isStraight: boolean
  /** 正規化後の素子数(>=1) */
  elementCount: number
  /** 正規化後の全長(m, >=0) */
  lengthM: number
  /** 正規化後の総開き角(度, 0..170) */
  splayDeg: number
  /** 正規化後の下段への集中(γ, 1..4) */
  curve: number
  /** 1素子あたりの区間弧長(m)。1素子相当では 0 */
  segmentLengthM: number
  /** 円弧の曲率半径(m)。直線時・Jカーブ時は null */
  radiusM: number | null
  /** 各素子(下から上) */
  elements: LineArrayElement[]
  /** 弧全体のサンプル点(ワールド座標、下端 -L/2 〜 上端 +L/2) */
  arcCurve: Vec3[]
  /** 上端(t=0)のワールド座標と床に対するピッチ角(度) */
  topEnd: Vec3
  topPitchDeg: number
  /** 下端(t=1)のワールド座標と床に対するピッチ角(度) */
  bottomEnd: Vec3
  bottomPitchDeg: number
}

export interface EarPlaneRayResult {
  endY: number
  endZ: number
  /** 客席奥行き [0, depthM] 内で耳の高さの面に当たったか */
  hitInAudience: boolean
  /** 当たった場合の奥行き y(m) */
  hitY: number | null
}

export interface SidePoint2D {
  /** 側面図 SVG の x (= world.y) */
  x: number
  /** 側面図 SVG の y (= -world.z) */
  y: number
}

export interface SideInsetLayout {
  viewBox: { x: number; y: number; w: number; h: number }
  unit: number
  boxDepthM: number
  boxHeightM: number
  rayLenM: number
}

export function isLineArrayDetailed(mode: string | undefined | null): boolean {
  return mode === PA_DIRECTIVITY_LINE_ARRAY_DETAILED
}

export function isLineArrayMode(mode: string | undefined | null): boolean {
  return mode === PA_DIRECTIVITY_LINE_ARRAY || mode === PA_DIRECTIVITY_LINE_ARRAY_DETAILED
}

export function isLineArraySingleHorn(spatial: LineArraySpatialLike | undefined | null): boolean {
  if (!spatial) return true
  const n = Number.isFinite(spatial.arrayElements) ? Math.round(spatial.arrayElements!) : 0
  const l = Number.isFinite(spatial.arrayLengthM) ? spatial.arrayLengthM! : 0
  return n <= 1 || l <= 0
}

/**
 * 側面図の垂直指向性コーン(目安)の実効開き角(度)。
 * - omni: 120°
 * - line-array: 既存互換(素子数 > 1 でスプレイ角 + 60/N を 8..90° にクランプ)
 * - line-array-detailed: 複数素子かつ全長 > 0 のとき同じ目安式、1素子以下または全長 0 ならホーン相当(paVertDeg)
 * - その他(horn 等): paVertDeg (既定 60°)
 */
export function effectiveVertBeamDeg(spatial: LineArraySpatialLike | undefined | null): number {
  if (!spatial) return 60
  const mode = spatial.paDirectivity
  if (mode === PA_DIRECTIVITY_OMNI) return 120
  const elements = spatial.arrayElements ?? 0
  const lengthM = spatial.arrayLengthM ?? 0
  const isDetailedMulti = mode === PA_DIRECTIVITY_LINE_ARRAY_DETAILED && elements > 1 && lengthM > 0
  const isSimpleMulti = mode === PA_DIRECTIVITY_LINE_ARRAY && elements > 1
  if (isSimpleMulti || isDetailedMulti) {
    return clamp(Math.max(8, (spatial.arraySplayDeg || 0) + 60 / Math.max(elements, 1)), 8, 90)
  }
  return spatial.paVertDeg || 60
}

/**
 * スピーカーの向きから正規直交基底(前・右・上)を返す。
 * Go側 internal/spatial/directivity.go の speakerBasis と同一規約:
 * - aimYawDeg = 0 で正面 +y(客席側)、上から見て右回りが正
 * - aimTiltDeg = 0 で水平、負で下向き、正で上向き
 */
export function speakerBasis(aimYawDeg = 0, aimTiltDeg = 0): SpeakerBasis {
  const yaw = ((Number.isFinite(aimYawDeg) ? aimYawDeg : 0) * Math.PI) / 180
  const tilt = ((Number.isFinite(aimTiltDeg) ? aimTiltDeg : 0) * Math.PI) / 180
  const cy = Math.cos(yaw)
  const sy = Math.sin(yaw)
  const ct = Math.cos(tilt)
  const st = Math.sin(tilt)
  return {
    fwd: { x: -sy * ct, y: cy * ct, z: st },
    right: { x: -cy, y: -sy, z: 0 },
    up: { x: sy * st, y: -cy * st, z: ct },
  }
}

/**
 * ラインアレイ（詳細）の各素子の中心位置と向きを計算する。
 * - 上下対称な円弧で全長 L を N 等分し、各区間中点を素子中心・向きも区間中央とする。
 * - 弧中央を原点(speaker の x, y, z)とし、上下端ほどローカル背面(-fwd)へ後退する。
 * - 総開き角 0 のときは直線配置。
 * - 素子数 1 以下または全長 0 以下のときは原点に1素子(ホーン相当)。
 */
export function computeLineArrayGeometry(input: LineArrayGeometryInput): LineArrayGeometry {
  const ox = Number.isFinite(input.x) ? input.x! : 0
  const oy = Number.isFinite(input.y) ? input.y! : 0
  const oz = Number.isFinite(input.z) ? input.z! : 0

  const rawN = Number.isFinite(input.arrayElements) ? Math.round(input.arrayElements!) : 1
  const elementCount = clamp(rawN, 1, MAX_ELEMENTS)
  const rawL = Number.isFinite(input.arrayLengthM) ? input.arrayLengthM! : 0
  const lengthM = Math.max(0, rawL)
  const rawSplay = Number.isFinite(input.arraySplayDeg) ? input.arraySplayDeg! : 0
  const splayDeg = clamp(rawSplay, 0, MAX_SPLAY_DEG)
  const curve = clampArrayCurve(input.arrayCurve)
  const aimTiltDeg = Number.isFinite(input.aimTiltDeg) ? input.aimTiltDeg! : 0

  const isSingleHorn = elementCount <= 1 || lengthM <= 0
  const splayRad = (splayDeg * Math.PI) / 180
  const isStraight = isSingleHorn || splayRad < STRAIGHT_EPS_RAD
  const basis = speakerBasis(input.aimYawDeg ?? 0, aimTiltDeg)

  const toWorldPoint = (lf: number, lu: number): Vec3 => ({
    x: ox + lf * basis.fwd.x + lu * basis.up.x,
    y: oy + lf * basis.fwd.y + lu * basis.up.y,
    z: oz + lf * basis.fwd.z + lu * basis.up.z,
  })
  const toWorldDir = (df: number, du: number): Vec3 => ({
    x: df * basis.fwd.x + du * basis.up.x,
    y: df * basis.fwd.y + du * basis.up.y,
    z: df * basis.fwd.z + du * basis.up.z,
  })

  if (isSingleHorn) {
    const origin = { x: ox, y: oy, z: oz }
    return {
      isSingleHorn: true,
      isStraight: true,
      elementCount: 1,
      lengthM,
      splayDeg,
      curve,
      segmentLengthM: 0,
      radiusM: null,
      elements: [
        {
          index: 0,
          arcS: 0,
          angleRad: 0,
          localFwd: 0,
          localUp: 0,
          world: origin,
          fwd: basis.fwd,
          tangent: basis.up,
        },
      ],
      arcCurve: [],
      topEnd: origin,
      topPitchDeg: aimTiltDeg,
      bottomEnd: origin,
      bottomPitchDeg: aimTiltDeg,
    }
  }

  const segmentLengthM = lengthM / elementCount
  const isJCurve = !isStraight && curve !== 1
  const radiusM = isStraight || isJCurve ? null : lengthM / splayRad
  const halfS = splayRad * 0.5

  const sampleArc = (arcS: number) => {
    if (isStraight || radiusM === null) {
      return { angleRad: 0, localFwd: 0, localUp: arcS }
    }
    const angleRad = arcS / radiusM
    return {
      angleRad,
      localFwd: radiusM * (Math.cos(angleRad) - 1),
      localUp: radiusM * Math.sin(angleRad),
    }
  }

  const elements: LineArrayElement[] = new Array(elementCount)
  if (!isJCurve) {
    for (let i = 0; i < elementCount; i++) {
      const t = (i + 0.5) / elementCount - 0.5
      const arcS = t * lengthM
      const { angleRad, localFwd, localUp } = sampleArc(arcS)
      const c = Math.cos(angleRad)
      const s = Math.sin(angleRad)
      elements[i] = {
        index: i,
        arcS,
        angleRad,
        localFwd,
        localUp,
        world: toWorldPoint(localFwd, localUp),
        fwd: toWorldDir(c, s),
        tangent: toWorldDir(-s, c),
      }
    }
  } else {
    // Go internal/spatial/direct_band.go の computeArrayElemPoses と同一式。
    // t=0 が上端、t=1 が下端。i=0 が下端側、i=n-1 が上端側。
    let pf = 0
    let pu = 0
    let prevT = 0.5
    for (let i = elementCount - 1; i >= 0; i--) {
      const t = 1 - (i + 0.5) / elementCount
      if (t < 0.5) continue
      const step = integrateJCurveStep(prevT, t, lengthM, splayRad, curve)
      pf += step.dpf
      pu += step.dpu
      prevT = t
      const angleRad = halfS - splayRad * Math.pow(t, curve)
      const c = Math.cos(angleRad)
      const s = Math.sin(angleRad)
      elements[i] = {
        index: i,
        arcS: (0.5 - t) * lengthM,
        angleRad,
        localFwd: pf,
        localUp: pu,
        world: toWorldPoint(pf, pu),
        fwd: toWorldDir(c, s),
        tangent: toWorldDir(-s, c),
      }
    }
    pf = 0
    pu = 0
    prevT = 0.5
    for (let i = 0; i < elementCount; i++) {
      const t = 1 - (i + 0.5) / elementCount
      if (t >= 0.5) continue
      const step = integrateJCurveStep(t, prevT, lengthM, splayRad, curve)
      pf -= step.dpf
      pu -= step.dpu
      prevT = t
      const angleRad = halfS - splayRad * Math.pow(t, curve)
      const c = Math.cos(angleRad)
      const s = Math.sin(angleRad)
      elements[i] = {
        index: i,
        arcS: (0.5 - t) * lengthM,
        angleRad,
        localFwd: pf,
        localUp: pu,
        world: toWorldPoint(pf, pu),
        fwd: toWorldDir(c, s),
        tangent: toWorldDir(-s, c),
      }
    }
  }

  const curveSteps = Math.max(16, elementCount * 4)
  const arcCurve: Vec3[] = []
  let topEnd: Vec3
  let bottomEnd: Vec3
  if (!isJCurve) {
    for (let k = 0; k <= curveSteps; k++) {
      const arcS = (k / curveSteps - 0.5) * lengthM
      const { localFwd, localUp } = sampleArc(arcS)
      arcCurve.push(toWorldPoint(localFwd, localUp))
    }
    bottomEnd = arcCurve[0]
    topEnd = arcCurve[arcCurve.length - 1]
  } else {
    // 偶数分割にして中央(t=0.5)を厳密に原点 (0,0) に置く。
    const halfSteps = Math.max(8, Math.ceil(curveSteps / 2))
    const lowerPts: Vec3[] = []
    let pf = 0
    let pu = 0
    let prevT = 0.5
    for (let k = 1; k <= halfSteps; k++) {
      const t = 0.5 + 0.5 * (k / halfSteps)
      const step = integrateJCurveStep(prevT, t, lengthM, splayRad, curve)
      pf += step.dpf
      pu += step.dpu
      prevT = t
      lowerPts.push(toWorldPoint(pf, pu))
    }
    const upperPts: Vec3[] = []
    pf = 0
    pu = 0
    prevT = 0.5
    for (let k = 1; k <= halfSteps; k++) {
      const t = 0.5 - 0.5 * (k / halfSteps)
      const step = integrateJCurveStep(t, prevT, lengthM, splayRad, curve)
      pf -= step.dpf
      pu -= step.dpu
      prevT = t
      upperPts.push(toWorldPoint(pf, pu))
    }
    for (let i = lowerPts.length - 1; i >= 0; i--) arcCurve.push(lowerPts[i])
    arcCurve.push(toWorldPoint(0, 0))
    for (let i = 0; i < upperPts.length; i++) arcCurve.push(upperPts[i])
    bottomEnd = arcCurve[0]
    topEnd = arcCurve[arcCurve.length - 1]
  }

  return {
    isSingleHorn: false,
    isStraight,
    elementCount,
    lengthM,
    splayDeg,
    curve,
    segmentLengthM,
    radiusM,
    elements,
    arcCurve,
    topEnd,
    topPitchDeg: aimTiltDeg + (isStraight ? 0 : splayDeg * 0.5),
    bottomEnd,
    bottomPitchDeg: aimTiltDeg - (isStraight ? 0 : splayDeg * 0.5),
  }
}

/**
 * 素子の向き線(world -> +fwd)と耳の高さの面(z = listenerZ)の交点を側面図用に求める。
 * 客席奥行き [0, depthM] 内で当たる場合のみ hitInAudience = true。
 * 客席端を超える・上向き/水平のときは図の端(maxEdgeY)まで薄い線で伸ばし印を付けない。
 */
export function intersectRayWithEarPlane(
  world: Vec3,
  fwd: Vec3,
  listenerZ: number,
  depthM: number,
  maxEdgeY = depthM,
  minEdgeY = -6,
): EarPlaneRayResult {
  const edgeY = Math.max(depthM, maxEdgeY)
  // 後方に向いている場合
  if (fwd.y < -1e-6) {
    if (fwd.z < -1e-6) {
      const t = (listenerZ - world.z) / fwd.z
      if (t > 0) {
        const y = world.y + t * fwd.y
        if (y >= 0 && y <= depthM) {
          return { endY: y, endZ: listenerZ, hitInAudience: true, hitY: y }
        }
      }
    }
    const tEdge = (minEdgeY - world.y) / fwd.y
    return {
      endY: minEdgeY,
      endZ: world.z + Math.max(0, tEdge) * fwd.z,
      hitInAudience: false,
      hitY: null,
    }
  }
  // 水平・上向き: 耳の高さより下へ向かわない
  if (fwd.z >= -1e-6 || world.z <= listenerZ) {
    const tEdge = fwd.y > 1e-6 ? Math.max(0, (edgeY - world.y) / fwd.y) : 0
    return {
      endY: fwd.y > 1e-6 ? edgeY : world.y,
      endZ: world.z + tEdge * fwd.z,
      hitInAudience: false,
      hitY: null,
    }
  }
  const t = (listenerZ - world.z) / fwd.z
  const hitY = world.y + t * fwd.y
  if (hitY >= 0 && hitY <= depthM) {
    return { endY: hitY, endZ: listenerZ, hitInAudience: true, hitY }
  }
  if (hitY > depthM && fwd.y > 1e-6) {
    const tClip = Math.max(0, (edgeY - world.y) / fwd.y)
    return {
      endY: edgeY,
      endZ: world.z + tClip * fwd.z,
      hitInAudience: false,
      hitY: null,
    }
  }
  return {
    endY: clamp(hitY, minEdgeY, edgeY),
    endZ: listenerZ,
    hitInAudience: false,
    hitY: null,
  }
}

/** 端のピッチ角(床に対する角度、度)と端位置から耳の高さの面(z = listenerZ)に届く奥行き(m)を返す。 */
export function reachDepthAtPitch(startY: number, startZ: number, pitchDeg: number, listenerZ: number): number | null {
  if (pitchDeg >= -0.05 || startZ <= listenerZ) return null
  const rad = (pitchDeg * Math.PI) / 180
  const dz = listenerZ - startZ
  const t = dz / Math.sin(rad)
  if (!Number.isFinite(t) || t <= 0) return null
  return startY + t * Math.cos(rad)
}

export function formatDegShort(deg: number): string {
  const r = Math.round(deg)
  if (r === 0) return '0°'
  return r > 0 ? `+${r}°` : `−${Math.abs(r)}°`
}

export function formatReachLines(
  geom: Pick<LineArrayGeometry, 'topEnd' | 'topPitchDeg' | 'bottomEnd' | 'bottomPitchDeg'>,
  listenerZ: number,
  depthM: number,
): { top: string; bottom: string } {
  const fmtOne = (label: string, end: Vec3, pitchDeg: number) => {
    const y = reachDepthAtPitch(end.y, end.z, pitchDeg, listenerZ)
    const ang = formatDegShort(pitchDeg)
    if (y === null) return `${label} ${ang} → ${label === '上端' ? '最後列の先' : '客席外'}`
    if (y > depthM + 1e-6) return `${label} ${ang} → 最後列の先`
    return `${label} ${ang} → ${Math.round(y)} m`
  }
  return {
    top: fmtOne('上端', geom.topEnd, geom.topPitchDeg),
    bottom: fmtOne('下端', geom.bottomEnd, geom.bottomPitchDeg),
  }
}

export function formatReachText(
  geom: Pick<LineArrayGeometry, 'topEnd' | 'topPitchDeg' | 'bottomEnd' | 'bottomPitchDeg'>,
  listenerZ: number,
  depthM: number,
): string {
  const { top, bottom } = formatReachLines(geom, listenerZ, depthM)
  return `${top} / ${bottom}`
}

/** 1素子の側面図矩形(SVG座標: x=world.y, y=-world.z)の4頂点を返す。 */
export function elementSideQuad(
  center: Vec3,
  fwd: Vec3,
  tangent: Vec3,
  depthM: number,
  heightM: number,
): SidePoint2D[] {
  const hd = depthM * 0.5
  const hh = heightM * 0.5
  const corners: readonly [number, number][] = [
    [-hd, -hh],
    [hd, -hh],
    [hd, hh],
    [-hd, hh],
  ]
  return corners.map(([df, dt]) => ({
    x: center.y + df * fwd.y + dt * tangent.y,
    y: -(center.z + df * fwd.z + dt * tangent.z),
  }))
}

export function polygonPointsAttr(pts: readonly SidePoint2D[]): string {
  return pts.map((p) => `${p.x.toFixed(3)},${p.y.toFixed(3)}`).join(' ')
}

export function polylinePointsAttr(pts: readonly Vec3[]): string {
  return pts.map((p) => `${p.y.toFixed(3)},${(-p.z).toFixed(3)}`).join(' ')
}

/** 側面拡大図で全素子・弧・向き線が見切れず収まる viewBox と描画寸法を返す。 */
export function computeSideInsetLayout(
  geom: LineArrayGeometry,
  originY: number,
  originZ: number,
): SideInsetLayout {
  const span = geom.isSingleHorn ? 1.0 : Math.max(geom.lengthM, 0.4)
  const boxDepthM = geom.isSingleHorn ? span * 0.34 : clamp(geom.segmentLengthM * 0.72, span * 0.08, span * 0.32)
  const boxHeightM = geom.isSingleHorn ? span * 0.42 : geom.segmentLengthM * 0.84
  const rayLenM = geom.isSingleHorn ? span * 0.62 : Math.max(span * 0.28, boxDepthM * 1.4)

  let minX = originY - span * 0.22
  let maxX = originY + span * 0.22
  let minY = -originZ - span * 0.32
  let maxY = -originZ + span * 0.32

  const expand = (px: number, py: number) => {
    if (px < minX) minX = px
    if (px > maxX) maxX = px
    if (py < minY) minY = py
    if (py > maxY) maxY = py
  }

  for (const pt of geom.arcCurve) {
    expand(pt.y, -pt.z)
  }
  for (const el of geom.elements) {
    for (const c of elementSideQuad(el.world, el.fwd, el.tangent, boxDepthM, boxHeightM)) {
      expand(c.x, c.y)
    }
    expand(el.world.y + el.fwd.y * rayLenM, -(el.world.z + el.fwd.z * rayLenM))
  }

  const rawW = Math.max(maxX - minX, 0.2)
  const rawH = Math.max(maxY - minY, 0.2)
  const pad = Math.max(rawW, rawH) * 0.16
  const cx = (minX + maxX) * 0.5
  const cy = (minY + maxY) * 0.5
  const w = rawW + pad * 2
  const h = rawH + pad * 2
  return {
    viewBox: { x: cx - w * 0.5, y: cy - h * 0.5, w, h },
    unit: Math.max(w, h) / 24,
    boxDepthM,
    boxHeightM,
    rayLenM,
  }
}
